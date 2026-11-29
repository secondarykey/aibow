// useConversationNotices.ts: 見ていない会話の様子(返事が終わった・エラーで終わった・確認を待っている)をトーストで知らせる(App.tsx から出した。0070)。
import { useEffect, useRef } from "react";
import type { Conversations } from "../useConversations";
import type { Ended } from "../useChat";
import type { Notifier } from "../toast";

export interface NoticesInput {
  list: Conversations["list"]; // 会話の一覧(トーストに出す名前を取る)
  toasts: Notifier;
  onOpen(id: string): void;    // トーストを押したら、その会話を開く
  ended: Record<string, Ended>; // ほかの会話を見ている間に送信が終わった会話(useChat)
  confirmingId: string | null;  // ツールの実行前の確認を待っている会話(useChat)
  currentId: string | null;
}

export function useConversationNotices({ list, toasts, onOpen, ended, confirmingId, currentId }: NoticesInput) {
  // 見ていない会話の様子をトーストで知らせる(返事が終わった・エラーで終わった・確認を待っている)。
  // 見ている会話は表示で分かるので出さない。押すとその会話を開く。会話ごとに key を分け、新しい様子で置き換える
  const notifyConversation = (id: string, what: "done" | "error" | "waiting") => {
    const name = `「${list.find(c => c.id === id)?.title || "新しい会話"}」`;
    const text = what === "done" ? `${name}の返事が終わりました`
      : what === "error" ? `${name}がエラーで終わりました`
        : `${name}でツールの実行の確認を待っています`;
    toasts.notify(text, {
      key: `conversation:${id}`,
      ms: what === "done" ? 6000 : 10000,
      tone: what === "error" ? "error" : undefined,
      onClick: () => onOpen(id),
      hint: "押すとこの会話を開きます",
    });
  };
  // 終わった会話(useChat の ended)が増えたら知らせる。開いて消えたときは知らせない
  const lastEnded = useRef(ended);
  useEffect(() => {
    for (const [id, how] of Object.entries(ended)) {
      if (lastEnded.current[id] !== how) notifyConversation(id, how);
    }
    lastEnded.current = ended;
  }, [ended]);
  // 確認を待ち始めた会話が、見ている会話でなければ知らせる
  useEffect(() => {
    const id = confirmingId;
    if (id !== null && id !== currentId) notifyConversation(id, "waiting");
  }, [confirmingId]);
  // 会話を開いたら、その会話のトーストは要らないので消す
  useEffect(() => {
    if (currentId !== null) toasts.dismissKey(`conversation:${currentId}`);
  }, [currentId]);
}
