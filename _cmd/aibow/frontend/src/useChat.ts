// useChat.ts: 送信・生成の途中経過の受け取り・停止。
//
// 会話の履歴は Go が持っているので、ここで送るのは「会話の ID」と「新しい発言」だけ。
// Go が履歴を保存し、毎回並べ直してモデルに渡す(モデル自身は何も覚えていない)。
// 会話の上限を超えたら、Go が compact で収めてから渡す(compact.go)。
import { useCallback, useEffect, useRef, useState } from "react";
import { ChatService, isCancel, onChat } from "./backend";
import type { Call } from "./backend";
import type { ToolPolicy } from "../bindings/github.com/secondarykey/aibow/config";
import type { ChatEvent, FileCheck } from "../bindings/github.com/secondarykey/aibow";
import { lastIndex, messageItems, turnView } from "./transcript";
import { applyEvent, done, reopen, showError } from "./chatEvents";
import type { ErrorNote, Live, RunState } from "./chatEvents";
import type { Transcript } from "./transcript";
import { NIL, type Conversations } from "./useConversations";
import type { Busy } from "./useModels";
import type { Notifier } from "./toast";
import { errorMessage } from "./errors";

// Ended は、ほかの会話を見ている間に送信が終わった会話の終わり方(会話の一覧の印。開くと消える)
export type Ended = "done" | "error";

// RunResult は run の戻り値。
interface RunResult {
  errors: ErrorNote[]; // この送信で届いたエラー
  userSaved: boolean; // 送った発言を Go が保存したか(user イベントが来たか)
}

export interface Chat {
  generatingId: string | null; // 返事(か要約)を生成中の会話の ID
  ended: Record<string, Ended>; // ほかの会話を見ている間に送信が終わった会話(会話の ID → 終わり方)。起動をまたいでは覚えない
  confirmingId: string | null; // ツールの実行前の確認を待っている会話の ID(会話の一覧に「確認待ち」と出す)
  answer(reqId: string, approved: boolean, reason: string, remember: ToolPolicy, forReply: boolean): Promise<boolean>; // 確認に答える(「実行する」「拒否」と、これから先の扱い。forReply ならこの返事の間だけ)。Go が受け取らなかったら false
  lastPrompt: string;          // 開いている会話で、モデルに実際に渡した文字列
  lastPromptFormat: string;    // その文字列を組み立てた書式の名前(Qwen3.5・Gemma 4。0026)
  send(text: string, files: FileCheck[]): Promise<boolean>; // 発言が保存されたら true(false なら送れていないので、入力欄に文と読み込んだファイルを戻す)
  regenerate(): Promise<void>; // 最後の返事を作り直す(開いている会話。0011)
  resend(text: string): Promise<void>; // 最後の発言を直して送り直す(開いている会話。0011)
  compact(): Promise<void>;    // 今すぐ要約(開いている会話)
  stop(): void;
  resync(): void; // 知らせ(SSE)をつなぎ直したとき、生成中の送信で待っている確認を取り直す(ブラウザ。0024 の決定事項 15)
}

// onModelLoaded は、送信の前に Go が会話のモデルを読み直したときに呼ぶ(読み込んでいるモデルの表示を取り直す。0014 の 3)
export function useChat(t: Transcript, setBusy: (b: Busy) => void, convs: Conversations, n: Notifier, onModelLoaded: () => Promise<unknown>): Chat {
  const { addUser, addError, addAssistant, updateAssistant, addCheck, updateCheck, setSaved, remove, reset, dropLastTurn } = t;
  const { current, draft, draftProfile, openCount, open, adopt, unadopt, flushSettings, reloadList, setUsage, reloadSettings } = convs;
  const { notify, dismissKey } = n;
  const [generatingId, setGeneratingId] = useState<string | null>(null);
  const [confirmingId, setConfirmingId] = useState<string | null>(null);
  // モデルに渡した文字列は保存しないので、会話ごとにここで覚えておく(再起動すると消える)
  const [prompts, setPrompts] = useState<Record<string, { text: string; format: string }>>({});

  const live = useRef<Live | null>(null);
  const viewing = useRef<string | null>(null); // 表示している会話の ID
  const [ended, setEnded] = useState<Record<string, Ended>>({});
  // 会話ごとの、最後の送信で届いたエラー。エラーは保存しないので、ここで持っておき、その会話を開くたびに表示の末尾に出し直す。
  // 送信の途中・終わりに開き直すと(要約の区切りを出すため・done が遅れたとき)、表示が保存された発言から作り直され、
  // 出したエラーが消えていた(ツールの回数の上限で止まったのに、エラーが出ずに止まったように見えた。2026-11-21)。
  // ほかの会話を見ている間に届いたエラーも、ここから開いたときに出る。次の送信を始めたら空にする
  const runErrors = useRef<Record<string, ErrorNote[]>>({});
  // 生成中の呼び出し(stop() で停止できる)。生成中でなければ null
  const controller = useRef<{ stop(): void } | null>(null);
  // 送信を受け付けてから生成が始まるまでの間に、もう一度送られないようにする
  // (新しい会話の画面では、会話を作る分だけ間があく)
  const starting = useRef(false);
  // 生成中の返事に chat イベントを渡す関数
  const listener = useRef<((ev: ChatEvent) => void) | null>(null);

  // Go の Send が送ってくる途中経過(aibow.ChatEvent)。
  useEffect(() => onChat(ev => listener.current?.(ev)), []);

  // 会話を開いたら、保存された発言から表示を作り直す。
  // その会話で生成中なら、生成中の返事を末尾に足す(Go がまだ保存していないため)。
  // 新しい会話の画面(current が null)に移ったときは、表示を空にする。
  useEffect(() => {
    if (!current) {
      viewing.current = null;
      reset([]);
      if (live.current) live.current.itemId = live.current.checkItemId = null;
      return;
    }
    const id = current.conversation.id;
    viewing.current = id;
    const l = live.current;
    // 生成中の送信で保存済みの返事とツールの結果は、生成中の吹き出しの中に出すので、保存された発言の側からは外す
    const inLive = new Set(l && l.convId === id ? l.saved.map(m => m.id) : []);
    reset(messageItems((current.messages ?? []).filter(m => !inLive.has(m.id)), current.compactions ?? []));
    if (l) {
      // 返事のあとの確認(0078)の実行中は、生成中の吹き出しの代わりに実行中の確認のカードを足す
      const here = l.convId === id && current.generating;
      l.itemId = here && !l.check ? addAssistant(l.view) : null;
      l.checkItemId = here && l.check ? addCheck(l.check) : null;
      l.userItemId = null;
    }
    // 最後の送信で届いたエラーを出し直す(生成中なら、生成中の吹き出しの後ろに)。見ていない間に終わった会話なら、一覧の印も消す
    runErrors.current[id]?.forEach(e => addError(e.text, e.caution, e.retry));
    setEnded(e => {
      if (!(id in e)) return e;
      const { [id]: _, ...rest } = e;
      return rest;
    });
    // 開くたびに増える openCount だけを見る(設定の変更で current が変わっても作り直さない)
  }, [openCount]);

  // target は送り先の会話の ID を決める。新しい会話の画面なら、ここで会話を作る。
  const target = useCallback(async (): Promise<string> => {
    if (current) {
      await flushSettings(); // 変えたばかりの設定を、送信より先に Go に届ける
      return current.conversation.id;
    }
    // 新しい会話の画面: 選んだプロファイルから、画面で変えた設定(draft)で会話を作り、開いている会話にする。
    // 表示は作り直さず(開き直すと、このあと足す吹き出しと順番が入れ替わることがある)、ここで空にする
    const c = await ChatService.NewConversation(draftProfile || NIL, draft);
    adopt(c);
    viewing.current = c.id;
    reset([]);
    return c.id;
  }, [current, draft, draftProfile, flushSettings, adopt, reset]);

  // run は送信と「今すぐ要約」の共通部分。生成中の吹き出しを出し、chat イベントで書き換え、done で終わる。
  // manual は「今すぐ要約」(返事は生成しない。終わったら吹き出しを消して、区切りが出るように開き直す)
  // 戻り値は、この送信で届いたエラー(作り直す・送り直すで、開き直したあとに出し直すため)と、送った発言を Go が保存したか
  const run = useCallback(async (id: string, start: () => Call<void>, manual: boolean, userItemId: number | null): Promise<RunResult> => {
    const errors: ErrorNote[] = [];
    runErrors.current[id] = errors; // 前の送信のエラーは、もう出し直さない
    const l: Live = {
      convId: id, itemId: null, userItemId, thinkStart: 0, processStart: 0, saved: [], confirm: null, output: "", check: null, checkItemId: null,
      view: { generating: true, waiting: true, thinking: "", thinkLabel: "", content: "", summarizing: manual, summary: "" },
    };
    l.itemId = addAssistant(l.view);
    live.current = l;
    setGeneratingId(id);
    setBusy("generating");

    // この送信の間だけ使う値。chat イベントの処理(chatEvents.ts の applyEvent)はここに書き、run の終わりにここから読む
    const rs: RunState = {
      id, manual, userItemId, l, errors,
      userSaved: false, compacted: false, failed: false, ended: false, finish: () => {},
      d: { live, viewing, addError, updateAssistant, addAssistant, addCheck, updateCheck, setSaved, remove, open, reloadList, setUsage, setPrompts, setConfirmingId, notify, dismissKey, onModelLoaded },
    };
    const finished = new Promise<void>(resolve => (rs.finish = () => { rs.ended = true; resolve(); }));
    listener.current = ev => applyEvent(rs, ev);

    // Go のメソッドを呼ぶ。戻り値の Promise の cancel() を呼ぶと、Go 側の ctx がキャンセルされる(送信全体が止まる)。
    // 送信の途中の要約は、要約だけを止めて返事に進みたいので、別のメソッド(StopSummary)を呼ぶ。
    // 今すぐ要約は返事が無いので、全体を止めればよい
    const call = start();
    controller.current = {
      stop: () => {
        if (l.view.summarizing && !manual) ChatService.StopSummary().catch(err => addError(errorMessage(err)));
        else call.cancel();
      },
    };
    call.then(() => {
      // Go のメソッドは done を送ってから返る。返ったのに done が届かないのは、知らせのつながりが途中で切れていたとき(ブラウザ。0016 の 9-3)。
      // 少し待っても来なければ、保存された内容で開き直して終える(生成中の吹き出しが途中のまま残らないように)
      window.setTimeout(() => {
        if (rs.ended) return;
        live.current = null;
        rs.finish();
        reopen(rs);
      }, 3000);
    }, () => {});
    call.catch(err => {
      if (isCancel(err)) return; // 停止ボタン。done イベントは Go から届く
      // Go のメソッドを呼べなかった(done イベントは来ない)
      showError(rs, `呼び出しエラー: ${errorMessage(err)}`);
      done(rs);
      rs.finish();
    });
    await finished;
    listener.current = null;
    controller.current = null;
    live.current = null;
    // ほかの会話を見ている間に終わったら、一覧に印を出す(エラーなら赤、そうでなければ青)
    if (viewing.current !== id) setEnded(e => ({ ...e, [id]: rs.failed ? "error" : "done" }));
    setGeneratingId(null);
    setBusy("idle");
    reloadList().catch(() => {}); // タイトルと並び順(更新の新しい順)が変わる
    return { errors, userSaved: rs.userSaved };
  }, [open, reloadList, setUsage, addError, addAssistant, updateAssistant, addCheck, updateCheck, setSaved, remove, setBusy, notify, dismissKey, onModelLoaded]);

  const send = useCallback(async (text: string, files: FileCheck[]) => {
    if (controller.current || starting.current) return false;
    starting.current = true;
    // 新しい会話の画面なら、送る直前に会話を作る(target)。送れなかったときに同じ下書きに戻せるよう、今の下書きを持っておく
    const fromHome = current ? null : { profile: draftProfile, settings: draft };
    let id: string;
    try {
      id = await target();
    } catch (err) {
      addError(`送信できません: ${errorMessage(err)}`);
      return false;
    } finally {
      starting.current = false;
    }
    const stored = files.map(f => f.file);
    const userItemId = addUser(text, stored);
    const { userSaved } = await run(id, () => ChatService.Send(id, text, stored), false, userItemId);
    // 送る前に止まった(書式に未対応のモデル・会話の上限を超える、など)ときは、Go は発言を保存していない。
    // 吹き出しを消して、呼んだ側(App)が入力欄に文を戻す(保存されたように見えて、開き直すと消える、にしないため)
    // 新しい会話の画面から送ったなら、作った会話(発言の無い空の会話)も消して、新しい会話の画面に戻す
    if (!userSaved) {
      remove(userItemId);
      if (fromHome?.settings) {
        viewing.current = null;
        await unadopt(id, fromHome.profile, fromHome.settings).catch(err => addError(errorMessage(err)));
      }
      return false;
    }
    return true;
  }, [current, draft, draftProfile, target, run, addUser, addError, remove, unadopt]);

  const compact = useCallback(async () => {
    if (controller.current || starting.current || !current) return;
    const id = current.conversation.id;
    await run(id, () => ChatService.Compact(id), true, null);
  }, [current, run]);

  const stop = useCallback(() => controller.current?.stop(), []);

  // 知らせが切れている間に届かなかった confirm イベントを、Go が待っている確認から作り直す。
  // 待っている確認が無いか、もうカードを出している確認なら何もしない(切れている間に来た結果などは、送信の終わりに開き直して揃える)
  const resync = useCallback(() => {
    const l = live.current;
    if (!l) return;
    ChatService.PendingConfirm(l.convId).then(req => {
      if (req && live.current === l && l.confirm?.id !== req.id) {
        listener.current?.({ conversation_id: l.convId, type: "confirm", confirm: req });
      }
    }, err => addError(errorMessage(err)));
  }, [addError]);

  const shown = current ? prompts[current.conversation.id] : undefined;
  const lastPrompt = shown?.text ?? "";
  const lastPromptFormat = shown?.format ?? "";
  // 確認に答える。答えは Go の待っているループに届き、実行(か拒否の結果)の tool_result が返ってくる。
  // remember はこのツールのこれから先の扱い(空 = この1回だけ、allow = 聞かずに実行する、off = 聞かずに断る。0010)。
  // forReply ならこの返事の間だけ(Go が送信の中で覚える。会話の設定は変えない)、そうでなければこの会話の間(0051 の決定事項 10〜12)。
  // この会話の間は Go が会話の上書きに書くので、先にまだ送っていない設定を送り(あとで丸ごと書き戻して、Go が書いた上書きを消さないように)、答えたら読み直す。
  // Go が答えを受け取ったら、結果を待たずに確認を閉じる(0049 の決定事項 8・9)。カードは「実行中… N秒」になり、一覧の「確認待ち」も外れる。
  // 時間のかかるコマンド(go test など)でも、動いていることが分かるように。受け取られなかったら確認のカードのままにする(戻り値 false)
  const answer = useCallback(async (reqId: string, approved: boolean, reason: string, remember: ToolPolicy, forReply: boolean): Promise<boolean> => {
    const l = live.current;
    if (!l) return false;
    const inSettings = !!remember && !forReply; // 会話の設定に書く答えか
    try {
      if (inSettings) await flushSettings();
      await ChatService.ConfirmTool(l.convId, reqId, approved, reason, remember, forReply);
    } catch (err) {
      addError(errorMessage(err));
      return false;
    }
    // 結果がもう届いていた(拒否はすぐ届く)・次の確認(MCP のサーバーからの確認。0007)に移っていたら、そのままにする
    if (live.current === l && l.confirm?.id === reqId) {
      l.confirm = null;
      setConfirmingId(null);
      const patch = { steps: turnView(l.saved).steps, waiting: true };
      l.view = { ...l.view, ...patch };
      if (l.itemId !== null) updateAssistant(l.itemId, patch);
    }
    if (inSettings) await reloadSettings(l.convId).catch(err => addError(errorMessage(err)));
    return true;
  }, [addError, flushSettings, reloadSettings, updateAssistant]);

  // retry は作り直す・送り直すの共通部分(0011)。表示から最後のやり取りを外してから、送信と同じ流れで返事を作る。
  // 終わったら会話を開き直して、保存された内容に表示を合わせる(送れなかったときは Go が何も消していないので、元の表示に戻る)。
  // 開き直すと表示が作り直されるので、届いたエラーはそのあとに出し直す
  const retry = useCallback(async (withUser: boolean, text: string, start: (id: string) => Call<void>) => {
    if (controller.current || starting.current || !current) return;
    const id = current.conversation.id;
    starting.current = true;
    try {
      await flushSettings();
    } catch (err) {
      addError(errorMessage(err));
      return;
    } finally {
      starting.current = false;
    }
    // 送り直すときは、Go が元の発言のファイルを付け直すので、表示も元の発言の札を引き継ぐ(0030 の決定事項 21)
    const last = t.items[lastIndex(t.items, it => it.kind === "user")];
    const files = last?.kind === "user" ? last.files : undefined;
    dropLastTurn(withUser);
    const userItemId = withUser ? addUser(text, files) : null;
    const { errors } = await run(id, () => start(id), false, userItemId);
    // 開き直すと、この送信のエラーは表示の末尾に出し直される(runErrors)
    if (errors.length && viewing.current === id) await open(id).catch(err => addError(errorMessage(err)));
  }, [current, flushSettings, t.items, dropLastTurn, addUser, run, open, addError]);

  const regenerate = useCallback(() => retry(false, "", id => ChatService.Regenerate(id)), [retry]);
  const resend = useCallback((text: string) => retry(true, text, id => ChatService.Resend(id, text)), [retry]);

  return { generatingId, ended, confirmingId, answer, lastPrompt, lastPromptFormat, send, regenerate, resend, compact, stop, resync };
}
