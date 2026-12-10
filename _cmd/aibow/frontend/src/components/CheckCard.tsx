// 確認のカード: 返事のあとにアプリが worktree で go build・go test を動かした結果(0078)。
// 役割は user の発言だが、ユーザーが書いたものではないので吹き出しにせず、返事の吹き出しの下に独立した1行のカードで出す
// (直しの回の返事は、その下に新しい吹き出しで続く)。見た目はツールのカードに合わせる(畳んだ1行で、開くと中身が読める)。
// 1行目は「確認」の札・コマンド・状態・秒数(2回目からは何回目か)。落ちたまま止めたときは、そのことも1行目に出す。
// 開くと、落ちたときはモデルに渡した文(英語の頼みと出力)、通ったときは出力。実行中は、出力の最後の 10 行をカードの下に出す(0077 と同じ)。
import { LuCheck, LuListChecks, LuLoaderCircle, LuMinus, LuX } from "react-icons/lu";
import type { CheckView } from "../transcript";
import { useElapsed } from "./ToolCard";

export function CheckCard({ check }: { check: CheckView }) {
  const state = check.running ? "running" : check.skipped ? "skipped" : check.passed ? "ok" : "error";
  const sec = useElapsed(!!check.running);
  const live = check.running && check.output ? check.output : "";
  const round = (check.round ?? 1) > 1 ? `・${check.round}回目` : "";
  return (
    <>
      <details className={`tool-card check-card ${state}${live ? " has-live" : ""}`}>
        <summary>
          <LuListChecks className="tool-icon" />
          <span className="tool-tag" title="返事のあとに、アプリが worktree で動かして確かめた結果(落ちたら、結果を渡して直させる)">確認</span>
          <code>{check.command}</code>
          {check.stopped && <span className="check-stopped">落ちたまま止めました(直しは2回まで)</span>}
          {state === "running" && <span className="tool-status"><LuLoaderCircle className="spin" /> 確認中… {sec}秒</span>}
          {state === "ok" && <span className="tool-status"><LuCheck /> 通りました {secLabel(check)}{round}</span>}
          {state === "error" && <span className="tool-status"><LuX /> 落ちました({failedWhy(check)}) {secLabel(check)}{round}</span>}
          {state === "skipped" && <span className="tool-status" title="PATH に go がありません"><LuMinus /> 確かめていません</span>}
        </summary>
        {!check.running && (
          <div className="tool-body">
            <div className="tool-label">{check.passed || check.skipped ? "結果" : "モデルに渡した結果"}</div>
            <pre>{check.content}</pre>
          </div>
        )}
      </details>
      {live && <pre className="tool-live">{live}</pre>}
    </>
  );
}

function secLabel(check: CheckView): string {
  return `${(check.sec ?? 0).toFixed(1)}秒`;
}

// failedWhy は、落ちた理由の短い言葉(終了コード・時間切れ・動かせなかった)
function failedWhy(check: CheckView): string {
  if (check.timeout) return "時間切れ";
  if ((check.code ?? -1) < 0) return "実行できません";
  return `終了コード ${check.code}`;
}
