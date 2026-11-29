// useViews.ts: 会話の場所に何を出すか(設定・管理・会話の設定・worktree の差分)と、その切り替え(App.tsx から出した。0070)。
//
// 会話を選ぶ・「+ 新規」・共有された会話を読む、も画面を閉じて移るので、ここに置く。
// 画面を離れる操作は、保存していない変更があれば先に知らせる(guard。0053 の決定事項 16)。
import { useEffect, useState } from "react";
import { ChatService } from "../backend";
import { errorMessage } from "../errors";
import type { SharedRead } from "../../bindings/github.com/secondarykey/aibow";
import type { Tab as SettingsTab } from "../components/SettingsView";
import type { Conversations } from "../useConversations";

export interface ViewsInput {
  guard(proceed: () => void): void;
  // closeOverlay は、狭いときに重ねて出している一覧を閉じる(useListPanel)。押したときにだけ呼ぶ
  closeOverlay(): void;
  clearScreenErrors(): void;
  convs: Conversations;
  resetTranscript(): void; // 会話の表示を空にする
  focusInput(): void;
  addError(text: string): void;
  reading: SharedRead | null; // 読んでいるほかの人の会話(useSharedConversations)
  setReading(r: SharedRead | null): void;
  reloadShared(): void;
  currentId: string | null;
  home: boolean; // 新しい会話の画面
}

export function useViews(v: ViewsInput) {
  const { guard, closeOverlay, convs, focusInput, addError, reading, setReading, currentId, home } = v;
  // 設定の画面を開いているか。開いている間は、チャット(か新しい会話の画面)の代わりに設定を出す
  const [settingsOpen, setSettingsOpenState] = useState(false);
  // 管理の画面(0032)。設定の画面と同じ場所に出す別の画面で、同時には開かない
  const [adminOpen, setAdminOpen] = useState(false);
  // setSettingsOpen は設定の画面を開く / 閉じる。管理の画面は閉じる(会話を選ぶ・「+ 新規」などは、どちらの画面も閉じる。同時には開かない)
  const setSettingsOpen = (open: boolean) => {
    setSettingsOpenState(open);
    setAdminOpen(false);
  };
  // 設定の画面を開いたときのタブ(左下の名前のメニューの「アカウント」から開くと account。開き直すたびに作り直すので key も持つ)
  const [settingsTab, setSettingsTab] = useState<{ tab: SettingsTab; n: number }>({ tab: "basic", n: 0 });
  // 会話の設定の画面を開いているか。開いている会話の設定を出す
  const [convSettingsOpen, setConvSettingsOpen] = useState(false);
  const [diffOpen, setDiffOpen] = useState(false); // worktree の差分の画面(0039)
  // 設定・管理の画面を開いているか(会話の外にいる。一覧を畳んだ細い列にする。0063)
  const offChat = settingsOpen || adminOpen;
  const showConvSettings = convSettingsOpen && convs.current !== null;
  // 設定・管理・会話の設定の画面を出しているか(この間に出たエラーは、その画面に出し、次の操作で消す。0043)
  const opScope = settingsOpen || adminOpen || (!reading && showConvSettings);

  // 開いている会話が無くなった(削除して新しい会話の画面に戻った)ら、会話の設定の画面も閉じる
  useEffect(() => {
    if (currentId === null) setConvSettingsOpen(false);
  }, [currentId]);
  useEffect(() => setDiffOpen(false), [currentId]); // 別の会話を開いたら差分の画面を閉じる

  // 「+ 新規」: 新しい会話の画面に移る。会話そのものは、そこで最初に送信したときに作る
  const onNew = () => guard(onNewNow);
  const onNewNow = () => {
    // 設定の画面・管理の画面から戻ってきたときは、新しい会話の画面で選んでいたワークスペースを残す(0049 の決定事項 1。
    // 設定を見に行っただけで、選んだものが消えないように)。新しい会話の画面にいて押したときだけ、下で外す
    const fromSettings = settingsOpen || adminOpen;
    closeOverlay();
    setSettingsOpen(false); // 設定の画面を開いていたら閉じて、新しい会話の画面に戻る
    setConvSettingsOpen(false);
    if (reading) {
      setReading(null);
      convs.goHome().then(focusInput, err => addError(errorMessage(err)));
      return;
    }
    if (home) {
      // すでに新しい会話の画面なら、入力欄に戻すだけ。ただしワークスペースは外す
      // (「+ 新規」はワークスペースを選ばない。0035。一覧のまとまりの「+」で選んでいたときも、ここでは外す。0038)
      if (convs.draft?.workspace && !fromSettings) convs.updateSettings({ workspace: "" });
      // この画面のエラーはまだ会話が無いときのもの(記録する会話が無い)ので、「+ 新規」で新しく始めるときに消す。
      // 会話から移ったとき(下の goHome)は、useChat が表示を空にしている
      v.resetTranscript();
      focusInput();
      return;
    }
    convs.goHome().then(focusInput, err => addError(errorMessage(err)));
  };
  // 一覧のまとまりの「+」(並べ方がワークスペースごとのとき。0038): そのワークスペースを選んだ新しい会話の画面に移る。
  // 上の「+ 新規」と違い、利用者がワークスペースを選んで押しているので、選んでおいてよい(0035 の「前回のワークスペースを選ばない」とは別)。
  // 「ワークスペースなし」の「+」は workspace が "" で、設定の画面から戻ったときも含めて必ず外す(0051 の決定事項 2)
  const onNewIn = (workspace: string) => guard(() => onNewInNow(workspace));
  const onNewInNow = (workspace: string) => {
    closeOverlay();
    setSettingsOpen(false);
    setConvSettingsOpen(false);
    const wasReading = reading !== null;
    if (wasReading) setReading(null);
    const ready = home && !wasReading ? Promise.resolve() : convs.goHome();
    ready.then(() => {
      convs.updateSettings({ workspace });
      focusInput();
    }, err => addError(errorMessage(err)));
  };

  // 画面を開くときは、前に開いていたときのエラーを持ち越さない
  const markSettingsFrom = v.clearScreenErrors;
  const toggleSettings = () => guard(toggleSettingsNow);
  const toggleSettingsNow = () => {
    closeOverlay();
    if (!settingsOpen) markSettingsFrom();
    setConvSettingsOpen(false); // 会話の設定の画面からは、設定の画面に切り替える
    setAdminOpen(false);        // 管理の画面からも、設定の画面に切り替える
    setSettingsTab(t => ({ tab: "basic", n: t.n + 1 }));
    setSettingsOpenState(o => !o);
  };
  // 歯車の隣の盾: 管理の画面を開く / 閉じる(0032 の決定事項 5)
  const toggleAdmin = () => guard(toggleAdminNow);
  const toggleAdminNow = () => {
    closeOverlay();
    if (!adminOpen) markSettingsFrom();
    setConvSettingsOpen(false);
    setSettingsOpenState(false);
    setAdminOpen(o => !o);
  };
  // 左下の名前のメニューの「アカウント」: 設定の画面を「アカウント」のタブで開く(開いていても切り替える。0031 の決定事項 46)
  const openAccount = () => guard(openAccountNow);
  const openAccountNow = () => {
    closeOverlay();
    if (!settingsOpen) markSettingsFrom();
    setConvSettingsOpen(false);
    setSettingsTab(t => ({ tab: "account", n: t.n + 1 }));
    setSettingsOpen(true);
  };
  // メーターの右の歯車: 開いている会話の設定の画面を開く(閉じるのは「会話に戻る」など。開いている間は入力欄ごと隠れる)
  const openConvSettings = () => {
    closeOverlay();
    setSettingsOpen(false);
    markSettingsFrom();
    setConvSettingsOpen(true);
  };
  // 共有された会話・管理者が読む会話を、読むだけで開く
  const onOpenShared = (id: string) => guard(() => onOpenSharedNow(id));
  const onOpenSharedNow = (id: string) => {
    closeOverlay();
    ChatService.ReadConversation(id).then(
      r => {
        setSettingsOpen(false);
        setConvSettingsOpen(false);
        setReading(r);
      },
      err => {
        addError(errorMessage(err));
        v.reloadShared();
      },
    );
  };

  // 一覧で会話を選んだら、設定の画面を閉じてその会話を出す
  const onOpen = (id: string) => guard(() => onOpenNow(id));
  const onOpenNow = (id: string) => {
    closeOverlay();
    setSettingsOpen(false);
    setConvSettingsOpen(false);
    setReading(null);
    convs.open(id).then(focusInput, err => addError(errorMessage(err)));
  };

  return {
    settingsOpen, setSettingsOpen, adminOpen, setAdminOpen, settingsTab, convSettingsOpen, setConvSettingsOpen, diffOpen, setDiffOpen,
    offChat, showConvSettings, opScope,
    onNew, onNewIn, toggleSettings, toggleAdmin, openAccount, openConvSettings, onOpenShared, onOpen,
  };
}
