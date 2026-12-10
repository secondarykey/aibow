// chatEvents.ts: 1回の送信で Go から届く chat イベント(aibow.ChatEvent)を、生成中の吹き出しに書く(useChat.ts の run から呼ぶ)。
//
// 1回の送信の間だけ使う値(届いたエラー・発言が保存されたか・要約したか・終わったか など)は RunState に1つにまとめてある。
// クロージャで持っていた値をオブジェクトにすると、イベントごとの処理を run の外の名前の付いた関数に出せる(0070)。
// どの値を使い、いつ書き換えるかは、分ける前の run の中と同じ。
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import type { ChatEvent, ConfirmRequest, StoredMessage } from "../bindings/github.com/secondarykey/aibow";
import { LIVE_LINES, checkView, lastLines, thinkLabel, toolCount, turnView, withConfirm, withOutput } from "./transcript";
import type { AssistantView, CheckView, Transcript } from "./transcript";
import type { Conversations } from "./useConversations";
import type { Notifier } from "./toast";
import { errorMessage } from "./errors";

// ErrorNote は、送信で届いたエラー1つ。caution なら赤いエラーではなく注意で出す。
// retry なら、エラーの横に「作り直す」を出してよい(0048 の D8。どれに出すかは showError)
export interface ErrorNote {
  text: string;
  caution?: boolean;
  retry?: boolean;
}

export const secSince = (t: number) => Math.round((performance.now() - t) / 1000);

// 生成中の返事。生成中に別の会話を開いても生成は続くので、画面の表示とは別に持っておき、
// その会話に戻ってきたら、ここから吹き出しを作り直す。
export interface Live {
  convId: string;
  itemId: number | null; // 表示している吹き出しの id。その会話を表示していなければ null
  userItemId: number | null; // 送信した発言の表示の id(会話を開き直したら、保存された発言から作り直すので null)
  view: AssistantView;
  thinkStart: number;
  processStart: number; // 最初の回のプロンプトを渡した時刻。ツールを使った送信の、答えまでの過程の枠の秒数に使う
  // saved はこの送信で Go が保存し終えた返事とツールの結果(reply / tool_result イベント)。
  // ツールを使うと1回の送信で何件も保存されるので、吹き出しはここから作り直す(開き直したときと同じ並びになる)
  saved: StoredMessage[];
  // confirm は、実行前の確認を待っているツール(答えるか、結果が届くまで)。待っていなければ null。
  // 会話を切り替えても Go は待ち続けるので、ここに覚えておき、戻ったときもボタン付きのカードを出す
  confirm: ConfirmRequest | null;
  // output は、実行中のツールの出力(tool_output で届いた分の末尾。0077)。結果が届いたら空にする。保存しない
  output: string;
  // check は、実行中の返事のあとの確認(0078)。check_start から check_result までの間だけ。checkItemId はそのカードの表示の id
  // (その会話を表示していなければ null)。確認の間は生成中の吹き出しは無く(itemId は null)、直しの回は新しい吹き出しで始める
  check: CheckView | null;
  checkItemId: number | null;
}

// RunDeps は、イベントの処理が使う useChat の中のもの(表示を変える関数・state を変える関数・ref)。run が送信ごとに組む
export interface RunDeps {
  live: MutableRefObject<Live | null>;
  viewing: MutableRefObject<string | null>; // 表示している会話の ID
  addError: Transcript["addError"];
  updateAssistant: Transcript["updateAssistant"];
  addAssistant: Transcript["addAssistant"];
  addCheck: Transcript["addCheck"];
  updateCheck: Transcript["updateCheck"];
  setSaved: Transcript["setSaved"];
  remove: Transcript["remove"];
  open: Conversations["open"];
  reloadList: Conversations["reloadList"];
  setUsage: Conversations["setUsage"];
  setPrompts: Dispatch<SetStateAction<Record<string, { text: string; format: string }>>>;
  setConfirmingId: (id: string | null) => void;
  notify: Notifier["notify"];
  dismissKey: Notifier["dismissKey"];
  onModelLoaded: () => Promise<unknown>;
}

// RunState は、1回の送信(run)の間だけ使う値。
export interface RunState {
  id: string;      // 送り先の会話の ID
  manual: boolean; // 「今すぐ要約」(返事は生成しない)
  // userItemId は、新しい発言を送ったときのその表示の id(作り直す・今すぐ要約では null)。
  // l.userItemId は会話を開き直すと null になるが、こちらは送信の間変わらない(「作り直す」を出すかに使う)
  userItemId: number | null;
  l: Live;
  errors: ErrorNote[];  // この送信で届いたエラー(runErrors にも同じ配列が入る)
  userSaved: boolean;   // 送った発言を Go が保存したか(user イベントが来たか)
  compacted: boolean;   // 今すぐ要約で、要約が保存された
  failed: boolean;      // エラーが届いた(一覧の印を赤にする)
  ended: boolean;       // done が届いた・呼び出しが失敗した(この送信の終わりを済ませた)
  finish: () => void;   // run の待ちを終える(ended も立てる)
  d: RunDeps;
}

// 生成中の返事を書き換える。表示していない会話なら、覚えておくだけ
export function show(rs: RunState, patch: Partial<AssistantView>) {
  const { l } = rs;
  l.view = { ...l.view, ...patch };
  if (l.itemId !== null) rs.d.updateAssistant(l.itemId, patch);
}

// 答えまでの過程の枠(ツールを呼んだ回があるときだけ出す)の見出し。answering は最後の答えを書き始めたか
function liveProcess(rs: RunState, answering: boolean): Partial<AssistantView> {
  const { l } = rs;
  if (!l.view.steps?.length) return {};
  const sec = secSince(l.processStart);
  const thought = !!l.view.thinking || l.view.steps.some(s => s.thinking);
  const count = toolCount(l.view.steps);
  if (answering) return { processLabel: (thought ? thinkLabel(sec) : `ツールの使用(${sec}秒)`) + count };
  return { processLabel: (thought ? `思考中… ${sec}秒` : `ツールを使用中… ${sec}秒`) + count };
}

// 表示している会話なら開き直す(要約の区切りと薄い表示を、保存された内容から作り直す)。
// 生成中なら、開き直したあとに生成中の吹き出しが末尾に足し直される
export function reopen(rs: RunState) {
  const { d, id } = rs;
  if (d.viewing.current === id) d.open(id).catch(err => d.addError(errorMessage(err)));
}

// 終わったら、Go が保存した返事とツールの結果で吹き出しを置き換える(統計や「思考の過程(N秒)」も付く)
export function done(rs: RunState) {
  const { l, d, id } = rs;
  const first = l.saved[0], last = l.saved[l.saved.length - 1];
  if (l.itemId !== null) {
    if (first) {
      d.updateAssistant(l.itemId, turnView(l.saved));
      d.setSaved(l.itemId, { id: first.id, created_at: last.created_at });
    } else d.remove(l.itemId); // 何も生成されなかった(今すぐ要約もここ)
  } else if (first && d.viewing.current === id) {
    // 会話を開き直している最中に終わった。保存された返事が読めるように開き直す
    d.open(id).catch(() => {});
  }
}

// エラーは、見ている会話なら表示に出し、ほかの会話なら開いたときに出すよう持っておく。
// 横に「作り直す」を出してよいのは、作り直すと止まった返事をもう一度作れるとき(0048 の D8):
//   - 今すぐ要約(manual)のエラーには出さない(返事を作っていない)
//   - 注意(管理者が使えないようにしたモデルなど)には出さない(作り直しても同じ理由で断られる)
//   - 新しい発言を送ったのに、Go が保存する前に止まった(会話の上限を超える、など)ときは出さない。
//     発言は入力欄に戻り、作り直すと1つ前の返事が作り直されてしまうため(2026-11-21、ユーザーと決めた)
export function showError(rs: RunState, text: string, caution?: boolean) {
  rs.failed = true;
  const retry = !rs.manual && !caution && (rs.userItemId === null || rs.userSaved);
  rs.errors.push({ text, caution, retry }); // runErrors にも入る(同じ配列)。ほかの会話を見ているなら、開いたときに出る
  if (rs.d.viewing.current === rs.id) rs.d.addError(text, caution, retry);
}

// applyEvent は、chat イベント1つを生成中の返事に書く。返事は Send の戻り値ではなく、chat イベントで少しずつ届く。done が来たら終わり。
export function applyEvent(rs: RunState, ev: ChatEvent) {
  const { l, d, id } = rs;
  if (ev.conversation_id !== id) return;
  switch (ev.type) {
    case "done":
      return onDone(rs);
    case "user":
      // 送信した発言が保存された。ID を付けておくと、あとで truncate や要約で外れたときに薄く表示できる。
      // 発言の下の時刻も、保存した時刻(Go の時計)で出す
      if (l.userItemId !== null && ev.message) d.setSaved(l.userItemId, ev.message);
      rs.userSaved = true;
      return;
    case "prompt":
      // prompt が届いた時点で、Go はユーザーの発言とタイトルを保存し終えている。一覧のタイトルを先に更新する
      d.setPrompts(p => ({ ...p, [id]: { text: ev.text ?? "", format: ev.format ?? "" } }));
      if (!l.processStart) l.processStart = performance.now();
      d.reloadList().catch(() => {});
      return;
    case "usage":
      d.setUsage(id, ev.usage ?? null);
      return;
    case "summarizing":
      // 要約を作り始めた(何回かに分けて要約するときは、そのたびに来る)
      show(rs, { summarizing: true, summary: "", waiting: true });
      return;
    case "summary":
      show(rs, { summary: (l.view.summary ?? "") + (ev.text ?? "") });
      return;
    case "compact":
      return onCompact(rs, ev);
    case "reply":
      return onReply(rs, ev);
    case "confirm":
      return onConfirm(rs, ev);
    case "tool_output":
      return onToolOutput(rs, ev);
    case "tool_result":
      return onToolResult(rs, ev);
    case "check_start":
      return onCheckStart(rs, ev);
    case "check_result":
      return onCheckResult(rs, ev);
    case "error":
      // caution は、理由と対処を書いた断り(管理者が使えないようにしたモデル、など。0018 の決定事項 13)。赤ではなく注意で出す
      showError(rs, ev.error ?? "", ev.caution);
      return;
    case "model_loading":
      // 送信の前に、この会話のモデルを読み込んでいる(モデルの違う会話に切り替えた最初の送信。数秒〜十数秒)
      d.notify(ev.text ?? "", { key: "model", sticky: true });
      return;
    case "model":
      d.notify(ev.text ?? "", { key: "model" });
      d.onModelLoaded().catch(() => {});
      return;
    case "notice":
      // エラーではないお知らせ(今すぐ要約で、要約するものが無かった、など)。会話の表示ではなくトーストに出す
      if (d.viewing.current === id) d.notify(ev.text ?? "", { ms: 8000 });
      return;
    case "thinking":
      return onThinking(rs, ev);
    case "content":
      return onContent(rs, ev);
  }
}

function onDone(rs: RunState) {
  const { d, l } = rs;
  d.setConfirmingId(null);
  // 確認の途中で止めた(確認の結果は保存されない)。実行中のカードを消す
  if (l.check && l.checkItemId !== null) d.remove(l.checkItemId);
  l.check = null;
  // 会話のモデルを読み込めずに終わったとき(使えないモデルなど)は、出したままの「読み込み中…」を消す(読み込めたら model で置き換え済み)
  if (rs.failed) d.dismissKey("model");
  done(rs);
  d.live.current = null; // 開き直しても、もう生成中の吹き出しは足さない
  if (rs.manual && rs.compacted) reopen(rs);
  rs.finish();
}

function onCompact(rs: RunState, ev: ChatEvent) {
  const c = ev.compact;
  if (c?.method === "elide") {
    // 今の組の中の compact(0040)。送信の途中で起きるので、要約の知らせと同じ吹き出しの中に出す
    show(rs, { elideNote: elideText(c.dropped, c.before_tokens, c.after_tokens) });
    return;
  }
  if (!c || c.method !== "summary") return; // truncate は、メーターと薄い表示で分かる
  // 失敗したときは、途中まで書いた要約の文を残す(畳んで出す。なぜ失敗したかを見られるように)
  show(rs, {
    summarizing: false, summary: "", waiting: true,
    compactNote: c.error || undefined, compactDraft: (c.error && rs.l.view.summary) || undefined,
  });
  if (c.error) return;
  if (rs.manual) rs.compacted = true;
  else reopen(rs); // 返事を書いている間に、区切りと薄い表示が見えるように
}

function onReply(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  // 返事を1件保存した。ツールを呼んだ回なら、カードの並ぶ「回」にして、次の回の思考と答えを空から書き始める
  if (!ev.reply) return;
  l.saved.push(ev.reply);
  if (ev.reply.tool_calls?.length) {
    show(rs, { steps: turnView(l.saved).steps, thinking: "", thinkLabel: "", content: "", waiting: true });
    show(rs, liveProcess(rs, false));
  }
}

function onConfirm(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  // ツールを実行する前に、確認を待っている。そのカードに差分と「実行する / 拒否」を出す
  if (!ev.confirm) return;
  l.confirm = ev.confirm;
  rs.d.setConfirmingId(rs.id);
  // 待っているのはモデルではなくユーザーなので、「応答待ち…」は消す(答えたら結果が届いたときに戻す)
  show(rs, { steps: withConfirm(turnView(l.saved).steps, l.confirm), waiting: false });
}

function onToolResult(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  // ツールの結果を保存した。結果の無いカードは「実行中」と出ている。確認を待っていたなら、答えが出た
  if (!ev.message) return;
  // 確認を待っていたなら、答えが出た(ふつうは答えた時点で外している。answer)
  if (l.confirm) {
    l.confirm = null;
    rs.d.setConfirmingId(null);
  }
  show(rs, { waiting: true }); // 次はモデルが結果を読んで続きを書く
  l.output = ""; // 途中の出力は見せるだけ。結果のカードは今までどおり畳んだ1行にする
  l.saved.push(ev.message);
  show(rs, { steps: turnView(l.saved).steps });
  show(rs, liveProcess(rs, false));
}

// liveMax は、実行中の出力をためておく文字数。カードには最後の数行しか出さないので、前は捨てる
const liveMax = 8000;

function onToolOutput(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  if (l.check) return onCheckOutput(rs, ev);
  // 実行中のツールの出力(go test の出力など。0077)。届くたびに、実行中のカードの下の枠を最後の数行で入れ替える
  l.output = (l.output + (ev.text ?? "")).slice(-liveMax);
  show(rs, { steps: withOutput(turnView(l.saved).steps, lastLines(l.output, LIVE_LINES)) });
}

// ---- 返事のあとの確認(0078)-----------------------------------------------------------------

// onCheckStart: モデルが答え終わり、アプリが go build・go test を動かし始めた。
// ここまでの吹き出しを保存された内容で書き終え(done と同じ)、その下に実行中の確認のカードを出す
function onCheckStart(rs: RunState, ev: ChatEvent) {
  const { l, d } = rs;
  done(rs);
  l.saved = []; // 書き終えた分は保存済み(開き直したときは、保存された発言の側に出る)
  l.itemId = null;
  l.output = "";
  l.check = { command: ev.text ?? "", running: true };
  l.checkItemId = d.viewing.current === rs.id ? d.addCheck(l.check) : null;
}

function onCheckOutput(rs: RunState, ev: ChatEvent) {
  const { l, d } = rs;
  l.output = (l.output + (ev.text ?? "")).slice(-liveMax);
  l.check = { ...l.check!, output: lastLines(l.output, LIVE_LINES) };
  if (l.checkItemId !== null) d.updateCheck(l.checkItemId, l.check);
}

// onCheckResult: 確認の結果を保存した。落ちて直させるなら、新しい吹き出しで直しの回を書き始める。
// 通った・確かめていない・落ちたまま止めたときは、このあと done が来る
function onCheckResult(rs: RunState, ev: ChatEvent) {
  const { l, d } = rs;
  if (!ev.message?.check) return;
  const view = checkView(ev.message);
  if (l.checkItemId !== null) d.updateCheck(l.checkItemId, view);
  l.check = null;
  l.checkItemId = null;
  l.output = "";
  if (view.passed || view.skipped || view.stopped) return;
  l.view = { generating: true, waiting: true, thinking: "", thinkLabel: "", content: "" };
  l.processStart = performance.now();
  l.itemId = d.viewing.current === rs.id ? d.addAssistant(l.view) : null;
}

function onThinking(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  // 思考は畳んだ状態で出し、クリックで開いたときだけ中身を見せる
  if (!l.view.thinking) l.thinkStart = performance.now();
  const sec = secSince(l.thinkStart);
  show(rs, {
    waiting: false,
    thinking: l.view.thinking + (ev.text ?? ""),
    thinkLabel: l.view.content ? thinkLabel(sec) : `思考中… ${sec}秒`,
  });
  if (!l.view.content) show(rs, liveProcess(rs, false));
}

function onContent(rs: RunState, ev: ChatEvent) {
  const { l } = rs;
  const patch: Partial<AssistantView> = { waiting: false, content: l.view.content + (ev.text ?? "") };
  if (l.view.thinking && !l.view.content) patch.thinkLabel = thinkLabel(secSince(l.thinkStart));
  if (!l.view.content) Object.assign(patch, liveProcess(rs, true));
  show(rs, patch);
}

// elideText は、古い一歩を省略して渡したお知らせの文(0040)。results は札にした結果の数(思考だけを空にした一歩は数えない)
function elideText(results: number, before: number, after: number): string {
  const tokens = `(${before.toLocaleString()} → ${after.toLocaleString()} トークン)`;
  return results > 0
    ? `会話の上限に収めるため、この返事の途中で前に使ったツールの結果 ${results} 件を省いてモデルに渡しました${tokens}`
    : `会話の上限に収めるため、この返事の途中の前の思考を省いてモデルに渡しました${tokens}`;
}
