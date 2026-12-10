// 会話の表示: 吹き出し(ツールのカードを含む)・エラー・要約の区切り
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ToolPolicy } from "../../bindings/github.com/secondarykey/aibow/config";
import type { MouseEvent, ReactNode } from "react";
import { LuChevronDown, LuChevronRight, LuCircleStop, LuEye, LuEyeOff, LuInfo, LuListFilter, LuPencil, LuRefreshCw, LuTriangleAlert } from "react-icons/lu";
import { CopyButton } from "./CopyButton";
import type { Compaction } from "../../bindings/github.com/secondarykey/aibow";
import { compactionSize, compactionStats, lastIndex } from "../transcript";
import type { AssistantView, Item } from "../transcript";
import { RenderedText } from "./RenderedText";
import { ToolCard } from "./ToolCard";
import { CheckCard } from "./CheckCard";
import { useStickToBottom } from "../stickToBottom";
import { QUESTION_ATTR, usePinnedQuestion } from "../pinnedQuestion";
import { MESSAGE_ATTR, THINKING_ATTR, useSearchJump } from "../searchJump";
import type { Jump } from "../bodySearch";
import { useQuestionsOnly } from "../questionsOnly";
import { FileChips } from "./FileChips";

const FADED_TITLE = "この発言はモデルに渡していません(要約に入ったか、会話の上限に収めるために外しました)";
const EXCLUDED_TITLE = "モデルに渡さないにしています";

// Retry は最後のやり取りのやり直し(0011): 最後の返事を作り直す・最後の発言を直して送り直す
export interface Retry {
  disabled: boolean; // 生成中・読み込み中は押せない
  onRegenerate(): void;
  onResend(text: string): void;
}

// Exclude は吹き出しの「モデルに渡さない」を切り替える(0011)。msgId は吹き出しの中の発言のどれか(Go が吹き出し1つ分に広げる)
export interface Exclude {
  disabled: boolean; // 生成中の会話では変えられない
  onChange(msgId: string, excluded: boolean): void;
}

// Discard は送ったファイルを捨てる(0030 の決定事項 26)。読むだけの会話では渡さない
export interface Discard {
  disabled: boolean; // 生成中の会話では捨てられない
  onDiscard(fileId: string): void;
}

// onStop は生成中の返事(要約中なら要約だけ)を止める。生成中の返事は1つだけ(生成は同時に1つ)なので、どの返事かは渡さない。
// firstId はモデルに渡す最初の発言(Go の Usage.first_id)。これより前の発言は、要約に入ったか
// truncate で外れて、モデルに渡していないので薄く表示する(発言そのものは保存されている)
// conversationId は表示している会話の ID。会話を切り替えたら、一番下(最新の発言)から見せる
// pinQuestion は、スクロールして質問が上に隠れたら、その質問を右上に出しておくか(アプリの設定の「画面」)
// jump は、本文に当たった発言へ飛ぶ先(一覧の抜き出しを押した。0072。searchJump.ts)。この会話の発言でなければ渡さない
export function ChatView({ items, firstId, conversationId, pinQuestion, readOnly = false, jump, onStop, onAnswer, exclude, discard, retry }: {
  items: Item[];
  firstId: string | null;
  conversationId: string | null;
  pinQuestion: boolean;
  readOnly?: boolean; // ほかの人の会話を読むだけ(0018 の 11-2)。直す・作り直す・モデルに渡さないを出さない
  jump?: Jump | null;
  onStop(): void;
  exclude: Exclude;
  discard?: Discard;
  retry: Retry;
  onAnswer(reqId: string, approved: boolean, reason: string, remember: ToolPolicy, forReply: boolean): void | Promise<boolean>; // ツールの実行前の確認に答える(remember はこれから先の扱い。forReply ならこの返事の間だけ)
}) {
  // 何か増えたり書き換わったりしたら、一番下にいるときだけ一番下まで送る(上にスクロールして読んでいる間は送らない)。
  // 会話を切り替えたときと、自分で送信したとき(ユーザーの発言が増えたとき)は、どこを読んでいても一番下へ
  // 「質問だけ」の表示(右下のボタン)も、会話を切り替えたとき・送信したときにやめる
  const userCount = items.filter(it => it.kind === "user").length;
  const sendKey = `${conversationId}:${userCount}`;
  const el = useRef<HTMLDivElement | null>(null);
  const questions = useQuestionsOnly(el, sendKey);
  // 「質問だけ」を切り替えたときは、位置は useQuestionsOnly が決める(stickToBottom は高さを覚え直すだけ)
  const stickRef = useStickToBottom<HTMLDivElement>(items, sendKey, questions.on);
  // 今読んでいる返事の質問が上に隠れていたら、右上に出す(「質問だけ」の間は出さない)
  const { ref: pinRef, pinned } = usePinnedQuestion<HTMLDivElement>(pinQuestion && !questions.on, items);
  const ref = useCallback((node: HTMLDivElement | null) => {
    el.current = node;
    stickRef(node);
    pinRef(node);
  }, [stickRef, pinRef]);
  const pinnedItem = pinned !== null ? items[pinned] : undefined;
  // 本文に当たった発言へ飛ぶ(0072)。発言が表示に出たら一度だけ
  useSearchJump(el, jump, items, conversationId);
  // やり直せるのは最後のやり取りだけ: 最後の発言(直す)と、その後ろの最後の返事(作り直す)
  const lastUser = lastIndex(items, it => it.kind === "user");
  const lastAssistant = lastIndex(items, it => it.kind === "assistant");
  // 横に「作り直す」を出すエラー(0048 の D8): 最後の発言より後ろの、いちばん新しい送信・生成のエラーだけ。
  // 作り直すのは最後の発言への返事なので、前のやり取りのエラーには出さない。読むだけの会話には出さない
  const lastRetryError = lastIndex(items, it => it.kind === "error" && !!it.retry && !it.caution);
  const retryError = !readOnly && lastRetryError > lastUser && lastUser >= 0 ? lastRetryError : -1;
  // 直している発言(吹き出しの中で直す)。会話を切り替えたらやめる
  const [editing, setEditing] = useState<number | null>(null);
  useEffect(() => setEditing(null), [conversationId]);

  // 吹き出しに渡す関数は、描くたびに変わらないものにする(0068)。
  // 吹き出しは memo にしてあり、props が同じなら描き直さない。呼ぶ側から届く関数は描くたびに新しくなることがあるので、
  // 最新の props を ref に置き、変わらない関数からそれを呼ぶ(生成中に過去の吹き出しを描き直さないため)
  const latest = useRef({ onStop, onAnswer, exclude, discard, retry, exit: questions.exit });
  latest.current = { onStop, onAnswer, exclude, discard, retry, exit: questions.exit };
  const actions = useMemo<ItemActions>(() => ({
    stop: () => latest.current.onStop(),
    answer: (reqId, approved, reason, remember, forReply) => latest.current.onAnswer(reqId, approved, reason, remember, forReply),
    regenerate: () => latest.current.retry.onRegenerate(),
    resend: text => latest.current.retry.onResend(text),
    exclude: (msgId, excluded) => latest.current.exclude.onChange(msgId, excluded),
    discard: fileId => latest.current.discard?.onDiscard(fileId),
    exitQuestions: i => latest.current.exit(i),
    edit: setEditing,
  }), []);

  return (
    <div className="chat-area">
      <div className="chat" ref={ref}>
        {pinnedItem?.kind === "user" && <PinnedQuestion index={pinned!} text={pinnedItem.text} />}
        <div className={"chat-inner" + (questions.on ? " questions-only" : "")}>
          {items.map((it, i) => (
            <ChatItem
              key={it.id}
              item={it}
              index={i}
              // 計算で毎回変わる値は、吹き出しごとの真偽にして渡す(memo が効くように)
              faded={isFaded(it, firstId)}
              editing={editing === it.id}
              lastUser={i === lastUser}
              retryError={i === retryError}
              canRegenerate={i === lastAssistant && i > lastUser}
              readOnly={readOnly}
              retryDisabled={retry.disabled}
              excludeDisabled={exclude.disabled}
              canDiscard={!!discard && !discard.disabled}
              questionsOn={questions.on}
              current={questions.current === i}
              actions={actions}
            />
          ))}
        </div>
      </div>
      {userCount > 0 && (
        <button
          className={"questions-toggle" + (questions.on ? " on" : "")}
          title={questions.on ? "返事も表示する(元の位置に戻る。Esc)" : "質問だけを表示する(選んだ質問へ飛べる)"}
          onClick={() => (questions.on ? questions.exit() : questions.enter())}
        >
          <LuListFilter />
        </button>
      )}
    </div>
  );
}

// 吹き出しが呼ぶ関数(ChatView が、描くたびに変わらないものにまとめて渡す)
interface ItemActions {
  stop(): void;
  answer(reqId: string, approved: boolean, reason: string, remember: ToolPolicy, forReply: boolean): void | Promise<boolean>;
  regenerate(): void;
  resend(text: string): void;
  exclude(msgId: string, excluded: boolean): void;
  discard(fileId: string): void;
  exitQuestions(index: number): void;
  edit(id: number | null): void;
}

// モデルに渡していない(要約に入ったか、会話の上限に収めるために外した)発言か。ID は作った順に並ぶので、文字列で比べられる
function isFaded(it: Item, firstId: string | null): boolean {
  const msgId = it.kind === "user" || it.kind === "assistant" ? it.msgId : undefined;
  return !!(msgId && firstId && msgId < firstId);
}

// ChatItem は吹き出し1つ(発言・返事・エラー・要約の区切り)。
// memo にして、props が同じなら描き直さない(0068)。生成中は返事が届くたびに会話の表示全体が描き直されるが、
// 書き換わるのは生成中の返事だけなので、過去の吹き出し(Markdown の解析やコードの色付け)をやり直さずに済む
const ChatItem = memo(function ChatItem({ item: it, index: i, faded, editing, lastUser, retryError, canRegenerate, readOnly, retryDisabled, excludeDisabled, canDiscard, questionsOn, current, actions }: {
  item: Item;
  index: number;
  faded: boolean;
  editing: boolean;        // 直している発言か
  lastUser: boolean;       // 最後の発言か(直せる)
  retryError: boolean;     // 横に「作り直す」を出すエラーか
  canRegenerate: boolean;  // 作り直せる返事か(最後の発言の後ろの最後の返事)
  readOnly: boolean;
  retryDisabled: boolean;
  excludeDisabled: boolean;
  canDiscard: boolean;     // 送ったファイルを捨てられるか
  questionsOn: boolean;    // 「質問だけ」の表示か
  current: boolean;        // 「質問だけ」で、読んでいた質問か
  actions: ItemActions;
}) {
  const fadedClass = faded ? " faded" : "";
  switch (it.kind) {
    case "user":
      if (editing) {
        return (
          <EditUser
            initial={it.text}
            disabled={retryDisabled}
            onCancel={() => actions.edit(null)}
            onSend={text => {
              actions.edit(null);
              actions.resend(text);
            }}
          />
        );
      }
      return (
        <div className="user-turn">
          {it.files && (
            <FileChips
              files={it.files.map(file => ({ file }))}
              savable
              onDiscard={!readOnly && it.msgId && canDiscard ? f => actions.discard(f.id) : undefined}
            />
          )}
          <div
            className={"msg user" + fadedClass + (it.excluded ? " excluded" : "") + (current ? " current" : "")}
            title={questionsOn ? "この質問へ飛ぶ" : it.excluded ? EXCLUDED_TITLE : faded ? FADED_TITLE : undefined}
            onClick={questionsOn ? () => actions.exitQuestions(i) : undefined}
            {...{ [QUESTION_ATTR]: i, [MESSAGE_ATTR]: it.msgId }}
          >
            {it.text}
          </div>
          <UserActions text={it.text} createdAt={it.createdAt}>
            {!readOnly && lastUser && it.msgId && (
              <button className="reply-action" disabled={retryDisabled} title="この発言を直して再送信する(この発言と返事は削除される)" onClick={() => actions.edit(it.id)}>
                <LuPencil />
              </button>
            )}
            {!readOnly && it.msgId && <ExcludeButton msgId={it.msgId} excluded={!!it.excluded} disabled={excludeDisabled} onChange={actions.exclude} />}
          </UserActions>
        </div>
      );
    case "error":
      // 注意(理由と対処を書いた断り)は、要約できなかったお知らせと同じ見た目にする
      if (it.caution) return <div className="compact-note"><LuTriangleAlert className="icon" /><div>{it.text}</div></div>;
      if (!retryError) return <div className="msg error">{it.text}</div>;
      // 押すと、返事の下の ↻ と同じ作り直す。表示から最後の発言の後ろ(このエラーも)を外してから作り直す
      return (
        <div className="error-row">
          <div className="msg error">{it.text}</div>
          <button className="error-retry" disabled={retryDisabled} title="最後の発言への返事を再生成する(今のモデル・設定で)" onClick={actions.regenerate}>
            <LuRefreshCw /> 再生成
          </button>
        </div>
      );
    case "divider":
      return <Divider compaction={it.compaction} />;
    case "check":
      // 返事のあとの確認(0078)。実行中は、生成中の吹き出しが無いので、ここに停止ボタンを出す
      return (
        <div className="check-turn">
          <CheckCard check={it.check} />
          {it.check.running && (
            <div className="stop-row">
              <StopButton label="停止" onStop={actions.stop} />
            </div>
          )}
        </div>
      );
    case "assistant":
      return (
        <AssistantMessage
          view={it}
          msgId={it.msgId}
          faded={faded}
          onStop={actions.stop}
          onAnswer={actions.answer}
          excludeButton={!readOnly && it.msgId && (
            <>
              <ExcludeButton msgId={it.msgId} excluded={!!it.excluded} disabled={excludeDisabled} onChange={actions.exclude} />
              {canRegenerate && (
                <button
                  className="reply-action"
                  disabled={retryDisabled}
                  title="この返事を再生成する(今のモデル・設定で。この返事は削除される)"
                  onClick={actions.regenerate}
                >
                  <LuRefreshCw />
                </button>
              )}
            </>
          )}
          excluded={!!it.excluded}
        />
      );
  }
});

// PinnedQuestion は、上に隠れた質問の写し(右上に止めておく)。長い質問は数行で切る。押すと元の吹き出しまで戻る
function PinnedQuestion({ index, text }: { index: number; text: string }) {
  const jump = (e: MouseEvent<HTMLButtonElement>) => {
    const chat = e.currentTarget.closest(".chat");
    chat?.querySelector(`[${QUESTION_ATTR}="${index}"]`)?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  return (
    <div className="pinned-question-anchor">
      <button className="pinned-question" title="この返事の質問。押すと質問まで戻る" onClick={jump}>
        {text}
      </button>
    </div>
  );
}

function AssistantMessage({ view, msgId, faded, onStop, onAnswer, excludeButton, excluded }: {
  view: AssistantView;
  msgId?: string; // 保存済みの返事の最初の発言の ID(詳細に出す)
  faded: boolean;
  onStop(): void;
  excludeButton?: ReactNode; // 「モデルに渡さない」の切り替え(保存済みの返事だけ)
  excluded: boolean;
  onAnswer(reqId: string, approved: boolean, reason: string, remember: ToolPolicy, forReply: boolean): void | Promise<boolean>;
}) {
  // コピーするのは答えの文だけ(ツールを使った送信では、各回の答えをつなげる)
  const answer = [...(view.steps ?? []).map(s => s.content), view.content].filter(Boolean).join("\n\n");
  return (
    <div
      className={"msg assistant" + (faded ? " faded" : "") + (excluded ? " excluded" : "")}
      title={excluded ? EXCLUDED_TITLE : faded ? FADED_TITLE : undefined}
      {...{ [MESSAGE_ATTR]: view.finalId }}
    >
      {view.summarizing && <Summarizing text={view.summary ?? ""} />}
      {view.compactNote && <CompactNote note={view.compactNote} draft={view.compactDraft} />}
      {view.elideNote && <div className="compact-note info"><LuInfo className="icon" /><div>{view.elideNote}</div></div>}
      {view.steps?.length ? (
        // ツールを使った送信: 答えより前(各回の思考 → 途中の答え → カード、最後の回の思考)を1つの枠にまとめて畳む
        // 確認を待っているカードがあれば、枠を開いたままにする(畳んでいると、待っていることに気づけない)
        <Process label={view.processLabel ?? ""} forceOpen={view.steps.some(s => s.tools.some(t => t.confirm))}>
          {view.steps.map((s, i) => (
            <div key={i} className="step" {...{ [MESSAGE_ATTR]: s.msgId }}>
              {s.thinking && <Thinking label={s.thinkLabel} text={s.thinking} msgId={s.msgId} />}
              {s.content && <div className="body"><RenderedText text={s.content} /></div>}
              {s.tools.map((t, j) => <ToolCard key={j} tool={t} generating={!!view.generating} onAnswer={onAnswer} />)}
            </div>
          ))}
          {view.thinking && <Thinking label={view.thinkLabel} text={view.thinking} msgId={view.finalId} />}
        </Process>
      ) : (
        view.thinking && <Thinking label={view.thinkLabel} text={view.thinking} msgId={view.finalId} />
      )}
      <div className="body">
        {view.waiting && !view.summarizing && <p className="waiting">応答待ち…</p>}
        <RenderedText text={view.content} />
        {view.cutoff && <p className="cutoff">{view.cutoff}</p>}
        {view.cutoffHint && (
          <p className="hint">「思考する」をオフにするか、アプリ全体の設定の「返事の上限」を増やすと答えまで届きやすくなります。</p>
        )}
      </div>
      {!view.generating && (answer || view.stats) && (
        <ReplyActions content={answer} stats={view.stats} createdAt={view.createdAt} msgId={msgId}>{excludeButton}</ReplyActions>
      )}
      {view.generating && (
        <div className="stop-row">
          {/* 要約中の停止は要約だけを止める(返事は truncate で生成する)ので、要約が終わったらまた押せる */}
          <StopButton key={view.summarizing ? "summary" : "reply"} label={view.summarizing ? "要約を停止" : "停止"} onStop={onStop} />
        </div>
      )}
    </div>
  );
}

// 返事の最後の行: 答えのコピーと、詳細情報(モデル名・速さ・トークン数など)の開閉。
// 詳細情報はふだんは使わないので畳んでおき、「詳細」を押したときだけ出す。生成中は出さない(停止ボタンだけ)
// msgId は返事の最初の発言の ID(詳細に出す。ログや DB を調べるときの手がかり。ツールを使った返事は、この ID から後ろの発言がまとまっている)
function ReplyActions({ content, stats, createdAt, msgId, children }: {
  content: string; stats?: string; createdAt?: string; msgId?: string; children?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <div className="reply-actions">
        {content && <CopyButton text={content} />}
        {createdAt && <MessageTime createdAt={createdAt} />}
        {children}
        {stats && (
          <button className="reply-action" onClick={() => setOpen(o => !o)} aria-expanded={open} title="モデル名・速さ・トークン数など">
            {open ? <LuChevronDown /> : <LuChevronRight />} 詳細
          </button>
        )}
      </div>
      {open && stats && (
        <div className="stats">
          {stats}
          {msgId && (
            <div className="stats-id" title="発言の ID。ログや DB でこの発言を探すときに使います">
              ID: {msgId} <CopyButton text={msgId} />
            </div>
          )}
        </div>
      )}
    </>
  );
}

// 発言の下の行: 時刻とコピー。発言と同じく右に寄せる(返事の側とは並びを逆にして「時刻 コピー」)
function UserActions({ text, createdAt, children }: { text: string; createdAt?: string; children?: ReactNode }) {
  return (
    <div className="user-actions">
      {children}
      {createdAt && <MessageTime createdAt={createdAt} />}
      <CopyButton text={text} />
    </div>
  );
}

// EditUser は最後の発言を直す欄(0011)。「送り直す」で、この発言と返事を消して直した文で送る
function EditUser({ initial, disabled, onCancel, onSend }: {
  initial: string;
  disabled: boolean;
  onCancel(): void;
  onSend(text: string): void;
}) {
  const [text, setText] = useState(initial);
  return (
    <div className="user-turn">
      <div className="msg user editing">
        <textarea value={text} rows={Math.min(10, Math.max(2, text.split("\n").length))} autoFocus onChange={e => setText(e.target.value)} />
      </div>
      <div className="edit-actions">
        <button onClick={onCancel}>キャンセル</button>
        <button className="primary" disabled={disabled || !text.trim()} onClick={() => onSend(text.trim())}>再送信</button>
      </div>
    </div>
  );
}

// ExcludeButton は吹き出しの「モデルに渡さない」の切り替え(0011)。目のアイコンで、渡さないにしたら斜線の入った目のまま残す
function ExcludeButton({ msgId, excluded, disabled, onChange }: { msgId: string; excluded: boolean; disabled: boolean; onChange(msgId: string, excluded: boolean): void }) {
  return (
    <button
      className={"reply-action exclude" + (excluded ? " on" : "")}
      disabled={disabled}
      title={disabled ? "返事を生成中は変えられません" : excluded ? "モデルに渡すに戻す" : "モデルに渡さない"}
      onClick={() => onChange(msgId, !excluded)}
    >
      {excluded ? <LuEyeOff /> : <LuEye />}
    </button>
  );
}

// 発言と返事の時刻。ふだんは今からどれくらい前か(「3分前」「2時間前」「4日前」)で出し、マウスを乗せると実際の時刻を秒まで出す。
// 5日以上前は「前」で数えても分かりにくいので、日時(「2025/10/12 14:05」)で出す。
// 開いたままでも「たった今」→「1分前」と進むよう、30 秒ごとに描き直す
function MessageTime({ createdAt }: { createdAt: string }) {
  const now = useNow(30_000);
  const t = new Date(createdAt);
  if (Number.isNaN(t.getTime())) return null;
  return <span className="msg-time" title={formatDateTime(t, true)}>{ago(t, now)}</span>;
}

function useNow(intervalMs: number): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), intervalMs);
    return () => window.clearInterval(timer);
  }, [intervalMs]);
  return now;
}

function ago(t: Date, now: Date): string {
  const sec = (now.getTime() - t.getTime()) / 1000; // 時計のずれで未来になったときは「たった今」
  if (sec < 60) return "たった今";
  if (sec < 60 * 60) return `${Math.floor(sec / 60)}分前`;
  if (sec < 24 * 60 * 60) return `${Math.floor(sec / (60 * 60))}時間前`;
  if (sec < 5 * 24 * 60 * 60) return `${Math.floor(sec / (24 * 60 * 60))}日前`;
  return formatDateTime(t, false);
}

// 「2025/10/12 14:05」。withSeconds なら「2025/10/12 14:05:09」
function formatDateTime(t: Date, withSeconds: boolean): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  const time = `${pad(t.getHours())}:${pad(t.getMinutes())}` + (withSeconds ? `:${pad(t.getSeconds())}` : "");
  return `${t.getFullYear()}/${t.getMonth() + 1}/${t.getDate()} ${time}`;
}

// 停止のボタン。赤い停止のアイコンだけを出し、何を止めるか(停止 / 要約を停止)はマウスを乗せると出る。
// 停止を押してから、Go が止まるまでの間は押せなくする
function StopButton({ label, onStop }: { label: string; onStop(): void }) {
  const [stopping, setStopping] = useState(false);
  return (
    <button className="stop" title={label} aria-label={label} disabled={stopping} onClick={() => { setStopping(true); onStop(); }}>
      <LuCircleStop />
    </button>
  );
}

// 要約を作っている途中: 要約の文が流れてくる様子を見せる
// 要約中の箱。思考と同じく畳んで出し、「古い発言を要約しています…」を押したときだけ要約の文を見せる(ふだんは要約の中身まで読まないため)。
// 開いているときは、続きが見えるように下まで送る(開いたときは一番下から見せる)
function Summarizing({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  const box = useStickToBottom<HTMLDivElement>(text, open);
  return (
    <details className="summarizing" onToggle={e => setOpen(e.currentTarget.open)}>
      <summary title="押すと、作っている要約の文を見る">古い発言を要約しています…</summary>
      {text && <div className="summarizing-text" ref={box}>{text}</div>}
    </details>
  );
}

// CompactNote は、要約できなかったお知らせ。返事は truncate で続けて作るので、エラー(赤)ではなく注意として出す。
// 文は Go が「何が起きたか・代わりに何をしたか・どうすればよいか」を書く。途中まで書いた要約があれば、畳んで見られるようにする
function CompactNote({ note, draft }: { note: string; draft?: string }) {
  return (
    <div className="compact-note">
      <LuTriangleAlert className="icon" />
      <div>
        {note}
        {draft && (
          <details>
            <summary>途中まで書いた要約を見る({draft.length.toLocaleString()} 字)</summary>
            <div className="summarizing-text">{draft}</div>
          </details>
        )}
      </div>
    </div>
  );
}

// 要約した位置の区切り。見出しに前後の大きさを添え、開くと要約の文(モデルに渡しているもの)と記録が読める
function Divider({ compaction }: { compaction: Compaction }) {
  const size = compactionSize(compaction);
  return (
    <details className="divider">
      <summary>― ここまでを要約しました{size && ` ${size}`} ―</summary>
      <div className="divider-body">
        <RenderedText text={compaction.summary} />
        <div className="stats">{compactionStats(compaction)}</div>
      </div>
    </details>
  );
}

// ツールを使った送信の、答えまでの過程の枠。畳んだ状態で出し、開くと中に思考とツールのカードが並ぶ
// forceOpen の間は開いたままにする(外すと、ふだんの畳んだ状態に戻る)
function Process({ label, forceOpen, children }: { label: string; forceOpen: boolean; children: ReactNode }) {
  return (
    <details className="process" open={forceOpen ? true : undefined}>
      <summary>{label}</summary>
      <div className="process-body">{children}</div>
    </details>
  );
}

// 思考は畳んだ状態で出し、クリックで開いたときだけ中身を見せる
// msgId は、その回の保存された発言の ID(本文の検索で思考に当たった発言へ飛ぶ印。0072)
function Thinking({ label, text, msgId }: { label: string; text: string; msgId?: string }) {
  // 開いているときは、思考の続きが見えるように下まで送る(上にスクロールして読んでいる間は送らない)。
  // 開いたときは、一番下(最新の思考)から見せる
  const [open, setOpen] = useState(false);
  const box = useStickToBottom<HTMLDivElement>(text, open);

  return (
    <details className="thinking" onToggle={e => setOpen(e.currentTarget.open)} {...{ [THINKING_ATTR]: msgId }}>
      <summary>{label}</summary>
      <div ref={box}>{text}</div>
    </details>
  );
}
