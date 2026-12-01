// OriginNote は、aibow-cli で作った会話の印(0074)。入力欄の上(ワークスペースとツールの並び)に、押せない形で出す。
// aibow-cli はツール・MCP のサーバー・フォルダをその回の引数で決め、会話には残さない(0071)。
// なのでここで続けると、プロファイルの設定のツールで続く(メモ帳の binder などは無い)。それを、マウスを乗せた説明で知らせる。
// 一覧の印(ConversationList の端末のアイコン)と同じアイコンにする。
import { LuSquareTerminal } from "react-icons/lu";

export const CLI_ORIGIN = "aibow-cli";

export const CLI_ORIGIN_TITLE =
  "aibow-cli で作った会話です。ツール・MCP のサーバー・フォルダは aibow-cli を呼んだときの引数で決めていたので、ここではこの会話のツール(プロファイルの設定)で続きます";

export function OriginNote() {
  return (
    <span className="origin-note" title={CLI_ORIGIN_TITLE}>
      <LuSquareTerminal className="icon" />
      <span>aibow-cli</span>
    </span>
  );
}
