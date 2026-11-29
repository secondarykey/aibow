// useSharedConversations.ts: ほかの人の会話(共有された会話・管理者が読む。0018 の 11-2)の一覧と、読んでいる会話(App.tsx から出した。0070)。
//
// 読む画面を開くのは画面の切り替え(useViews の onOpenShared)。ここは一覧・読んでいる会話・複製・非アクティブにする、を持つ。
import { useCallback, useEffect, useState } from "react";
import { ChatService, me, onWindowFocus } from "../backend";
import { showName } from "../directory";
import { errorMessage } from "../errors";
import type { ConversationRef, SharedRead } from "../../bindings/github.com/secondarykey/aibow";
import type { Conversations } from "../useConversations";
import type { Notifier } from "../toast";

export interface SharedInput {
  convs: Conversations;
  toasts: Notifier;
  focusInput(): void;
  addError(text: string): void;
}

export function useSharedConversations({ convs, toasts, focusInput, addError }: SharedInput) {
  // ほかの人の会話を読むだけで開いているとき(共有された会話・管理者が読む。0018 の 11-2)
  const [reading, setReading] = useState<SharedRead | null>(null);
  const [shared, setShared] = useState<ConversationRef[]>([]);
  const reloadShared = useCallback(() => {
    if (!me.login) return; // ログインの要らない形(1人)には、ほかの人がいない
    ChatService.SharedConversations().then(list => setShared(list ?? []), () => {});
  }, []);
  useEffect(() => {
    reloadShared();
    return onWindowFocus(reloadShared); // ほかの人が共有した・やめたことを、ウィンドウに戻ったときに拾う
  }, [reloadShared]);
  // 会話を非アクティブにする / 戻す(0055)。付けた人の一覧だけが変わるので、変えたほうの一覧を読み直す
  const onSetInactive = (id: string, isShared: boolean, inactive: boolean) => {
    ChatService.SetConversationInactive(id, inactive)
      .then(() => (isShared ? reloadShared() : convs.reloadList()))
      .catch(err => {
        addError(errorMessage(err));
        if (isShared) reloadShared(); // 共有をやめられたなど。一覧から消す
      });
  };
  // 写して続ける:写した会話(自分の会話)を開く
  const copyReading = () => {
    if (!reading) return;
    ChatService.CopyShared(reading.conversation.id)
      .then(c => {
        setReading(null);
        toasts.notify(`${showName(reading.owner_name, reading.owner_display, true)} の会話を複製しました`);
        return convs.reloadList().then(() => convs.open(c.id));
      })
      .then(focusInput, err => addError(errorMessage(err)));
  };

  return { reading, setReading, shared, reloadShared, onSetInactive, copyReading };
}
