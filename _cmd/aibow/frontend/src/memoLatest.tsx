// memoLatest: 部品を React.memo にし、props の関数は「いつも最新を呼ぶ、変わらない関数」に替えて渡す(0068)。
//
// React は state が変わると、その部品から下を全部描き直す。React.memo で「props が同じなら描き直さない」にできるが、
// 呼ぶ側が描くたびに新しい関数(onOpen={() => …} など)を渡すと、props が毎回違うことになって memo が効かない。
// 呼ぶ側の関数を全部 useCallback にそろえるのは大変なので、ここで関数だけを差し替える:
// 外側の部品が最新の props を ref に置き、関数の props は「ref の最新を呼ぶ関数」(名前ごとに1つ作って使い回す)にして memo の部品に渡す。
// 関数でない props(文字列・数・配列・オブジェクト)は今までどおり比べるので、変わったら描き直す。
//
// 使えないもの: JSX(children など)を props に持つ部品。JSX は描くたびに新しいオブジェクトになるので memo が効かない
import { memo, useRef } from "react";
import type { ComponentType } from "react";

export function memoLatest<P extends object>(Inner: ComponentType<P>): ComponentType<P> {
  const Memo = memo(Inner) as unknown as ComponentType<P>;
  function Latest(props: P) {
    const latest = useRef(props);
    latest.current = props;
    const proxies = useRef(new Map<string, (...args: unknown[]) => unknown>());
    const stable: Record<string, unknown> = {};
    for (const [key, value] of Object.entries(props)) {
      if (typeof value !== "function") {
        stable[key] = value; // 渡さない(undefined)ときは undefined のまま(部品が「渡されたか」で出し分けるため)
        continue;
      }
      let proxy = proxies.current.get(key);
      if (!proxy) {
        proxy = (...args: unknown[]) => (latest.current as Record<string, ((...a: unknown[]) => unknown) | undefined>)[key]?.(...args);
        proxies.current.set(key, proxy);
      }
      stable[key] = proxy;
    }
    return <Memo {...(stable as P)} />;
  }
  Latest.displayName = `memoLatest(${Inner.displayName ?? Inner.name ?? "Component"})`;
  return Latest;
}
