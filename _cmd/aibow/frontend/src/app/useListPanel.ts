// useListPanel.ts: 会話の一覧の開け閉めと幅、F2 で名前を変える(App.tsx から出した。0070)。
//
// 一覧を開いているかは、ウィンドウの広さ(狭いときは会話の上に重ねて出す)・設定や管理の画面を開いているか(畳んだ細い列にする)で変わる。
// 覚えるのは、広いときに自分で開け閉めした状態だけ(stored.ts)。
import { useEffect, useRef, useState } from "react";
import { useListWidth } from "../components/Splitter";
import { NARROW_QUERY, useMediaQuery } from "../mediaQuery";
import { STORED_LIST_OPEN, loadStored, saveStored } from "../stored";

// wideListOpen は、広いときに一覧を開いておくか(ハンバーガーで自分で開け閉めしたとき覚えたもの。覚えていなければ開く)
function wideListOpen(): boolean {
  return loadStored(STORED_LIST_OPEN) !== "false";
}

export interface ListPanelInput {
  offChat: boolean;         // 設定・管理の画面を開いているか
  currentId: string | null; // 開いている会話
  unavailable: boolean;     // 起動に失敗して、何もできない
}

export function useListPanel({ offChat, currentId, unavailable }: ListPanelInput) {
  const narrow = useMediaQuery(NARROW_QUERY);
  // 一覧を開いているか。広いときは、広いときに自分で開け閉めした状態(stored.ts。起動をまたいで覚える)にする。狭いときは閉じて始める
  const [listOpen, setListOpen] = useState(
    () => !window.matchMedia(NARROW_QUERY).matches && wideListOpen(),
  );
  // 狭くなったら一覧を閉じる。狭いまま開いたときは、閉じずに会話の上に重ねて出す(overlay)。
  // 広くなったら、広いときに自分で開け閉めした状態に戻す(狭いときに重ねて出していたかどうかは引き継がない)
  useEffect(() => {
    setListOpen(!narrow && wideListOpen());
  }, [narrow]);
  // 設定・管理の画面を開いている間は、広いときも一覧を畳んだ細い列にする(会話の外にいることを、一覧の出方で見せる。0063 の決定事項 2・9)。
  // 覚えている開け閉め(listOpen と STORED_LIST_OPEN)は変えず、渡す値だけを変えるので、閉じて会話に戻ると開く前の開け閉めに戻る。
  // その間にハンバーガーを押したら、そのときだけ一覧を開く(peek。決定事項 10)。設定・管理を閉じた・開き直したら戻す
  const [peek, setPeek] = useState(false);
  useEffect(() => setPeek(false), [offChat]);
  // 広いときに会話の横に出す一覧が開いているか(狭いときは listOpen を overlay で重ねて出すので、今のまま。決定事項 12)
  const wideOpen = !narrow && (offChat ? peek : listOpen);
  // shownOpen は、今見えている一覧が開いているか。setShown はそれを開け閉めする(F2 で名前を変えるために開くときなど。覚えない)
  const shownOpen = narrow ? listOpen : wideOpen;
  const setShown = (open: boolean) => (!narrow && offChat ? setPeek(open) : setListOpen(open));
  const overlay = narrow && listOpen;
  // 重ねて出している一覧は、会話を選ぶ・「+ 新規」・「設定」を押したら閉じる(選んだものが見えるように)
  const closeOverlay = () => {
    if (overlay) setListOpen(false);
  };
  useEffect(() => {
    if (!overlay) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setListOpen(false);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [overlay]);
  const listWidth = useListWidth(); // 会話の一覧の幅(一覧の右の仕切りで変える)

  // ハンバーガー: 一覧を開け閉めする
  const onToggleOpen = () => {
    // 設定・管理の画面を開いている間に開け閉めするのは、そのときだけ(覚えない。0063 の決定事項 10)
    if (!narrow && offChat) {
      setPeek(!peek);
      return;
    }
    // 自分で開け閉めしたときだけ覚える(狭くなって自動で閉じた・F2 のために開いた、は覚えない)。
    // 狭いときに重ねて出す一覧は、そのときだけのものなので覚えない
    if (!narrow) saveStored(STORED_LIST_OPEN, String(!listOpen));
    setListOpen(!listOpen);
  };

  // 名前を変えている会話。一覧のダブルクリックか F2 で入力欄になる。
  // 狭いときに重ねて出す一覧は、1回目のクリックで会話を開いて閉じてしまい、ダブルクリックが届かない。そこで F2 でも入れるようにし、
  // 一覧の外(入力欄など)で押しても効くよう、状態は一覧ではなくここで持つ(狭いときは一覧が2つ出ているため)
  const [renamingId, setRenamingId] = useState<string | null>(null);
  // F2 のために一覧を開いたか。開いたのなら、名前を決めたら閉じて元に戻す
  const openedForRename = useRef(false);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "F2" || e.isComposing || currentId === null || unavailable || renamingId !== null) return;
      e.preventDefault();
      if (!shownOpen) {
        openedForRename.current = true;
        setShown(true);
      }
      setRenamingId(currentId);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [currentId, unavailable, renamingId, shownOpen, narrow, offChat]);
  const endRename = () => {
    setRenamingId(null);
    if (openedForRename.current) {
      openedForRename.current = false;
      setShown(false);
    }
  };

  return { wideOpen, overlay, closeOverlay, setListOpen, onToggleOpen, listWidth, renamingId, setRenamingId, endRename };
}
