// useToolContext.ts: 会話のツールが使うもの(MCP のサーバー・ワークスペース)と、開いている会話のツールが動く場所(App.tsx から出した。0070)。
//
// 入力欄の上(ChatInput)と会話の設定の画面の両方が、同じ値(サーバーのワークスペース・ツールが使うフォルダ・選べる MCP のサーバー)を使う。
import { useCallback, useEffect, useState } from "react";
import { ChatService, isBrowser } from "../backend";
import { errorMessage } from "../errors";
import { grantedWorkspace } from "../profileRules";
import { mainFolder, useWorkspaces } from "../workspaces";
import type { ServerInfo } from "../../bindings/github.com/secondarykey/aibow/mcp/client";
import type { ConversationSettings, Profile } from "../../bindings/github.com/secondarykey/aibow";
import type { WorkspaceList } from "../../bindings/github.com/secondarykey/aibow/ui";
import type { Conversations } from "../useConversations";

export interface ToolContextInput {
  convs: Conversations;
  currentId: string | null;
  settings: ConversationSettings | null; // 開いている会話の設定(新しい会話の画面では、これから作る会話の設定)
  profile: Profile | null;               // 開いている会話のプロファイル(新しい会話の画面では、選んだプロファイル)
  addError(text: string): void;
}

export interface ToolContext {
  mcpServers: ServerInfo[]; // 会話で選べる MCP のサーバー(全部)
  reloadMcp(): void;
  workspaces: WorkspaceList;
  reloadWorkspaces(): void;
  serverWorkspace: string;      // 会話のサーバーのワークスペース(名前だけ。使えなければ空)
  browserOnlyWorkspace: string; // ブラウザでだけ使えるサーバーのワークスペース(古い aibow-server につないだアプリ。0064)
  workDir: string;              // ツールが使うフォルダ。無ければ空
  convServers: ServerInfo[];    // この会話で選べる MCP のサーバー
}

export function useToolContext({ convs, currentId, settings, profile, addError }: ToolContextInput): ToolContext {
  // 会話で選べる MCP のサーバー(settings.json に書いたもの全部)。起動したときと、ツールの扱い(確認しない)を変えたときに読む
  const [mcpServers, setMcpServers] = useState<ServerInfo[]>([]);
  // ブラウザでは aibow-server の設定に書いた MCP のサーバー(0024)
  const reloadMcp = useCallback(() => {
    ChatService.MCPServers().then(
      s => setMcpServers(s ?? []),
      err => addError(`MCP のサーバーの一覧を取得できません: ${errorMessage(err)}`),
    );
  }, [addError]);
  useEffect(reloadMcp, [reloadMcp]);
  // その PC のワークスペース(入力欄の上で選ぶ・設定の画面で変える。0035。ブラウザでは空)
  const [workspaces, reloadWorkspaces] = useWorkspaces(addError);

  // サーバーのワークスペースをこの画面で使えるか(0067)。ブラウザはいつも。サーバーモードのアプリは aibow-server が新しい版のとき
  // (古ければ、アプリのツールは手元のワークスペースで動くので、0064 の知らせを出す)。会話を開くたびに確かめ直す(aibow-server を入れ替えたときのため)
  const [serverWsUsable, setServerWsUsable] = useState(isBrowser);
  useEffect(() => {
    if (isBrowser) return;
    ChatService.ServerWorkspacesUsable().then(u => setServerWsUsable(!!u), () => {});
  }, [currentId]);

  // 会話のサーバーのワークスペース(名前だけ。0065)。開いている会話は Go が決めたもの、新しい会話の画面は選んだプロファイルのもの。
  // サーバーモードのアプリも、aibow-server が新しい版ならブラウザと同じ(ファイルのツールは aibow-server の口越し。手元のワークスペースは使わない。0067)
  const serverWorkspace = !serverWsUsable ? "" : convs.current ? convs.current.workspace ?? "" : grantedWorkspace(profile);
  // 古い aibow-server につないだアプリで、会話のプロファイルにサーバーのワークスペースがあるとき(0064)。アプリのツールは手元のワークスペースで動くので、
  // そのことを知らせるためだけに使う(ツールの作業フォルダにはしない)。開いている会話でもプロファイルの決まりから決める
  // (Go の会話の詳細の workspace は、使えるときだけ入る)。アプリモードのプロファイルは配らないので、いつも空になる
  const browserOnlyWorkspace = isBrowser || serverWsUsable ? "" : grantedWorkspace(profile);
  // ツールが使うフォルダ(サーバーのワークスペースならその名前、アプリはワークスペースのメインのフォルダ)。無ければ空。作業フォルダが要るツールの印に使う
  const workDir = isBrowser || serverWorkspace ? serverWorkspace : mainFolder(workspaces.workspaces?.find(w => w.id === settings?.workspace))?.path ?? "";
  // 会話で選べる MCP のサーバー。サーバーモードのアプリのサーバーのワークスペースの会話では、${workdir} を使うものを出さない(この PC のフォルダが無いため。0067 の決定事項 3)
  const convServers = !isBrowser && serverWorkspace ? mcpServers.filter(s => !s.uses_work_dir) : mcpServers;

  return { mcpServers, reloadMcp, workspaces, reloadWorkspaces, serverWorkspace, browserOnlyWorkspace, workDir, convServers };
}
