// ChatInput.tsx: 入力欄と、その上の帯(ワークスペース・worktree・aibow-cli で作った会話の印・この会話のツール)と、下のモデルの選択・メーター(App.tsx から出した。0070)。
// チャットの画面では下に、新しい会話の画面では真ん中に出す。
import type { Dispatch, SetStateAction } from "react";
import { LuSettings } from "react-icons/lu";
import { isBrowser } from "../backend";
import type { ConversationSettings, Profile } from "../../bindings/github.com/secondarykey/aibow";
import type { Attachments } from "../attachments";
import type { ToolContext } from "../app/useToolContext";
import { FIX, fixedTitle, lockOf, locked } from "../profileRules";
import type { Chat } from "../useChat";
import type { Conversations } from "../useConversations";
import type { Busy, Models } from "../useModels";
import type { Worktree } from "../worktree";
import { Composer } from "./Composer";
import { Meter } from "./Meter";
import { ModelBar } from "./ModelBar";
import { CLI_ORIGIN, OriginNote } from "./OriginNote";
import { ToolBar } from "./ToolBar";
import { BrowserOnlyFolderNote, FolderBar, WorkspaceBar } from "./WorkspaceBar";
import { WorktreeBar } from "./WorktreeBar";

interface Props {
  text: string; // 入力欄に打っている文(設定の画面を開くと入力欄は消えるので、App が持つ)
  setText: Dispatch<SetStateAction<string>>;
  busy: Busy;
  home: boolean;            // 新しい会話の画面
  focusKey: number;         // 進めると入力欄にフォーカスを移す
  focusInput(): void;
  currentId: string | null;
  convs: Conversations;
  chat: Chat;
  models: Models;
  attachments: Attachments;
  settings: ConversationSettings | null; // 開いている会話の設定(新しい会話の画面では、これから作る会話の設定)
  profile: Profile | null;
  tools: ToolContext;
  worktree: Worktree;
  onOpenDiff(): void;         // worktree の差分の画面を開く
  openConvSettings(): void;   // 会話の設定の画面を開く
  notify(text: string): void;
  addError(text: string): void;
}

export function ChatInput(p: Props) {
  const { busy, convs, chat, models, attachments, settings, profile, worktree, focusInput } = p;
  const { serverWorkspace, browserOnlyWorkspace, workDir, convServers, workspaces } = p.tools;
  const unavailable = busy === "unavailable";
  // 送信できない理由。別の会話で生成中なら、会話を読むことはできるが送信はできない
  const blockedReason =
    busy === "generating" && chat.generatingId !== p.currentId ? "別の会話で返事を生成中です"
      : busy === "generating" ? "返事を生成中です"
        : busy === "loading" ? "モデルを読み込み中です"
          : undefined;
  const canSend = busy === "idle" && (convs.current !== null || convs.draft !== null);
  const lock = lockOf(profile);
  return (
    <>
      <Composer
        text={p.text}
        onTextChange={p.setText}
        canSend={canSend}
        blockedReason={blockedReason}
        home={p.home}
        focusKey={p.focusKey}
        onSend={async t => {
          // 送れなかった(発言が保存されなかった)ら、打った文と読み込んだファイルを入力欄に戻す。その間に打ち始めていたら、そちらを残す
          const files = attachments.take();
          if (!(await chat.send(t, files))) {
            p.setText(cur => cur || t);
            attachments.restore(files);
          }
        }}
        files={attachments.files}
        onAddFiles={fs => void attachments.add(fs)}
        onRemoveFile={attachments.remove}
        top={settings && (
          // 入力欄の上: ワークスペースと、この会話のツール(どちらも会話ごとの設定)。
          // ブラウザの会話はワークスペースを選ばない(ツールはサーバーの PC で動くため。0024 の決定事項 17)。
          // 配られたプロファイルにサーバーのワークスペースがあれば、その名前を押せない形で出す(決定事項 26・0065 の決定事項 19)。
          // サーバーモードのアプリも同じで、そのときは手元のワークスペースと worktree を出さない(0067 の決定事項 2)
          <div className="composer-top">
            {serverWorkspace && <FolderBar name={serverWorkspace} />}
            {!isBrowser && !serverWorkspace && (
              <WorkspaceBar
                workspaces={workspaces.workspaces ?? []}
                selected={settings.workspace ?? ""}
                onChange={workspace => {
                  convs.updateSettings({ workspace });
                  focusInput();
                }}
                onCreated={p.tools.reloadWorkspaces}
                onNotice={text => p.notify(text)}
                onError={p.addError}
              />
            )}
            {browserOnlyWorkspace && <BrowserOnlyFolderNote name={browserOnlyWorkspace} />}
            {convs.current?.conversation.origin === CLI_ORIGIN && <OriginNote />}
            {!isBrowser && !serverWorkspace && settings.workspace && worktree.state && (
              <WorktreeBar
                state={worktree.state}
                on={!!settings.worktree}
                changes={worktree.changes}
                onToggle={on => {
                  convs.updateSettings({ worktree: on });
                  focusInput();
                }}
                onOpenDiff={p.onOpenDiff}
              />
            )}
            <ToolBar
              builtinOn={!settings.builtin_off}
              servers={convServers}
              selected={settings.mcp_servers ?? []}
              workDir={workDir}
              profile={profile}
              onBuiltinChange={on => convs.updateSettings({ builtin_off: !on })}
              onServersChange={mcp_servers => convs.updateSettings({ mcp_servers })}
            />
          </div>
        )}
      />
      <ModelBar
        models={models}
        disabled={busy !== "idle"}
        size={settings ? settings.history_tokens + settings.reply_tokens : undefined}
        selected={settings?.model || undefined}
        lockReason={lock && locked(lock, FIX.model) ? fixedTitle(lock) : undefined}
        // 選ぶのは「この会話のモデル」(新しい会話の画面では、これから作る会話のモデル。0014 の 3)。
        // 選んでも読み込まず、会話のモデルを変えるだけ。読み込むのは送信(作り直す・今すぐ要約も)の前(Go の ensureModel)。
        // aibow-server 越しでは、選んだときに読み込んでも送信までにほかの人に入れ替えられることがあり、どのみち読み直すため
        // (0014 の「あとから決めたこと(2026-10-31)」)。それまでは枠の破線と吹き出しで見せる
        onSelect={id => convs.updateSettings({ model: id })}
      >
        {convs.current && (
          // summary の会話では、メーターのトークン数を押すと今すぐ要約する(最近の発言は会話の上限の半分まで残す)
          <>
            <Meter
              usage={convs.current.usage}
              onCompact={convs.current.conversation.settings.compact === "summary" ? chat.compact : undefined}
              compactDisabled={busy !== "idle"}
            />
            {/* 会話の設定。会話の一覧を畳んでいても開けるよう、一覧ではなくここに置く(2026-10-15、ユーザーの指示) */}
            <button className="icon-btn conv-settings" title="会話の設定" disabled={unavailable} onClick={() => p.openConvSettings()}>
              <LuSettings />
            </button>
          </>
        )}
      </ModelBar>
    </>
  );
}
