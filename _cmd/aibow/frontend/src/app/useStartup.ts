// useStartup.ts: 起動の読み込みと、いつ読み直すか(App.tsx から出した。0070)。
//
// 読み直すのは: aibow-server に戻ったとき・知らせ(SSE)をつなぎ直したとき・ウィンドウに戻ったとき・
// 読み込んでいるモデルが変わったとき・返事を書き終えたとき。開いている会話は覚えておき、次の起動で開く。
import { useEffect, useRef } from "react";
import { onReconnect } from "../backend";
import { errorMessage } from "../errors";
import { STORED_LAST_CONVERSATION, loadStored, saveStored } from "../stored";
import type { AppSettingsState } from "../useAppSettings";
import type { Chat } from "../useChat";
import type { Conversations } from "../useConversations";
import type { Busy, Models } from "../useModels";

export interface StartupInput {
  convs: Conversations;
  models: Models;
  app: AppSettingsState;
  chat: Chat;
  busy: Busy;
  currentId: string | null;
  addError(text: string): void;
}

export function useStartup({ convs, models, app, chat, busy, currentId, addError }: StartupInput) {
  // 起動時: 最後に開いていた会話(無ければ新しい会話の画面)に移ってから、モデルの一覧を取る。
  // 画面を移ると表示が作り直されるので、「読み込み中…」のメモが消えないよう、この順にする。
  // StrictMode では effect が2回呼ばれるので、1回だけにする(2回だと会話が2つ作られることがある)
  const started = useRef(false);
  const restored = useRef(false); // 起動時に最後の会話を開き終えたか(開いている会話を覚え始める合図)
  // 起動時に会話を読めなかったか(aibow-server が止まっていた)。読めないと、最後の会話も開かず、新しい会話の画面の設定(draft)も無いまま
  // (送信できず、プロファイルも選べない)になるので、つながったときに起動時の読み込みからやり直す(下の effect)
  const initFailed = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    (async () => {
      const initErr = await convs.init(loadStored(STORED_LAST_CONVERSATION)).then(() => null, (err: unknown) => err);
      initFailed.current = initErr !== null;
      restored.current = true;
      const ok = await models.reload().catch(err => {
        addError(`モデル一覧を取得できません: ${errorMessage(err)}`);
        return false;
      });
      if (!ok) return; // 起動に失敗している。理由は useModels が出している
      // aibow-server につながらないときは、useModels がカードを1回出している。会話と設定も同じ理由で読めないが、
      // 同じ理由のカードは addError が重ねて出さない(つながったら読み直す。下の effect)
      if (initErr) addError(`会話を読み込めません: ${errorMessage(initErr)}`);
      await app.reload().catch(err => addError(`設定を読み込めません: ${errorMessage(err)}`));
    })();
  }, [convs.init, models.reload, app.reload, addError]);

  // aibow-server につながったら(起動したときに止まっていた・途中で止まった)、読めなかった設定と会話の一覧を読み直す。
  // 起動時に会話を読めず、まだ何も開いていない(会話も新しい会話の画面の設定も無い)ままなら、起動時と同じく最後の会話を開く
  // (一覧だけを読み直すと、一覧は出ても送信できない画面のまま残り、「+ 新規」を押すまで抜けられなかった)
  const serverError = models.serverError;
  const wasDown = useRef(false);
  const emptyScreen = useRef(false);
  emptyScreen.current = convs.current === null && convs.draft === null;
  useEffect(() => {
    if (serverError) {
      wasDown.current = true;
      return;
    }
    if (!wasDown.current) return;
    wasDown.current = false;
    app.reload().catch(err => addError(`設定を読み込めません: ${errorMessage(err)}`));
    if (initFailed.current && emptyScreen.current) {
      convs.init(loadStored(STORED_LAST_CONVERSATION)).then(
        () => { initFailed.current = false; },
        err => addError(`会話を読み込めません: ${errorMessage(err)}`),
      );
      return;
    }
    initFailed.current = false; // 会話を開いた・新しい会話の画面に移ったあとは、やり直さない(利用者が選んだ画面を変えない)
    convs.reloadList().catch(err => addError(`会話を読み込めません: ${errorMessage(err)}`));
  }, [serverError, app.reload, convs.init, convs.reloadList, addError]);

  // GPU に載せる層の数はモデルごとに覚えている(0014 の 4)ので、読み込んでいるモデルが変わったら設定の画面の値を取り直す
  const currentModel = models.current?.id;
  useEffect(() => {
    if (currentModel && restored.current) app.reload().catch(() => {});
  }, [currentModel, app.reload]);

  // モデルや上限が変わると、同じ会話でもトークン数(メーター)が変わるので数え直す
  // (新しい会話の既定を変えても今の会話には効かないので、見るのは作業領域の設定だけ)
  useEffect(() => {
    convs.refreshUsage().catch(() => {});
  }, [models.current?.id, models.current?.n_ctx, app.settings?.workspace, convs.refreshUsage]);

  // 返事を書き終えたら、モデルの情報を取り直す(送信の前に作業領域を作り直していることがあるため。モデルの選択の吹き出しの「作業領域」)
  const prevBusy = useRef(busy);
  useEffect(() => {
    if (prevBusy.current === "generating" && busy === "idle") models.reload().catch(() => {});
    prevBusy.current = busy;
  }, [busy, models.reload]);

  // ウィンドウに戻ってきたら一覧を作り直す(aibow を起動したまま ollama pull したときのため)。
  // 会話の一覧も取り直す(ブラウザのタブを2つ開いて、片方で会話を作った・消したとき。0016 の 9-3)
  useEffect(() => {
    const onFocus = () => {
      if (busy === "idle") models.reload().catch(() => {});
      convs.reloadList().catch(() => {});
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [busy, models.reload, convs.reloadList]);

  // 開いている会話を覚えておき、次の起動で開く(新しい会話の画面なら消す)。
  // 起動して最後の会話を開くまで(restored)は、まだ何も開いていない(null)ので覚え直さない
  useEffect(() => {
    if (restored.current) saveStored(STORED_LAST_CONVERSATION, currentId);
  }, [currentId]);

  // 知らせ(SSE)のつながりが切れて、つなぎ直したら、切れている間のことを取り直す(ブラウザだけ。0016 の 9-3)。
  // 生成中の会話は、送信の終わりで開き直す(useChat)ので、ここでは開き直さない。
  // ただし確認を待っていたら、そのカードは今出す(答えるまで送信が進まないため。0024 の決定事項 15)
  const reconnectState = useRef({ currentId, generatingId: chat.generatingId });
  reconnectState.current = { currentId, generatingId: chat.generatingId };
  useEffect(() => onReconnect(() => {
    const { currentId, generatingId } = reconnectState.current;
    convs.reloadList().catch(() => {});
    models.reload().catch(() => {});
    if (currentId && currentId !== generatingId) convs.open(currentId).catch(err => addError(errorMessage(err)));
    chat.resync();
  }), [convs.reloadList, convs.open, models.reload, addError, chat.resync]);
}
