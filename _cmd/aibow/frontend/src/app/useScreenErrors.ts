// useScreenErrors.ts: 画面のエラーをどこに出すか(App.tsx から出した。0070)。
//
// 設定・管理・会話の設定の画面を開いていれば、その画面に(次の操作で消える。0043)、そうでなければ会話の表示に出す。
// 起動に失敗した理由・aibow-server につながらないことを、同じ理由で積み重ねないようにするのもここ。
import { useCallback, useRef, useState } from "react";
import type { MutableRefObject } from "react";
import type { Models } from "../useModels";
import type { Transcript } from "../transcript";

export interface ScreenError {
  id: number;
  text: string;
}

export interface ScreenErrors {
  screenErrors: ScreenError[]; // 設定・管理・会話の設定の画面に出すエラー
  clearScreenErrors(): void;
  // 今その画面を開いているか。App が描画のたびに書く。開いている間に出たエラーは、その画面に出す
  inOpScope: MutableRefObject<boolean>;
  addRecordError(text: string, caution?: boolean, retry?: boolean): void; // 会話の表示に出すエラー(送信・生成)
  addError(text: string, caution?: boolean): void; // 画面の操作のエラー
}

export function useScreenErrors(addTranscriptError: Transcript["addError"], models: Models): ScreenErrors {
  // 設定・管理・会話の設定の画面のエラー(「直前の操作の結果」。0043)。会話の表示(transcript)とは別に持つ。
  // 以前は会話の表示に足し、画面には「開いてから出た分」だけを出していたので、画面を閉じると、それまでの失敗が全部
  // 新しい会話の画面に並んだ(A1 の「確かめる」3回・A3 のログイン3回が、「+ 新規」を押しても残っていた。2026-11-20、ユーザーの指摘)。
  // 会話の表示のエラーは「どこで何が起きたか」の記録、この画面のエラーは次の操作で役目を終える状態なので、置き場所を分ける
  const [screenErrors, setScreenErrors] = useState<ScreenError[]>([]);
  const screenErrorId = useRef(0);
  const clearScreenErrors = useCallback(() => setScreenErrors(e => (e.length === 0 ? e : [])), []);
  // 今その画面を開いているか(描画のたびに App で更新する)。開いている間に出たエラーは、その画面に出す
  const inOpScope = useRef(false);

  // 起動に失敗したあと(lib が無いなど)は、Go のメソッドがどれも同じ理由で断る。タブを移る・ウィンドウに戻るたびに
  // 同じエラーが積み上がって設定の画面のタブが下に押し出されるので、その理由を含むエラーは出さない(理由は useModels が「起動できません」で1回だけ出す)
  const { startupError, noteServerDown } = models;
  const startupFailure = useCallback((text: string) => startupError !== "" && text.includes(startupError), [startupError]);
  // 会話の表示に出すエラー(会話の中で起きたことの記録。0043 の決定事項 5)。
  // retry(横に「再生成」を出してよいか。0048 の D8)も渡す(以前は落としていて、「再生成」が出なかった。2026-11-21)。
  // aibow-server につながらないことをもう伝えた理由のエラーは出さない(つながらない間に会話を選ぶたびに、同じ「aibow-server につながりません」が
  // 積み重なっていた。記録は消さないので、重ねて出さない。つながらないことは、最初の1回と左下のサーバーのアイコンで分かる。0057 の決定事項 11)
  const addRecordError = useCallback((text: string, caution?: boolean, retry?: boolean) => {
    if (startupFailure(text) || !noteServerDown(text)) return;
    addTranscriptError(text, caution, retry);
  }, [addTranscriptError, startupFailure, noteServerDown]);
  // 画面の操作のエラー。設定・管理・会話の設定の画面を開いていればその画面に、そうでなければ会話の表示に出す。
  // 設定などの画面のエラーは次の操作で消える(0043)ので、つながらないエラーも操作のたびに出す(押しても何も起きないように見えないように)。
  // 印だけは立てる(同じ理由で会話の表示とカードに重ねないため)
  const addError = useCallback((text: string, caution?: boolean) => {
    if (startupFailure(text)) return;
    if (inOpScope.current) {
      noteServerDown(text);
      const id = ++screenErrorId.current;
      setScreenErrors(e => [...e, { id, text }]);
      return;
    }
    if (!noteServerDown(text)) return;
    addTranscriptError(text, caution);
  }, [addTranscriptError, startupFailure, noteServerDown]);

  return { screenErrors, clearScreenErrors, inOpScope, addRecordError, addError };
}
