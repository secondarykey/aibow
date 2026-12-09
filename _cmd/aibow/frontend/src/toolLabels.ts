// 組み込みのツール(aibow の中で動くツール)の日本語の説明。モデルに見せる説明は英語。
// ツールのカードでは名前にマウスを乗せると出し、プロファイルの「ツール」では名前の横に出す。
export const TOOL_LABELS: Record<string, string> = {
  get_current_time: "現在の日時を調べる",
  calculate: "式を計算する",
  fetch_url: "URL のページを読む",
  list_files: "作業フォルダの中のファイルを並べる",
  read_file: "作業フォルダの中のファイルを読む",
  search_files: "作業フォルダの中のファイルから、合う行を探す",
  write_file: "作業フォルダの中のファイルを丸ごと書く",
  edit_file: "作業フォルダの中のファイルの一部を置き換える",
  update_plan: "作業の予定をチェックリストとして書く",
  run_command: "作業フォルダでコマンドを実行する",
};

// 確認のカードの「今後も同じ答えにする」が何に効くか(0076 の決定事項 10)。ツールの名前に効くツールは、そのツールの呼び出しすべてに効く。
// run_command はコマンドの頭に効くので、ここには入れない(ToolCard が頭を並べる)
const TOOL_SCOPES: Record<string, string> = {
  write_file: "のすべてのファイル",
  edit_file: "のすべてのファイル",
  fetch_url: "のすべての URL",
};

// scopeOf は、ツール name(MCP のツールならサーバーの名前 server と、サーバーの名前を外した名前)の「今後も同じ」の効く先。
export function scopeOf(name: string, server?: string): string {
  if (server) return `${server} の ${name} のすべての呼び出し`;
  return `${name} ${TOOL_SCOPES[name] ?? "のすべての呼び出し"}`;
}
