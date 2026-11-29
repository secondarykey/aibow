// bodySearch.ts: 一覧の検索ボックスの文字で、会話の中身(発言の本文)を探す(0072)。
//
// 探すのは Go(保存先の SQLite。サーバーモードとブラウザは aibow-server の server.db)で、ここは頼んで受け取り、会話ごとにまとめるだけ。
// 全部の発言を画面に運んで探さないのは、サーバーモードでは全部を HTTP で送ることになるため。
//
// 打つたびに頼むと、打っている途中の語で何度も全部の発言を読むことになる。打つのが少し止まってから頼む(DELAY_MS)。
// 新しく打ったら、前の問い合わせの答えが後から届いても使わない(seq で見分ける)。
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ChatService } from "./backend";
import { errorMessage } from "./errors";
import type { SearchHit } from "../bindings/github.com/secondarykey/aibow";

// 打つのが止まってから探すまでの時間(0072 の決定事項 11)
const DELAY_MS = 300;

// まとまりごとに出す抜き出しの数(4 件目からは「ほか ○ 件」)
export const HITS_PER_CONVERSATION = 3;

export interface BodySearch {
  searching: boolean;   // 探している間(見出しの横に「探しています」)
  done: boolean;        // 今の語で探し終えた(0 件の知らせを出してよい)
  hits: SearchHit[];    // 当たった発言(新しい順)
  more: boolean;        // 上限を超えて当たった(一部だけ出している)
  unsupported: string;  // 探せないときの知らせ(古い aibow-server)
  error: string;        // 探せなかった理由
}

const EMPTY: BodySearch = { searching: false, done: false, hits: [], more: false, unsupported: "", error: "" };

// useBodySearch は、語 text(前後の空白を除いたもの)で本文を探した結果。text が空なら探さない(一覧を畳んでいるときも空を渡す)
export function useBodySearch(text: string, thinking: boolean): BodySearch {
  const [state, setState] = useState<BodySearch>(EMPTY);
  const seq = useRef(0);
  useEffect(() => {
    const n = ++seq.current;
    if (text === "") {
      setState(EMPTY);
      return;
    }
    // 前の語の結果は捨てる(違う語の当たりを出したままにしない)
    setState({ ...EMPTY, searching: true });
    const timer = setTimeout(() => {
      ChatService.SearchMessages(text, thinking).then(
        r => {
          if (n !== seq.current) return;
          setState({ searching: false, done: true, hits: r.hits ?? [], more: r.more, unsupported: r.unsupported ?? "", error: "" });
        },
        err => {
          if (n !== seq.current) return;
          setState({ ...EMPTY, done: true, error: errorMessage(err) });
        },
      );
    }, DELAY_MS);
    return () => clearTimeout(timer);
  }, [text, thinking]);
  return state;
}

// HitGroup は「本文に当たった会話」の1つ(会話ごとのまとまり)
export interface HitGroup {
  conversationId: string;
  hits: SearchHit[]; // その会話で当たった発言(新しい順。全部)
}

// groupHits は、当たった発言を会話ごとにまとめる。hits は新しい順なので、最初に出てきた順 = いちばん新しい当たりの順
export function groupHits(hits: SearchHit[]): HitGroup[] {
  const out: HitGroup[] = [];
  const at = new Map<string, HitGroup>();
  for (const h of hits) {
    let g = at.get(h.conversation_id);
    if (!g) {
      g = { conversationId: h.conversation_id, hits: [] };
      at.set(h.conversation_id, g);
      out.push(g);
    }
    g.hits.push(h);
  }
  return out;
}

// 「思考も探す」(初めは OFF)。狭いウィンドウで一覧の部品が付け外しされても同じ値を見るよう、部品の外に1つだけ持つ。
// 覚えない(起動し直すと OFF。検索の文字を覚えないのと同じ。0055)
let thinking = false;
const listeners = new Set<() => void>();
const subscribe = (f: () => void) => {
  listeners.add(f);
  return () => { listeners.delete(f); };
};

// useSearchThinking は「思考も探す」と、それを変える関数
export function useSearchThinking(): [boolean, (on: boolean) => void] {
  const value = useSyncExternalStore(subscribe, () => thinking);
  return [value, on => {
    if (on === thinking) return;
    thinking = on;
    listeners.forEach(f => f());
  }];
}

// Jump は、抜き出しを押して飛ぶ先(当たった発言。App が持ち、開いた会話の表示 ChatView が使う)
export interface Jump {
  conversationId: string;
  messageId: string;
  field: string; // content / thinking(Go の aibow.SearchContent / SearchThinking)
  word: string;  // 吹き出しの中で強調する語(当たった文字そのもの)
  seq: number;   // 同じ発言をもう一度押しても飛ぶように、押すたびに変える
  // reload は、会話を開き直してから飛ぶか。開き直すときは、表示が作り直されるまで待つ
  // (開いている会話を開き直すとき、作り直す前の吹き出しで飛ぶと、作り直したあとで位置と語の印が外れるため)
  reload: boolean;
}
