# 0070: 大きくて編集しにくいソースを分ける

- 状態: 🔧 作業中
- ロードマップ: ロードマップの外(仕組みの整理。0.11.0 を出したあとの見直し)
- 決めた日: 2026-11-29(Chat が main の `648b529`(0.11.0)で行数と関数の長さを測り、`App.tsx`・`useChat.ts`・`auth/http.go`・`_cmd/aibow-server/admin.go`・`style.css` を読んで案を書いた。
  ユーザーが「4か所をまとめて1つの仕様にする」を選んだ)
- 前提: なし(動きを変えないリファクタリング)

## 目的

0.11.0 で見直しが一段落したので、**直すたびに長いファイルを行き来しなければならない所**を、動きを変えずに分ける。
大掛かりな作り直しはしない。ファイルを分ける・関数を名前の付いた単位に出す、だけで編集しやすさが目に見えて上がる所に絞る。

学ぶこと:

- **React のカスタムフック**:1つのコンポーネントに並んだ useState と useEffect を、「何のための状態か」でまとめて `useXxx` に出す。画面の部品(JSX)を出すのとは別の分け方
- **クロージャで状態を持つ長い関数の分け方**:1回の送信の間だけ使う変数を1つのオブジェクトにまとめると、イベントごとの処理を外の関数に出せる
- **Go の HTTP の口の並べ方**:無名関数を並べた `Handler` を、構造体のメソッドにして「道の表」と「中身」を分ける
- **CSS の順番(カスケード)**:同じ強さのルールは後に書いたものが勝つ。ファイルを分けても、import の順が今の順と同じなら結果は変わらない

### 今どうなっているか(Chat が測ったこと。main の `648b529`)

- Go はいちばん大きいファイルでも `conversation.go` の 930 行で、テーマごとに分かれている。長い関数は `auth/http.go` の `Handler`(279 行)、`_cmd/aibow-server/main.go` の `run`(180 行)、`_cmd/aibow-server/admin.go` の `adminHandler`(150 行)
- 画面は `style.css` が 1,231 行、`App.tsx` が 923 行。ほかのコンポーネント(`ConversationList`・`UserSettings`・`ProfileSettings`・`ChatView`)は 500〜600 行だが、もう小さな部品に分かれている
- `App.tsx` はほぼ全部が1つの `App` で、useState が 17 個、useEffect が 22 個。次のものが1か所に入っている:
  - どの画面を出すか(設定・管理・会話の設定・共有の会話を読む。`toggleSettings`・`toggleAdmin`・`openAccount`・`openConvSettings`・`onOpenShared`・`onOpen`)
  - 会話の一覧の開け閉め(狭いとき・`peek`・重ねて出す一覧・Esc)
  - 画面のエラー(`screenErrors`・`addError`・`addRecordError`・`inOpScope`)
  - 起動と、aibow-server に戻ったときの読み直し(`started`・`restored`・`initFailed`・`wasDown`・`onReconnect`)
  - 共有の会話(`shared`・`reading`・`copyReading`・`onSetInactive`)
  - 終わった会話のお知らせ(`notifyConversation`)
  - 入力欄まわりの組み立て(`input`。Composer・WorkspaceBar・WorktreeBar・ToolBar・ModelBar・Meter。約 100 行)と、会話の場所に出すものの選び分け(`content`)
- `useChat.ts` の `run` は1つの useCallback が約 225 行で、その中の `listener.current = ev => { switch … }` が 16 種類の ChatEvent を処理している。
  1回の送信の間だけ使う変数(`errors`・`userSaved`・`l`・`compacted`・`failed`・`ended` など)をクロージャで持っている
- `auth/http.go` の `Handler` は 11 個の口(`/_aibow/auth/me`・`login`・`logout`・`token`・`token/revoke`・`link/check`・`link`・`password`・`display`・`email` と残りの 404)を無名関数で並べ、`s`・`required`・`lim` を共有している。
  `adminHandler` も同じ形で 10 個(`/_aibow/admin/users` など)
- `style.css` は見出しのコメントで区切られている。だいたい、全体と配置(〜72 行)・チャット(〜414)・会話の一覧(〜575)・設定と管理の画面(〜895)・入力欄とその上の帯・worktree の差分・トースト(〜1093)・プロファイル・ログインの画面・共有(〜1231)

## 決定事項(ユーザーと決めたこと)

1. **次の4か所を、1つの仕様で分ける**(2026-11-29、ユーザーが選んだ):`App.tsx`・`useChat.ts` の `run`・`auth/http.go` の `Handler`(と `adminHandler`)・`style.css`

## 決定事項(Chat が案を書き、2026-11-30 にユーザーが「案のまま進める」と確かめたこと)

### 全体

2. **動き・見た目・文言を変えない**。名前を付け直す・コメントを動かすほかは、処理の中身を書き換えない。途中で不具合に気づいたら、直さずにこの仕様の「経過」に書き、ユーザーに見せる(別の課題にする)
3. **外部パッケージを足さない**(状態管理のライブラリ・CSS Modules・テストの道具など)
4. **今のコメント(なぜそうしているか、どの仕様で決めたか)は、コードと一緒に移す**。消さない
5. **段ごとにコミットを分ける**(下の「作業の順番」の1段 = 1コミット以上)。あとで1段だけ戻せるように

### A. App.tsx

6. **「何のための状態か」でカスタムフックに出す**。目安は次のとおりで、境目と名前は Code が決めてよい(決めたら「作業中に Code が決めたこと」に書く):
   - `useViews`:どの画面を出すか(設定・管理・会話の設定・共有の会話を読む)と、その切り替え(`toggleSettings`・`toggleAdmin`・`openAccount`・`openConvSettings`・`onOpen`・`onOpenShared` など)。
     `reading` は画面の切り替えと絡んでいる(開くと設定を閉じる、など)ので、ここに入れてよい
   - `useListPanel`:会話の一覧の開け閉め(`listOpen`・`peek`・`narrow`・`overlay`・Esc で閉じる・覚える `STORED_LIST_OPEN`)
   - `useScreenErrors`:画面のエラー(`screenErrors`・`addError`・`addRecordError`・`inOpScope`・`clearScreenErrors`)
   - `useStartup`:起動の読み込みと、aibow-server に戻ったとき・つなぎ直したときの読み直し
   - `useSharedConversations`:共有された会話の一覧(`shared`・`reloadShared`・`onSetInactive`・`copyReading`)
   - `useConversationNotices`:終わった・確認を待っている会話のお知らせ
7. **入力欄まわりの組み立て(`input`)を `ChatInput` コンポーネントに出す**。`serverWorkspace`・`browserOnlyWorkspace`・`workDir`・`convServers` の計算も一緒に動かしてよい
8. フックは `src/app/` か `src/` 直下のどちらに置くかを Code が決めてよい(今は `useChat.ts`・`useModels.ts` が `src/` 直下にある)
9. `App.tsx` が **500 行以下**になるのを目安にする(Chat の見込み。ぴったり合わなくてよい)

### B. useChat.ts の run

10. **1回の送信の間だけ使う変数を1つのオブジェクト(例:`RunState`)にまとめ、ChatEvent の処理を `run` の外の関数に出す**(例:`chatEvents.ts` の `applyEvent(rs, ev)`)。
    switch の表は残し、5 行を超える case の中身は名前の付いた関数にする(`compact`・`thinking`・`content`・`tool_result` など)
11. `run` には「始める → 待つ → 終わりを片付ける」の流れだけを残す。useCallback の依存と、`listener.current` を差し替える時機は変えない

### C. auth/http.go の Handler と adminHandler

12. **共有している値(`s`・`required`・`lim`)を持つ構造体(例:`authHTTP`)を作り、口ごとにメソッドにする**(`me`・`login`・`logout`・…)。
    `Handler` には `mux.HandleFunc("GET /_aibow/auth/me", h.me)` のような**道の表だけ**を残す。道・メソッド・返す形は変えない
13. `_cmd/aibow-server/admin.go` の `adminHandler` も同じ形にする

### D. style.css

14. **見出しの区切りで、5〜7 つのファイルに分ける**(例:`styles/base.css`・`chat.css`・`list.css`・`settings.css`・`composer.css`・`profile.css`・`login.css`。名前と境目は Code が決めてよい)
15. **ルールの順番を変えない**。今の上から順に切るだけで、ルールをほかのファイルへ寄せ集めない。`main.tsx` で今と同じ順に import する
    (ボタンの共通のルールのように場所に合わないものがあっても、順番が変わるので動かさない。気になったら「経過」に書く)

## やらないこと(先回りしない)

- `conversation.go`・`agent.go`・`profile.go`・`compact.go`・`format/gemma4.go`・`_cmd/aibow-server/main.go` の `run` を分ける(1つのテーマでまとまっていて読める。分けるとしても agent.go の「ツールの結果を会話の上限に収める」部分(`cutToFit` など)を別のファイルにする程度で、今回はしない)
- `ConversationList`・`UserSettings`・`ProfileSettings`・`ChatView` を分ける(もう小さな部品に分かれている)
- 状態の持ち方を変える(Context で配る・reducer にする・Go と画面のやり取りを変える)
- 画面のテストの仕組み(vitest など)を足す
- 見つけた不具合を、このリファクタリングの中で直す(決定事項 2)

## 未決事項

1. なし(フックの境目・ファイルの名前と置き場所は、決定事項 6・8・14 で Code が決めてよいことにした。決めたものは「作業中に Code が決めたこと」に書き、終わったら返事で見せる)

## 完了の条件

1. 動きが変わらない:`go test ./...`・`(cd _cmd/aibow && go test .)`・`go vet` が通る。auth と admin の口の今のテスト(`auth/*_test.go`・`_cmd/aibow-server/admin_test.go` など)を書き換えずに通る
2. 画面の型が通り、ビルドできる:`npm run build`(`tsc`)と `wails3 build` が通る
3. CSS の結果が変わらない:分ける前と後で `vite build` が書いた CSS を比べ、ルールの中身と順番が同じ(空白・コメント・ファイルの区切りの差だけ)
4. `App.tsx` の `App` がフックと部品を呼んで並べる形になっている(目安 500 行以下)。`useChat.ts` の `run` が ChatEvent の switch を中に持っていない。`Handler`・`adminHandler` が道の表だけになっている
5. 画面で一通り確かめる(Code が、テストの仕組みの無い画面について。[_docs/testing.md](../testing.md) の手順で):会話を送る(ツールあり・確認のカードあり)・止める・作り直す・今すぐ要約・
   設定と管理と会話の設定の画面の開け閉め(保存していない変更の知らせが出る)・狭いウィンドウで一覧を開いて Esc で閉じる・共有の会話を読んで複製する・ブラウザでログインとログアウト
6. ユーザーが、いつもの使い方で画面を触って変わりが無いことを確かめる
7. 分けたファイルを [_docs/ui.md](../ui.md)(画面の構成)と [_cmd/aibow/AGENTS.md](../../_cmd/aibow/AGENTS.md) の該当する所に書き足す(どのフックが何を持つか、CSS はどのファイルに何があるか)

## 作業の順番

1. 分ける前の `vite build` の CSS を取っておく(完了の条件 3 で比べる)
2. D:`style.css` を分ける → CSS を比べる(いちばん安全なので最初に)
3. C:`auth/http.go` の `Handler` → `adminHandler` → Go のテスト
4. B:`useChat.ts` の `run` → 画面で送信を確かめる
5. A:`App.tsx`。1つのフックずつ出し、出すたびに `tsc` を通す(`useScreenErrors` → `useListPanel` → `useViews` → `useSharedConversations` → `useConversationNotices` → `useStartup` → `ChatInput` の順を目安に)
6. 完了の条件 5 の確認 → ドキュメント(完了の条件 7)・TODO.md を直し、行数の前後と Code が決めたことをユーザーに見せる

## 作業中に Code が決めたこと

- D(決定事項 14):`src/styles/` に、分ける前の上からの順に7つ。`base.css`(明るさの色・スクロールバー・全体の配置・タイトルバー・入力欄の下のモデルとメーター・ボタンの共通の形)・
  `chat.css`(`main` から返事の下の行まで)・`list.css`(`nav.conversations` から会話の印まで)・`settings.css`(`.op-scope` からサーバーのタブまで)・
  `composer.css`(`footer` から入力欄の上の帯・worktree の差分・トーストまで)・`profile.css`(「---- プロファイル」から)・`login-share.css`(ログインの画面・起動し直しての画面・共有)。
  ログインと共有は別のテーマだが、7つに収めるため最後の2つの区切りを1つにした。各ファイルの頭に、import の順を変えない理由と中身を書いた
- C(決定事項 12・13):構造体は `auth.authHTTP`(`s`・`required`・`lim`)と `adminHTTP`(`st`・`initial`)。中身の変数は `h.s`・`h.required`・`h.lim`・`h.st`・`h.initial` に書き換えただけ。
  メソッドの名前は auth が `me`・`login`・`logout`・`token`・`revokeToken`・`checkLink`・`link`・`password`・`display`・`email`・`notFound`、
  admin が `users`・`addUser`・`resetLink`・`newKey`・`dropKey`・`disable`・`display`・`email`・`remove`・`notFound`
  (admin は中で呼ぶ関数 `createUser`・`resetPassword` などと同じ名前にすると読み違えるので、別の名前にした)。HandleFunc の上にあったコメントは、メソッドのコメントの後ろに移した
- B(決定事項 10・11):`src/chatEvents.ts` に、1回の送信の値 `RunState`・useChat の中のものをまとめた `RunDeps`(`rs.d`)・`applyEvent(rs, ev)` と、
  `show`・`liveProcess`・`reopen`・`done`・`showError` と、5 行を超える case の `onDone`・`onCompact`・`onReply`・`onConfirm`・`onToolResult`・`onThinking`・`onContent` を置いた。
  `Live`・`ErrorNote`・`secSince`・`elideText` も、イベントの処理が使うので一緒に移した。
  `RunState` には `l.userItemId` とは別に、run の引数の `userItemId` を持たせた(`showError` が「作り直す」を出すかに使うのは引数のほう。`l.userItemId` は会話を開き直すと null になる)

## 経過

- 2026-11-30:決定事項 2〜15 をユーザーに見せ、「案のまま進める」と確かめた
- 2026-11-30 D:`style.css`(1,231 行)を7つに分けた。`vite build` の CSS は、縮めたもの(本番)がバイトまで同じ。縮めないものは各ファイルの頭のコメントだけが増えた。
  `style.css` を指していたコメント(`AdminView`・`ConfirmChip`・`ConversationList`・`DeleteButton`・`TitleBar`・`theme.ts`)と、`_docs/rendering.md`・`_docs/ui.md` の参照を新しいファイルに直した(済んだ仕様の中の `style.css` は当時の記録なので直さない)
- 2026-11-30 C:`Handler`(279 行)・`adminHandler`(150 行)を URL の表だけにした(それぞれ 15 行・14 行)。移した中身は、`h.` を付けたほかは行ごとに同じ(行の集まりを比べた)。
  `go test ./auth` は通る。**見つけたこと(直していない)**:`go test ./_cmd/aibow-server` の `TestResolveOrder` が、分ける前(`df59bf9`)でも落ちる。
  got と want の表示は同じで、`reflect.DeepEqual` が違うと言う(空の map・スライスと nil の違いらしい。0065 で `Workspaces` を足したあたりから)。
  `go test ./...` は `_cmd` を含まないので、AGENTS.md の確認方法では見つからない。別の課題にするかをユーザーに聞く
- 2026-11-30 B:`run`(約 225 行)を約 60 行にした(始める → `rs` を組む → 呼ぶ → 待つ → 片付ける)。useCallback の依存と、`listener.current` を差し替える時機(呼ぶ前・終わったら null)は同じ。`tsc` は通る。画面での確認は A のあとにまとめて行う
