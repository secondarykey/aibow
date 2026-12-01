// searchJump.ts: 本文に当たった発言へ飛ぶ(0072)。一覧の抜き出しを押すと、App が会話を開き、会話の表示(ChatView)がここを呼ぶ。
//
// 吹き出しには、保存された発言の ID の印を付けてある(質問へ飛ぶ pinnedQuestion.ts の QUESTION_ATTR と同じやり方):
//   MESSAGE_ATTR  … 質問の吹き出し・ツールを呼んだ回(返事の中の1回分)・返事の吹き出し(最後の回の ID)
//   THINKING_ATTR … 思考の折りたたみ(その回の発言の ID)
// 当たった発言を探し、畳んでいれば開き(ツールを呼んだ回は「答えまでの過程」の中、思考は「思考の過程」の中)、そこまでスクロールして、
// 吹き出しを少しの間強調する。当たった語には CSS の Custom Highlight API で印を付ける。
//
// 語に印を付けるのに DOM を書き換えない(<mark> で包まない)のは、吹き出しの中身は React が Markdown から描いたもので、
// 書き換えると React の描き直しと食い違うため。Highlight は文字の範囲(Range)を覚えるだけで、DOM はそのまま。
import { useEffect, useRef } from "react";
import type { Jump } from "./bodySearch";

export const MESSAGE_ATTR = "data-message-id";
export const THINKING_ATTR = "data-thinking-of";

// 吹き出しを強調する時間(0072 の決定事項 12。CSS の .search-flash のアニメーションと同じ長さ)
const FLASH_MS = 2000;

// 折りたたみを開いてから位置を決めるまで待つ時間
const SETTLE_MS = 50;

// CSS の ::highlight(search-hit) と組の名前
const HIGHLIGHT = "search-hit";

// useSearchJump は、jump の発言が会話の表示(el の中)に出たら、そこへ飛ぶ。
// 会話を開いてから表示が作り直されるまで少しかかるので、items が変わるたびに探し、見つかったら一度だけ飛ぶ。
// 開き直すとき(jump.reload)は、jump が届いたときの表示(作り直す前)では探さない。
// 会話を切り替えたら、語の印を消す
export function useSearchJump(el: { current: HTMLElement | null }, jump: Jump | null | undefined, items: unknown, conversationId: string | null) {
  const done = useRef(0);
  const arrived = useRef<{ seq: number; items: unknown } | null>(null);
  useEffect(() => clearHighlight, [conversationId]);
  useEffect(() => {
    const root = el.current;
    if (!jump || !root || done.current === jump.seq) return;
    if (arrived.current?.seq !== jump.seq) arrived.current = { seq: jump.seq, items };
    if (jump.reload && arrived.current.items === items) return;
    const target = findTarget(root, jump);
    if (!target) return;
    done.current = jump.seq;
    clearHighlight();
    openAround(target);
    // 位置は、開いた折りたたみの中身が描かれ、会話を開いたときと思考を開いたときの「一番下へ送る」(stickToBottom)が済んでから決める。
    // 思考を開いたことは toggle のイベントで後から伝わる(開いた直後には送られていない)ので、次の描画ではなく少し待つ
    setTimeout(() => {
      const ranges = jump.word ? findRanges(target, jump.word) : [];
      setHighlight(ranges);
      if (ranges.length > 0) scrollRangeIntoView(ranges[0], root);
      else target.scrollIntoView({ block: "center" });
      flash(target.closest<HTMLElement>(".msg") ?? target);
    }, SETTLE_MS);
  }, [el, jump, items]);
}

function findTarget(root: HTMLElement, jump: Jump): HTMLElement | null {
  const id = CSS.escape(jump.messageId);
  if (jump.field === "thinking") {
    return root.querySelector<HTMLElement>(`[${THINKING_ATTR}="${id}"]`);
  }
  return root.querySelector<HTMLElement>(`[${MESSAGE_ATTR}="${id}"]`);
}

// openAround は、target を囲む折りたたみ(<details>)と、target そのものが折りたたみならそれも開く
function openAround(target: HTMLElement) {
  if (target instanceof HTMLDetailsElement) target.open = true;
  for (let d = target.parentElement?.closest("details"); d; d = d.parentElement?.closest("details")) {
    d.open = true;
  }
}

// findRanges は、target の中の文字で word が出てくる範囲(Range)を全部返す。
// 文字は要素をまたいでつなげて探す(Markdown の太字などで、語の途中に要素の境目があっても見つかるように)。
// 大文字小文字は Go と同じく ASCII だけ区別しない。ASCII だけを小文字にするので、つないだ文字の長さは変わらない
function findRanges(target: HTMLElement, word: string): Range[] {
  const nodes: Text[] = [];
  const starts: number[] = [];
  let all = "";
  const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const t = n as Text;
    if (!ownText(target, t)) continue;
    nodes.push(t);
    starts.push(all.length);
    all += t.data;
  }
  const hay = lowerASCII(all);
  const needle = lowerASCII(word);
  const out: Range[] = [];
  for (let at = hay.indexOf(needle); at >= 0 && needle !== ""; at = hay.indexOf(needle, at + needle.length)) {
    const r = document.createRange();
    const [sn, so] = locate(nodes, starts, at);
    const [en, eo] = locate(nodes, starts, at + needle.length);
    r.setStart(sn, so);
    r.setEnd(en, eo);
    out.push(r);
  }
  return out;
}

// ownText は、文字の節 t が、当たった発言 target の探す範囲の文字か。
//   - 折りたたみの見出し(「思考の過程(12秒)」など)は本文ではないので外す
//   - 文に当たったとき(target が思考の折りたたみでない)は、思考の中を外す(畳んだ思考の語に飛ばないように)
//   - target の中の別の発言(返事の吹き出しの中の、ツールを呼んだ回)の文字は外す(いちばん近い印が target のものだけを探す)
function ownText(target: HTMLElement, t: Text): boolean {
  const p = t.parentElement;
  if (!p || p.closest("summary")) return false;
  if (!target.hasAttribute(THINKING_ATTR) && p.closest(`[${THINKING_ATTR}]`)) return false;
  return p.closest(`[${MESSAGE_ATTR}], [${THINKING_ATTR}]`) === target;
}

// locate は、つないだ文字の位置 pos が、どの文字の節(Text)の何文字目かを返す(終わりの位置は、その節の終わりにする)
function locate(nodes: Text[], starts: number[], pos: number): [Text, number] {
  let i = nodes.length - 1;
  while (i > 0 && starts[i] >= pos) i--;
  return [nodes[i], pos - starts[i]];
}

function lowerASCII(s: string): string {
  return s.replace(/[A-Z]/g, c => c.toLowerCase());
}

// scrollRangeIntoView は、範囲が見えるように、内側から順にスクロールする箱を動かす(思考の折りたたみの中・会話の表示)。
// Range には scrollIntoView が無いので、箱ごとに位置を比べて scrollTop を変える
function scrollRangeIntoView(range: Range, root: HTMLElement) {
  for (let box = range.startContainer.parentElement; box; box = box.parentElement) {
    if (box === root || box.scrollHeight > box.clientHeight + 1 && /(auto|scroll)/.test(getComputedStyle(box).overflowY)) {
      const r = range.getBoundingClientRect();
      const b = box.getBoundingClientRect();
      box.scrollTop += r.top - b.top - box.clientHeight / 3;
    }
    if (box === root) break;
  }
}

function setHighlight(ranges: Range[]) {
  if (ranges.length === 0 || typeof Highlight === "undefined" || !("highlights" in CSS)) return;
  CSS.highlights.set(HIGHLIGHT, new Highlight(...ranges));
}

function clearHighlight() {
  if ("highlights" in CSS) CSS.highlights.delete(HIGHLIGHT);
}

// flash は、吹き出しを少しの間強調する(付け直すと、もう一度押したときもアニメーションが始めから動く)
function flash(bubble: HTMLElement) {
  bubble.classList.remove("search-flash");
  void bubble.offsetWidth; // 付け直したことをブラウザに分からせる(描き直しを1回挟む)
  bubble.classList.add("search-flash");
  setTimeout(() => bubble.classList.remove("search-flash"), FLASH_MS);
}
