// App.tsx: 画面全体。左に会話の一覧(ウィンドウの上から下まで。上のハンバーガーで開閉)、
// 右に「タイトルバー(Frameless のため自前。開いている会話の名前)+ チャット(下に入力欄とモデルの選択)」。
// 会話を開いていないとき(起動時・「+ 新規」)は、チャットの代わりに新しい会話の画面(入力欄が真ん中)を出す。
// 設定は別の画面として扱い、一覧の下の「設定」で開くと、チャットの代わりに会話の場所に出す(SettingsView。新しい会話の既定・アプリ全体)。
// 入力欄の下(メーターの右)の歯車で開く会話の設定(ConversationSettingsView。その会話だけの設定)も同じく会話の場所に出す。
// どちらも「会話に戻る」・一覧で会話を選ぶ・「+ 新規」で閉じる。
// 一覧と会話の間の仕切り(Splitter)をドラッグすると、一覧の幅が変わる。
// ウィンドウが狭い(720px 以下)ときは、一覧を開くと会話を押しのけず、会話の上に重ねて出す。
// 狭くなったときに一覧が開いていたら自動で閉じる(会話の場所が狭くなりすぎないように)。
//
//	useTranscript    … 画面に並べる表示(吹き出し・エラー)
//	useToasts        … 右上に出して数秒で消えるお知らせ(モデルの読み込みなど)
//	useModels        … モデルの一覧と切り替え(Go の ChatService.Models / SwitchModel)
//	useConversations … 会話の一覧・開いている会話・会話ごとの設定
//	useChat          … 送信・今すぐ要約・停止(Go の ChatService.Send / Compact と chat イベント)
//	useAppSettings   … アプリの設定(GPU の層数)と新しい会話の既定(会話の上限・返事の上限も入る)
//
// App のための部分は app/ に分けてある(0070)。App はこれらと部品を呼んで並べる:
//
//	useScreenErrors        … 画面のエラーを、設定などの画面に出すか会話の表示に出すか
//	useStartup             … 起動の読み込みと、いつ読み直すか(aibow-server に戻った・つなぎ直した・ウィンドウに戻った など)
//	useSharedConversations … ほかの人の会話の一覧と、読んでいる会話
//	useViews               … 会話の場所に何を出すか(設定・管理・会話の設定・worktree の差分)と、その切り替え
//	useListPanel           … 会話の一覧の開け閉めと幅・F2 で名前を変える
//	useToolContext         … MCP のサーバー・ワークスペースと、開いている会話のツールが動く場所
//	useConversationNotices … 見ていない会話の様子のトースト
//	ChatInput(components/)… 入力欄とその上の帯・下のモデルの選択とメーター
//
// 会話の履歴と設定は Go が SQLite に保存している。画面は表示と入力に専念する。
// Go のメソッドは、wails3 generate bindings が作った frontend/bindings の関数として呼ぶ。
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranscript } from "./transcript";
import { Toasts, useToasts } from "./toast";
import { useModels } from "./useModels";
import { ServerContext } from "./serverContext";
import type { Busy } from "./useModels";
import { NIL, useConversations } from "./useConversations";
import { useChat } from "./useChat";
import { useAttachments } from "./attachments";
import { useAppSettings } from "./useAppSettings";
import { TitleBar } from "./components/TitleBar";
import { ConversationList } from "./components/ConversationList";
import { Splitter } from "./components/Splitter";
import { ChatView } from "./components/ChatView";
import { NewChat } from "./components/NewChat";
import { SettingsView } from "./components/SettingsView";
import { AdminView, canAdmin } from "./components/AdminView";
import { ConversationSettingsView } from "./components/ConversationSettingsView";
import { ReadView } from "./components/ReadView";
import { AdminReadMark, OwnMarks, ReceivedMark } from "./components/ConversationMarks";
import { sharedBanner, showName } from "./directory";
import { WorktreeDiff } from "./components/WorktreeDiff";
import { ChatInput } from "./components/ChatInput";
import { useWorktree } from "./worktree";
import { ChatService, isBrowser } from "./backend";
import { useUnsaved } from "./unsaved";
import { useScreenErrors } from "./app/useScreenErrors";
import { useListPanel } from "./app/useListPanel";
import { useSharedConversations } from "./app/useSharedConversations";
import { useViews } from "./app/useViews";
import { useConversationNotices } from "./app/useConversationNotices";
import { useStartup } from "./app/useStartup";
import { useToolContext } from "./app/useToolContext";
import { ImeFocusRelay } from "./imeFocus";
import { errorMessage, operationEvents } from "./errors";
import { setTheme } from "./theme";
import type { Jump } from "./bodySearch";
import type { SearchHit } from "../bindings/github.com/secondarykey/aibow";

export default function App() {
  // 生成とモデルの読み込みは同時にできない(Go 側のコンテキストが1つしかないため)
  const [busy, setBusy] = useState<Busy>("idle");
  // 入力欄に打っている文。設定の画面を開くと入力欄は消えるので、戻ったときに続きを打てるようにここで持つ
  const [text, setText] = useState("");
  // 入力欄にフォーカスを移す合図。会話を開いた・「+ 新規」を押したあとに進める(Composer の focusKey)
  const [focusKey, setFocusKey] = useState(0);
  const focusInput = () => setFocusKey(n => n + 1);

  const transcript = useTranscript();
  const toasts = useToasts();
  // 画面を離れる操作(会話を選ぶ・「+ 新規」・設定や管理の画面を開け閉めする)は、保存していない変更があれば先に知らせる(0053 の決定事項 16)
  const { guard } = useUnsaved();
  const models = useModels(toasts, transcript, setBusy);
  // 画面のエラー(設定などの画面に出すか、会話の表示に出すか。app/useScreenErrors.ts)
  const { screenErrors, clearScreenErrors, inOpScope, addRecordError, addError } = useScreenErrors(transcript.addError, models);
  const convs = useConversations(addError);
  // 送信・生成のエラーは、設定の画面を開いている間に届いても会話の表示に残す(記録なので、次の操作で消さない)
  const chat = useChat({ ...transcript, addError: addRecordError }, setBusy, convs, toasts, models.reload);
  const app = useAppSettings({ addError });
  // 入力欄で読み込んだファイル(0030)。送り先の会話(新しい会話の画面では、これから作る会話の設定)で、会話の上限に入るかを Go が数える
  const attachTarget = useCallback(
    () => ({ id: convs.current?.conversation.id ?? NIL, draft: convs.current ? null : convs.draft }),
    [convs.current, convs.draft],
  );
  const attachments = useAttachments(attachTarget, addError);
  // 画面の明るさ: Go から届いた設定・設定の画面で選んだ値を効かせる(届くまでは前回の写し。theme.ts)
  const theme = app.settings?.display.theme;
  useEffect(() => {
    if (theme !== undefined) setTheme(theme);
  }, [theme]);

  const currentId = convs.current?.conversation.id ?? null;
  // 起動の読み込みと、いつ読み直すか(app/useStartup.ts)
  useStartup({ convs, models, app, chat, busy, currentId, addError });
  const unavailable = busy === "unavailable";

  const home = convs.current === null;
  // ほかの人の会話(共有された会話・管理者が読む)の一覧と、読んでいる会話(app/useSharedConversations.ts)
  const { reading, setReading, shared, reloadShared, onSetInactive, copyReading } = useSharedConversations({ convs, toasts, focusInput, addError });
  // 会話の場所に何を出すかと、その切り替え(app/useViews.ts)。
  // 切り替えると、狭いときに重ねて出している一覧を閉じる。一覧(下の useListPanel)は設定・管理の画面を開いているか(offChat)で出方が変わるので、
  // 先に useViews を呼び、閉じる関数は押したときに list から読む(押せるのは描画が済んだあとなので、list はもうある)
  const {
    settingsOpen, setSettingsOpen, adminOpen, setAdminOpen, settingsTab, setConvSettingsOpen, diffOpen, setDiffOpen,
    offChat, showConvSettings, opScope,
    onNew, onNewIn, toggleSettings, toggleAdmin, openAccount, openConvSettings, onOpenShared, onOpen,
  } = useViews({
    guard, closeOverlay: () => list.closeOverlay(), clearScreenErrors, convs, resetTranscript: () => transcript.reset([]), focusInput, addError,
    reading, setReading, reloadShared, currentId, home,
  });
  inOpScope.current = opScope;
  // 会話の一覧の開け閉めと幅・F2 で名前を変える(app/useListPanel.ts)
  const list = useListPanel({ offChat, currentId, unavailable });
  const { wideOpen, overlay, setListOpen, onToggleOpen, listWidth, renamingId, setRenamingId, endRename } = list;

  // 本文に当たった発言へ飛ぶ(0072)。抜き出しを押したら会話を開き(開いている会話でも開き直す)、開いた会話の表示(ChatView)が飛ぶ。
  // 開き直すのは、この画面で送った返事は表示の中に保存された発言の ID がまだ無く、飛ぶ先を探せないため。
  // その会話で生成している間は開き直さない(生成中の返事の表示を作り直さないように)
  const [jump, setJump] = useState<Jump | null>(null);
  const jumpSeq = useRef(0);
  const onOpenHit = (hit: SearchHit) => {
    const id = hit.conversation_id;
    const reload = !(id === currentId && id === chat.generatingId && !offChat && !reading);
    setJump({ conversationId: id, messageId: hit.message_id, field: hit.field, word: hit.match, seq: ++jumpSeq.current, reload });
    if (reload) onOpen(id);
    else list.closeOverlay();
  };

  // 開いている会話の設定(新しい会話の画面では、これから作る会話の設定 = 選んだプロファイルの写し)
  const settings = convs.current?.conversation.settings ?? convs.draft;
  // worktree で作業するか(0039)。アプリだけ。作るのは送信の途中なので、状態は Go の知らせで取り直す(worktree.ts)
  const worktree = useWorktree(convs.current?.conversation.id ?? null, isBrowser ? null : settings ?? null, addError);
  // 開いている会話のプロファイル(新しい会話の画面では、選んだプロファイル)。固定・使えないを画面に出すため(0014)
  const profile = convs.current ? convs.current.profile : convs.profiles.find(i => i.profile.id === convs.draftProfile)?.profile ?? null;
  // 会話のツールが使うもの(MCP のサーバー・ワークスペース)と、開いている会話のツールが動く場所(app/useToolContext.ts)
  const tools = useToolContext({ convs, currentId, settings, profile, addError });
  const { mcpServers, reloadMcp, workspaces, reloadWorkspaces, serverWorkspace, workDir, convServers } = tools;
  // 入力欄とモデルの選択。チャットの画面では下に、新しい会話の画面では真ん中に出す(components/ChatInput.tsx)
  const input = (
    <ChatInput
      text={text}
      setText={setText}
      busy={busy}
      home={home}
      focusKey={focusKey}
      focusInput={focusInput}
      currentId={currentId}
      convs={convs}
      chat={chat}
      models={models}
      attachments={attachments}
      settings={settings}
      profile={profile}
      tools={tools}
      worktree={worktree}
      onOpenDiff={() => setDiffOpen(true)}
      openConvSettings={openConvSettings}
      notify={text => toasts.notify(text)}
      addError={addError}
    />
  );

  // タイトルバーに出す名前は一覧から取る(名前の変更や最初の送信で付いたタイトルが、すぐ反映されるように)
  const currentEntry = convs.list.find(c => c.id === currentId);
  const convTitle = currentEntry?.title || "新しい会話";
  // ほかの人の会話を読んでいる間は、その会話の名前を出す(会話の場所の出し分けと同じ順:設定 → 管理 → 読む → 会話の設定 → 会話)
  const readTitle = reading ? reading.conversation.title || "新しい会話" : null;
  const title = settingsOpen ? "設定" : adminOpen ? "管理" : readTitle ?? (showConvSettings ? "会話の設定" : convTitle);
  // 名前の横の印は一覧の行と同じもの(ConversationMarks.tsx)。会話を出しているときだけ付ける
  const titleMarks = settingsOpen || adminOpen ? null
    : reading ? (reading.by_admin
      ? <AdminReadMark title={`管理者として ${showName(reading.owner_name, reading.owner_display)} の会話を読んでいます(記録が残ります)`} />
      : <ReceivedMark title={sharedBanner(reading)} />)
    : showConvSettings || !currentEntry ? null
    : <OwnMarks origin={currentEntry.origin} share={currentEntry.share} />;

  // ブラウザのタブの題名は、開いている会話の名前(タブが並んでも見分けられるように。0016 の 9-3)。
  // デスクトップのウィンドウの名前は Go が決める(タスクバーに出る。main.go)ので変えない
  const tabTitle = readTitle ?? (currentId ? convTitle : null);
  useEffect(() => {
    if (isBrowser) document.title = tabTitle ? `${tabTitle} - AIBow` : "AIBow";
  }, [tabTitle]);

  // 見ていない会話の様子をトーストで知らせる(app/useConversationNotices.ts)
  useConversationNotices({ list: convs.list, toasts, onOpen, ended: chat.ended, confirmingId: chat.confirmingId, currentId });
  // プロファイルを変えたら、一覧と、開いている会話の設定(固定した項目)・新しい会話の画面の写しを読み直す
  const onProfilesChanged = () => {
    convs.reloadProfiles().catch(err => addError(errorMessage(err)));
    app.reload().catch(() => {});
  };
  // 会話の上限・返事の上限を変えて保存する前に、作業領域をその大きさで作り直してみる。入らなければ reject し、画面は保存しない(下書きは残る)。
  // VRAM に入らないことを、送信したときではなく保存したときに分かるようにするため(0009。0053 で「適用」を画面の「保存」に入れた)。
  // 作り直したときだけトーストで知らせる(作り直さずに済んだときは、保存しただけなので出さない。0053 の決定事項 14)
  const tryLimits = async (history: number, reply: number) => {
    setBusy("loading");
    try {
      const changed = await ChatService.TryLimits(history, reply); // 失敗したら Go 側で元の大きさに戻している
      if (changed) {
        const size = (history + reply).toLocaleString();
        toasts.notify(`会話の上限 ${history.toLocaleString()} + 返事の上限 ${reply.toLocaleString()} = 作業領域 ${size} トークンに作り直しました(モデルは読み直していません)`);
      }
    } finally {
      await models.reload().catch(() => {});
      setBusy("idle");
    }
  };

  // 会話の場所に出すもの: 設定の画面 / 新しい会話の画面 / チャット
  let content;
  const viewErrors = screenErrors;
  if (settingsOpen) {
    content = (
      <SettingsView
        key={settingsTab.n}
        initialTab={settingsTab.tab}
        errors={viewErrors}
        onClose={() => guard(() => setSettingsOpen(false))}
        app={app.settings}
        models={models.models}
        modelState={models}
        servers={mcpServers}
        onProfilesChanged={onProfilesChanged}
        onTryLimits={tryLimits}
        onError={addError}
        appDisabled={busy !== "idle"}
        // 起動に失敗したとき(lib が無いなど)も、aibow-server にはつなげるようにする(つなぐなら lib は要らない)
        connectDisabled={busy === "generating" || busy === "loading"}
        onDisplayChange={app.setDisplay}
        onToolsChanged={() => {
          reloadMcp();
          convs.refreshUsage().catch(err => addError(errorMessage(err)));
        }}
        onNotice={text => toasts.notify(text, { ms: 8000 })}
        workspaces={workspaces}
        onWorkspacesChanged={reloadWorkspaces}
      />
    );
  } else if (adminOpen) {
    content = (
      <AdminView
        errors={viewErrors}
        onClose={() => guard(() => setAdminOpen(false))}
        onError={addError}
        onReadConversation={onOpenShared}
        models={models}
        servers={mcpServers}
        appDisabled={busy !== "idle"}
        onToolsChanged={() => {
          reloadMcp();
          convs.refreshUsage().catch(err => addError(errorMessage(err)));
        }}
        onTryLimits={tryLimits}
        onProfilesChanged={onProfilesChanged}
      />
    );
  } else if (reading) {
    content = <ReadView read={reading} pinQuestion={app.settings?.display.pin_question ?? false} onCopy={copyReading} />;
  } else if (showConvSettings && convs.current) {
    const current = convs.current.conversation.settings;
    content = (
      <ConversationSettingsView
        id={convs.current.conversation.id}
        title={convTitle}
        onRename={title => convs.rename(convs.current!.conversation.id, title).catch(err => addError(errorMessage(err)))}
        settings={current}
        models={models.models}
        errors={viewErrors}
        onClose={() => guard(() => {
          setConvSettingsOpen(false);
          focusInput();
        })}
        onSave={convs.saveSettings}
        onError={addError}
        worktree={worktree.state}
        onRenameWorktree={name =>
          ChatService.SetWorktreeName(convs.current!.conversation.id, name)
            .catch(err => {
              addError(errorMessage(err));
              throw err;
            })
            .finally(worktree.reload)}
        profile={convs.current.profile}
        serverWorkspace={serverWorkspace}
        workDir={workDir}
        onSaveToProfile={() => {
          const id = convs.current!.conversation.id;
          const p = convs.current!.profile;
          if (!p) return;
          convs.flushSettings()
            .then(() => ChatService.SaveToProfile(id, p.id))
            .then(() => {
              toasts.notify(`この会話の設定を、プロファイル「${p.name}」に保存しました`);
              onProfilesChanged();
            })
            .catch(err => addError(errorMessage(err)));
        }}
        onSaveAsProfile={name => {
          const id = convs.current!.conversation.id;
          convs.flushSettings()
            .then(() => ChatService.SaveAsProfile(id, name))
            .then(p => {
              toasts.notify(`この会話の設定から、プロファイル「${p.name}」を作りました`);
              onProfilesChanged();
            })
            .catch(err => addError(errorMessage(err)));
        }}
        lastPrompt={chat.lastPrompt}
        lastPromptFormat={chat.lastPromptFormat}
        servers={convServers}
        limitsDisabled={busy !== "idle"}
        onTryLimits={tryLimits}
        share={convs.current.conversation.share ?? ""}
        shareWith={convs.current.conversation.share_with ?? []}
        shareGroups={convs.current.conversation.share_groups ?? []}
        onShare={(share, users, groups) => {
          const id = convs.current!.conversation.id;
          ChatService.SetConversationShare(id, share, users, groups)
            .then(() => Promise.all([convs.open(id), convs.reloadList()])) // 共有の印(この画面と一覧)を読み直す
            .catch(err => addError(errorMessage(err)));
        }}
      />
    );
  } else if (home) {
    content = (
      <NewChat
        items={transcript.items}
        profiles={convs.profiles}
        profile={convs.draftProfile}
        onProfile={id => convs.selectProfile(id).catch(err => addError(errorMessage(err)))}
      >
        {input}
      </NewChat>
    );
  } else {
    content = (
      <section className="center">
        <ChatView
          items={transcript.items}
          firstId={convs.current?.usage?.first_id ?? null}
          conversationId={currentId}
          pinQuestion={app.settings?.display.pin_question ?? false}
          jump={jump?.conversationId === currentId ? jump : null}
          onStop={chat.stop}
          onAnswer={chat.answer}
          retry={{ disabled: busy !== "idle", onRegenerate: chat.regenerate, onResend: chat.resend }}
          exclude={{
            disabled: unavailable || (chat.generatingId !== null && chat.generatingId === currentId),
            // 吹き出しを「モデルに渡さない」にする / 戻す(0011)。Go が吹き出し1つ分の発言に印を付け、メーターを数え直す
            onChange: (msgId, excluded) => {
              if (!currentId) return;
              ChatService.SetExcluded(currentId, msgId, excluded).then(
                () => {
                  transcript.setExcluded(msgId, excluded);
                  convs.refreshUsage().catch(err => addError(errorMessage(err)));
                },
                err => addError(errorMessage(err)),
              );
            },
          }}
          discard={{
            disabled: unavailable || (chat.generatingId !== null && chat.generatingId === currentId),
            // 送ったファイルを捨てる(0030 の決定事項 26〜28)。Go が中身を消し、札は「消去済み」にしてメーターを数え直す
            onDiscard: fileId => {
              if (!currentId) return;
              ChatService.DiscardFile(currentId, fileId).then(
                () => {
                  transcript.discardFile(fileId);
                  convs.refreshUsage().catch(err => addError(errorMessage(err)));
                },
                err => addError(errorMessage(err)),
              );
            },
          }}
        />
        {input}
      </section>
    );
  }
  // 設定・管理・会話の設定の画面のエラーは、次の操作で消す(errors.ts の operationEvents)。消すのは表示の起点を進めるだけで、
  // 会話の表示のエラー(どこで失敗したかの記録)はそのまま。display: contents の箱なので、並べ方(main の flex の子)は変わらない
  if (opScope) {
    content = <div className="op-scope" {...operationEvents(clearScreenErrors)}>{content}</div>;
  }

  const listProps = {
    server: models.server,
    serverError: models.serverError,
    list: convs.list,
    currentId,
    generatingId: chat.generatingId,
    waitingId: chat.confirmingId,
    ended: chat.ended,
    disabled: unavailable,
    onOpen,
    onNew,
    onDelete: (id: string) => convs.remove(id).then(focusInput, err => addError(errorMessage(err))),
    onRename: (id: string, title: string) => convs.rename(id, title).catch(err => addError(errorMessage(err))),
    renamingId,
    onStartRename: setRenamingId,
    onEndRename: endRename,
    settingsOpen,
    onToggleSettings: toggleSettings,
    adminOpen,
    canAdmin: canAdmin(models.manage),
    onToggleAdmin: toggleAdmin,
    onOpenAccount: openAccount,
    onToggleOpen,
    // 設定・管理の画面を開いている間は、開いている会話を選んだ色にしない(その会話の設定を触っているように見えないように。決定事項 11)
    showCurrent: !offChat,
    width: listWidth.width,
    shared,
    readingId: reading?.conversation.id ?? null,
    onOpenShared,
    onOpenHit,
    onSetInactive,
    workspaces: workspaces.workspaces ?? [],
    currentWorkspace: convs.current ? convs.current.conversation.settings.workspace ?? "" : null,
    onNewIn,
  };

  // aibow-server につないでいるか(上限の欄の説明を変える。0015)
  const server = models.server ? { url: models.server, nCtx: models.current?.n_ctx ?? 0 } : null;

  return (
    <ServerContext.Provider value={server}>
      {/* 狭いときは、ここ(会話の横)はいつも畳んだ細い列で、開いた一覧は下の overlay に重ねて出す */}
      <ConversationList {...listProps} open={wideOpen} />
      {wideOpen && (
        <Splitter width={listWidth.width} onResize={listWidth.set} onCommit={listWidth.commit} onReset={listWidth.reset} />
      )}
      <div className="workspace">
        {/* ブラウザにはブラウザのタイトルバーがあるので、ウィンドウのボタンのあるタイトルバーは出さない(0016 の 17) */}
        {!isBrowser && <TitleBar title={title} marks={titleMarks} />}
        <main>{content}</main>
      </div>
      {overlay && (
        // 後ろの影を押したら閉じる(一覧の中を押したときは閉じない)
        <div className="list-overlay" onMouseDown={e => e.target === e.currentTarget && setListOpen(false)}>
          <ConversationList {...listProps} open />
        </div>
      )}
      <Toasts toasts={toasts.toasts} onDismiss={toasts.dismiss} />
      {diffOpen && convs.current && worktree.state?.active && (
        <WorktreeDiff
          id={convs.current.conversation.id}
          state={worktree.state}
          generating={chat.generatingId === convs.current.conversation.id}
          onClose={() => { setDiffOpen(false); focusInput(); }}
          onChanged={worktree.reload}
          onDiscarded={() => {
            // Go は会話の切り替えも外している。画面の会話の設定もそれに合わせる(保存し直しても同じ値)
            convs.updateSettings({ worktree: false });
            worktree.reload();
          }}
          onNotice={text => toasts.notify(text, { ms: 8000 })}
        />
      )}
      <ImeFocusRelay />
    </ServerContext.Provider>
  );
}
