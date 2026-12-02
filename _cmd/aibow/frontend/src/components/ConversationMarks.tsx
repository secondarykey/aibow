// ConversationMarks.tsx: 会話の名前の横に出す印(aibow-cli で作った・共有している・共有された)。
// 会話の一覧の行(ConversationList)と、会話の上のタイトルバー(TitleBar)の両方で使い、アイコンとマウスを乗せた説明をそろえる。
// 印は一覧と同じ順(aibow-cli → 共有)。共有された会話は、受け取った側の共有のアイコンを強調の色にして見分ける(0055)。
import { LuEye, LuShare2, LuSquareTerminal } from "react-icons/lu";
import { CLI_ORIGIN } from "./OriginNote";

// OwnMarks は自分の会話の印。どれも当てはまらなければ何も出さない
export function OwnMarks({ origin, share }: { origin?: string; share?: string }) {
  return (
    <>
      {origin === CLI_ORIGIN && <LuSquareTerminal className="origin-mark" title="aibow-cli で作った会話" />}
      {share && <LuShare2 className="share-mark" title={share === "all" ? "全員に共有している" : "指定した人に共有している"} />}
    </>
  );
}

// ReceivedMark はほかの人に共有された会話の印。title が無ければ、行や名前にマウスを乗せた説明に任せる
export function ReceivedMark({ title }: { title?: string }) {
  return <LuShare2 className="share-mark received" title={title} />;
}

// AdminReadMark は、管理者として(共有されていない)ほかの人の会話を読んでいる印。読む画面の上の帯と同じアイコン
export function AdminReadMark({ title }: { title: string }) {
  return <LuEye className="share-mark admin-read" title={title} />;
}
