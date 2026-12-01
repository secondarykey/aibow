# AGENTS.md

このリポジトリで作業する AI エージェント向けの指示です。
ここには**全体に関わること**だけを書きます。個別の仕組みの詳細は、下の「作業内容ごとに読むもの」から辿ってください。
触らない部分の説明は読まなくて構いません。

## プロジェクトの目的

aibow は、ローカルLLMを使ったアプリを**自分で作りながら仕組みを学ぶ**ための学習プロジェクトです。
最終目標は次の2つです。

- ローカルLLMでバイブコーディングできるエージェントを自作し、その中身を理解する
- MCP の使い方と作り方(クライアント・サーバー両方)を理解する

完成品を早く作ることより、**各段階で何が起きているかが読んで分かること**を優先してください。

## 全体の構成(ステップ11: 共有。管理者・会話の公開範囲・共有の作業)

```
ウィンドウ(_cmd/aibow/frontend の React) ⇄ Wails v3 ⇄ aibow/ui ⇄ aibow ⇄ aibow/engine ⇄ yzma ⇄ llama.cpp(_cmd/aibow/lib\ の DLL)⇄ GPU
                                                                ⇅          ↑ aibow/format(書式)・aibow/models(_cmd/aibow/models\*.gguf / Ollama の保存フォルダ)
                                                     aibow/store(SQLite: %APPDATA%\aibow\aibow.db)
                                                     aibow/mcp/client ⇄ MCP のサーバー(%APPDATA%\aibow\mcp.json。設定の画面の「MCP」で足す。子プロセス)

MCP のクライアント(Claude Code・aibow など)⇄ 標準入出力 ⇄ aibow-mcp(_cmd/aibow-mcp)= aibow/mcp/server ⇄ aibow/tool
ほかのアプリ(メモ帳など)⇄ 引数・標準入出力 ⇄ aibow-cli(_cmd/aibow-cli)= aibow/cli ⇄ aibow(ループ・ツール・MCP のクライアントは aibow-cli の PC)⇄ aibow/api/client・aibow/store/remote ⇄ HTTP ⇄ aibow-server(0071。claude -p の置き換え)
aibow の組み込みのツール: 会話の仕組み ⇄ aibow/mcp/client の Local ⇄ MCP(メモリ内)⇄ aibow/mcp/server ⇄ aibow/tool

OpenAI 互換のクライアント(Cline など)⇄ HTTP(S)(既定は 127.0.0.1。外では API キー)⇄ aibow-server(_cmd/aibow-server)= aibow/api ⇄ aibow/engine
画面のアプリを aibow-server につなぐとき(**サーバーモード**。settings.json の serverUrl。ステップ8・10):aibow ⇄ aibow/api/client(生成)・aibow/store/remote(保存)⇄ HTTP ⇄ aibow-server(アプリは llama.cpp を読み込まず、会話は server.db。
  つながないとき(既定。**アプリモード**)は上の図のとおりアプリの中で llama.cpp を動かし、そのときは aibow-server と同時に使わない)
  ツールはアプリの PC で動くが、配布プロファイルで配られたサーバーのワークスペースのファイルのツールだけは、aibow/mcp/client の Workspaces ⇄ MCP(Streamable HTTP。/_aibow/workspaces/{名前}/mcp)⇄ aibow-server の aibow/mcp/server で動く(0067)
ブラウザ(http://127.0.0.1:8089/。ステップ9)⇄ HTTP(S)(画面と /_aibow/ui/ の呼び出しと SSE。ログインは cookie のセッション。ステップ10)⇄ aibow-server = aibow/ui ⇄ aibow(ツールはサーバーの PC で動く。配るプロファイルで選んだサーバーのワークスペース(server.json のフォルダの組。0065)を読み書きする。ステップ12)⇄ aibow/engine
  (画面は aibow/web に埋め込んだもので、デスクトップのアプリと同じ。会話は aibow-server の server.db。生成は OpenAI 互換の API と同じ engine・同じ順番待ちの席 api.Seat)
利用者(ステップ10):aibow-server の server.db に利用者・セッション・API キー(aibow/auth)。会話・プロファイル・表示の設定は持ち主で分かれ、誰のものかは ctx で運ぶ(aibow.WithUser)。
  既定でログインと API キーが要る(0020。login: false で 127.0.0.1 だけならログインなし(利用者 local))。-host で外に出すと、書いた値によらず要る([_docs/usage.md](_docs/usage.md) の「ほかの PC から使う」)
共有(ステップ11):管理者(コマンドで決める)は利用者の管理・使えるモデル・サーバーの PC の事情を変えられ、ほかの人の会話を読むだけで読める(ログに残る)。
  会話は全員か指定した人・グループ(0031)に共有でき(読むだけ。続けるときは写す)、管理者はプロファイルを配れる。誰に見えて誰が変えられるかは store の SQL の条件の1か所([_docs/conversations.md](_docs/conversations.md))
```

- **Ollama などの外部 LLM サーバーは使わない**。aibow のプロセスの中で llama.cpp を直接動かす。
  これはユーザーの明確な方針なので、LLM サーバーを別プロセスで立てる構成を提案・導入しないこと
  (aibow 自身の `aibow-server` は別。中で動くのは aibow の engine と llama.cpp で、ユーザーが決めて作ったもの。ステップ6・8)
- ただし **Ollama を「モデルの管理係」として使うのは OK**(ユーザーの方針)。Ollama が保存したファイルを aibow が直接読む。Ollama のサーバーや API は使わない
- 画面は Wails v3 のデスクトップアプリ。画面のアプリは HTTP サーバーを立てない(以前のブラウザ版から移行した。OpenAI 互換の API は別の exe `aibow-server` が立てる)。
  ブラウザから使うときは、`aibow-server` が同じ画面(`web`)を配り、会話も持つ(ステップ9。[_docs/api.md](_docs/api.md) の「画面用の API」)。
  GUI の無い環境で確かめるための Wails の server モードは、確認用の一時ビルドだけで使う([_docs/env-cloud.md](_docs/env-cloud.md))

| 場所 | 中身 |
|---|---|
| ルート(`aibow` パッケージ。モジュール名は `github.com/secondarykey/aibow`) | 会話の仕組み(会話・エージェントループ・compact・設定・保存の約束 `Store`・生成の約束 `Generator`・会話の持ち主を `ctx` で運ぶ `WithUser`。0017・読み込んだファイル `File`。0030)。Wails を import しないライブラリ |
| `engine/` | llama.cpp で生成する部分(`engine` パッケージ。モデルの読み込み・生成・トークン数・KV キャッシュ・画像(mtmd。0030))。`format` と `models` を使い、会話の仕組みは知らない(生成だけを使えるように。0012 の 6-0) |
| `format/` | 書式(`format` パッケージ。チャットテンプレートと、会話の仕組みとエンジンの間で受け渡す形 `Message` / `Prompt` / `Output` / `ToolCall`)。`tool` だけを使う |
| `models/` | 使えるモデルの一覧(`models` パッケージ。GGUF と Ollama の目録と、画面で足した置き場所。ステップ8)と、GGUF の先頭からモデルの種類だけを読む `Arch`。何にも依存しない |
| `tool/` | ツール(`tool` パッケージ)。ツールの形と組み込みのツール・作業フォルダのツール。LLM・書式・会話・保存を import しない(MCP でツールだけを使うため)。`Replace`・`UnifiedDiff` はほかのアプリからも使う(0045) |
| `store/` | 会話の保存先(SQLite)と、利用者・セッション・API キー(`auth.Store`)。`store/remote/` は会話の保存を HTTP 越しに使う API(aibow-server の `/_aibow/store/`)とその HTTP 版(アプリの側。0017 の 10-3) |
| `mcp/client/` | MCP のクライアント(`client` パッケージ。SDK のパッケージ名 `mcp` と重ならないよう `mcp/` の下に置く。サーバーは `mcp/server/` に並べる)。`settings.json` の MCP のサーバーを起動し、そのツールを `tool.Tool` として見せる。aibow の中で `mcp/server` を動かし、組み込みのツールを MCP 越しに渡す(`Local`)。サーバーモードのアプリでは、aibow-server のサーバーのワークスペースの MCP の APIに HTTP でつなぎ、同じ扱いで渡す(`Workspaces`。0067)。`tool` と `mcp/server` を import し、ルートの `aibow` は import しない |
| `mcp/server/` | MCP のサーバー(`server` パッケージ。ステップ5)。`tool` のツールを MCP のツールとして出す。書き換えるツールはサーバーからユーザーに確かめる(MRTR)。ほかのアプリが自分のツールを出すのにも使う(`Options.Custom`。0045)。aibow-server はサーバーのワークスペースのファイルのツールを、Streamable HTTP の API(`HTTPHandler`。ステートレス)でアプリに出す(0067)。`tool` と SDK だけを使い、ルートの `aibow` は import しない |
| `api/` | OpenAI 互換の API(`api` パッケージ。ステップ6)。`engine` で生成だけを使い、ルートの `aibow`(会話の仕組み)は import しない。HTTP は標準の `net/http`。ステップ8で aibow 専用の API と欄(モデルの一覧・読み込み・トークン数など)を足した。生成の順番待ちの席 `Seat` はブラウザの会話(`ui`)と分け合う(ステップ9) |
| `auth/` | aibow-server の利用者とログイン(`auth` パッケージ。ステップ10の 10-1)。パスワードのハッシュ(`crypto/pbkdf2`)・cookie のセッション・ログインの API(`/_aibow/auth/`)・アプリ用のトークン(0019)・パスワードを決めるリンク(0022)・証明書のフィンガープリント。認証だけを受け持ち、ルートの `aibow` は import しない。保存は `store`(server.db) |
| `api/client/` | aibow-server につなぐクライアント(`client` パッケージ。ステップ8)。会話の仕組みの `Generator` と `ModelLoader` の HTTP 版。ルートの `aibow` は import しない |
| `ui/` | 画面向けの処理(`ui` パッケージ。ステップ9の 9-0 で `_cmd/aibow` から切り出した)。画面から呼ぶメソッド(`Service`。モデル・会話・設定・送信)と、モデルを扱う係(直接 `DirectHost`・aibow-server 越し `RemoteHost`)。ルートの `aibow` を使い、Wails を import しない。デスクトップのアプリは `ChatService` に埋め込んで Wails に渡す。ブラウザ向けには aibow-server が使う:aibow-server の engine でモデルを扱う係(`ServerHost`)と、画面用の HTTP のAPI(`Handler`。`/_aibow/ui/call/{メソッド}` と SSE の `/_aibow/ui/events`)。9-1。仕組みは [_docs/api.md](_docs/api.md) の「画面用の API」 |
| `web/` | 画面のビルド結果(`web` パッケージ。ステップ9の 9-2)。vite が `_cmd/aibow/frontend` から `web/dist/app` に書き、デスクトップのアプリと aibow-server の両方が `web.Files()` で埋め込む(写さない)。ビルドしていなければ `web/dist/index.html`(ビルドの仕方だけのページ) |
| `git/` | アプリが行う Git の操作(`git` パッケージ。0039)。`git` の exe を `os/exec` で呼ぶ(外部パッケージは使わない)。worktree を作る・本体の状態・差分・`git apply` で当てる・消す。ルートの `aibow`・`tool`・Wails を import しない(aibow-server からも使えるように。モデルに見せるツールは `tool`、アプリが行う Git の操作は `git`) |
| `config/` | アプリと aibow-server の設定ファイルと環境変数(`config` パッケージ)。アプリの手で書く `settings.json`(`SettingsFile`)・画面で決めた aibow-server のつなぎ先 `connection.json`(`ConnectionFile`。トークンは `internal/secret` で包む)・ツールの扱い `ToolPolicy` とその PC の既定 `tools.json`(`ToolPrefs`)・MCP のサーバー `mcp.json`(`MCPFile`・`MCPConfig`)・ワークスペース `workspaces.json`(`Workspaces`)・アプリモードのときに画面で足したモデルの置き場所 `model-places.json`(`PlacesFile`)・aibow-server の手で書く `server.json`(`ServerFile`)と書く `server-models.json`(`ServerModels`)・`AIBOW_` の環境変数(`Env`)。読んで確かめて書くまでで、強さの順はそれぞれの exe が決める。ルートの `aibow` を import しない(2026-11-08、ユーザーの指示で分けた) |
| `usage/` | aibow-server の使用量(0033。`usage` パッケージ)。生成1回ごとの記録の形と、生成に付ける付箋(呼び出し元・用途・会話・順番待ちを ctx で運ぶ)。何にも依存しない(会話の仕組み・`api`・`api/client`・`ui`・`store` から使う)。記録するのは `_cmd/aibow-server` の記録付きの engine |
| `mcp/internal/` | MCP のクライアントとサーバーの両方で使う部分(`meta`: `_meta` の名前) |
| `internal/proc/` | 子プロセスまでまとめて止める仕組み(`tool` の `run_command` と `mcp/client` で使う) |
| `internal/appversion/` | aibow-mcp・aibow-server・aibow-cli が名乗るバージョン(`_cmd/aibow/version` の写しを1つだけ埋め込む。`go run` なら patch +1 と `+dev`)。画面のアプリは別のモジュールなので自分の `appversion.go` を持つ([_docs/deploy.md](_docs/deploy.md)) |
| `log/` | aibow のログ(`log` パッケージ)。aibow のコードはログをここから出す。土台は wenteasy/log だが、使う人には `slog.Level` と `*slog.Logger` しか見せない。出口はアプリが `Init` で組み、ライブラリとして使う人は `SetLogger(*slog.Logger)` で aibow のログだけ別にできる(決めなければ `slog.Default()`)。詳しくは [log/AGENTS.md](log/AGENTS.md) |
| `_cmd/aibow/` | デスクトップアプリ(Wails v3 + React)。別モジュール |
| `_cmd/aibow-server/` | aibow のサーバーの exe(OpenAI 互換の API。既定は `127.0.0.1` で待ち受け、`-host` で広げるとログインと API キーが要る。HTTPS と自己署名の証明書(`cert`)・利用者のコマンド(`user`)もここ。ステップ10。ステップ8で `aibow-api` から名前を変えた)。引数・設定ファイル(`server.json`)・環境変数を読み、モデルを読み込んで `api` を動かす。ブラウザの会話(`ui` と `server.db`)も同じポートに載せる(ステップ9)。ルートのモジュールに入れている |
| `_cmd/dev/` | aibow-server を開発で動かす(`go run ./_cmd/dev server`。画面を vite の開発用サーバーから配り、aibow-server を `go run` で動かす)・exe を作る(`build`。画面をビルドしてから `go build`)スクリプト(0021)。画面のビルドを忘れて古い画面が埋め込まれる、をなくす。ルートのモジュールに入れている |
| `cli/` | aibow-cli の中身(`cli` パッケージ。0071)。引数(`claude -p` にそろえる)・ツールの名前の読み替え・つなぎ先と鍵・会話の仕組みの組み立て・出力の形。画面のアプリのサーバーモードから画面を外した形で、ツールの扱いはその回だけの決まり(`aibow.FixedTools`)で渡す |
| `_cmd/aibow-cli/` | コマンドラインから非対話でエージェントを動かす exe(0071)。引数を読んでログを組み、`cli.Run` を呼ぶだけ。ルートのモジュールに入れている |
| `_cmd/aibow-mcp/` | MCP のサーバーの exe(標準入出力)。引数を読んで `mcp/server` を起動するだけ。ルートのモジュールに入れている(Wails を使わないため) |
| `.github/` | GitHub Actions(main への PR のマージで版を上げてタグを打つ `versionup.yml`・タグの push で3つの OS の zip からリリースの下書きを作る `release.yml`)と、CI が使う Go と Wails の版(`variables`)。仕組みは [_docs/deploy.md](_docs/deploy.md) |
| `_docs/` | 仕組みごとの説明(下の表)と、機能の仕様(`_docs/features/`)。利用者向けの手順は `setup.md`(準備と起動)・`usage.md`(使い方と設定)・`structure.md`(構成とファイル) |
| `README.md` / `DEVELOPMENT.md` | 使ってみる人の入口(ビルドして使う・aibow-server を始める)/ 開発する人の入口(しくみ・開発モード・確かめ方・local:deploy・ロードマップ) |
| `TODO.md` | 残っている課題の一覧(入口。済んだものは載せない。行は「状態・一言・資料へのリンク」だけ。0025) |
| `_docs/backlog.md` | まだ仕様の無い課題の検討メモ(TODO.md の行の中身) |

## 作業内容ごとに読むもの

| 作業内容 | 読むもの |
|---|---|
| 生成・モデルの読み込みと切り替え・トークン化・プロンプトの書式・思考の振り分け・モデルの一覧・`engine` / `format` / `models` のパッケージの分け方 | [_docs/engine.md](_docs/engine.md) |
| ツール呼び出し・エージェントループ・書式の interface(`Format`)・ツールの追加・作業フォルダ・ファイルとコマンドのツール・実行前の確認 | [_docs/tools.md](_docs/tools.md) |
| MCP のクライアント・設定ファイル(`settings.json`)・MCP のサーバーの起動と終了・ツールの扱い(使わない / 確認する / 確認しない)と信頼・自作の MCP サーバー(`mcp/server`・`aibow-mcp`) | [_docs/mcp.md](_docs/mcp.md) |
| OpenAI 互換の API(`api`・`aibow-server`)・リクエストの変換・ツール呼び出しの変換(`tools` ⇄ `tool_calls`)・ストリーミング・思考の返し方・順番待ち | [_docs/api.md](_docs/api.md) |
| 会話の履歴・会話ごとの設定(会話の上限・返事の上限も)・アプリの設定・保存の約束(`Store`)・モデルに渡さない発言・作り直す / 送り直す | [_docs/conversations.md](_docs/conversations.md) |
| 会話の上限・compact(truncate / summary)・メーター | [_docs/compact.md](_docs/compact.md) |
| ファイルを読み込む(テキストのファイル・画像を発言に付ける・展開・会話の上限に入るか) | [_docs/conversations.md](_docs/conversations.md) の「読み込んだファイル」・画面は [_docs/ui.md](_docs/ui.md) の「ファイルを読み込む」・仕様は [_docs/features/0030-read-files.md](_docs/features/0030-read-files.md) |
| 画像を読む(mmproj・mtmd・画像トークン・チャンクと KV キャッシュ・M-RoPE の位置・OpenAI 互換の API の `image_url`) | [_docs/engine.md](_docs/engine.md) の「画像を読む」・[_docs/api.md](_docs/api.md) |
| SQLite の実装・マイグレーション | [store/AGENTS.md](store/AGENTS.md) |
| ログの出し方・出口(`Init`)・ライブラリとして使う人のログ(`SetLogger`)・異常終了の記録 | [log/AGENTS.md](log/AGENTS.md)(決めたこととやり残しは [_docs/features/0008-log.md](_docs/features/0008-log.md)) |
| アプリの起動・`ChatService`・環境変数の読み込み・Go と画面のやり取り | [_cmd/aibow/AGENTS.md](_cmd/aibow/AGENTS.md) |
| 画面(配置・会話の一覧・発言と返事の操作・フォーカス・スクロール・ウィンドウの移動とリサイズ・IME) | [_docs/ui.md](_docs/ui.md) |
| 返事の表示(Markdown・コードの色付け・mermaid の図と書き出し) | [_docs/rendering.md](_docs/rendering.md) |
| バージョン・ローカルデプロイ・リリースと CI(GitHub Actions) | [_docs/deploy.md](_docs/deploy.md) |
| 利用者向けの説明(README・準備と起動・使い方と設定・ファイル構成)・開発する人向けの説明(DEVELOPMENT.md)を直す | README は使ってみたい人が最初に読む入口で、**いちばん小さい形(この PC の中でモデルを動かすデスクトップのアプリ)を動かすところまで**を書く:要るもの・取ってくる・llama.cpp(版も)・モデル・ビルドして起動(配布用の exe が無いので `wails3 build` まで)。組織で使うこと(aibow-server・利用者の管理・HTTPS・ほかの PC から)は「できること」で**何ができるかが分かれば足り、やり方は README に書かず** [_docs/setup.md](_docs/setup.md) に書いて案内する(初めて起動したときは管理者がいない、のような最初につまずくことは、案内の1行で触れる)(2026-10-29、ユーザーの指示。2026-10-26 の「セットアップに絡むことは必ず README に書く」をこう改めた)。**開発の話(`wails3 dev`・worktree・確かめ方・local:deploy・しくみ・ロードマップ)は README と setup.md に書かず [DEVELOPMENT.md](DEVELOPMENT.md) に書く**(使ってみて、気に入ったら開発へ進む、の順。2026-10-29、ユーザーの指示)。詳しい説明は [_docs/setup.md](_docs/setup.md)・[_docs/usage.md](_docs/usage.md)・[_docs/structure.md](_docs/structure.md) に書く。いちばん小さい形の動かし方が変わる機能を足したら README も直す |
| アプリを起動して動作を確かめる(共通の手順と確認する項目) | [_docs/testing.md](_docs/testing.md) |
| ユーザーの Windows 環境(worktree)で起動して確かめる | [_docs/env-windows.md](_docs/env-windows.md) |
| クラウドセッション(GUI の無い Linux)で起動して確かめる | [_docs/env-cloud.md](_docs/env-cloud.md) |
| パラメータの調整・実際に動かして分かったことの記録 | [_docs/tuning.md](_docs/tuning.md) |
| 不具合の調査・`npm audit` の警告 | [_docs/known-issues.md](_docs/known-issues.md) |

## 作業の進め方

- 残っている課題は `TODO.md`、1つ1つの機能の仕様は `_docs/features/<番号>-<名前>.md` にある。作業を始める前に両方を読む
- 機能の仕様は、ユーザーが Chat で相談して決めたものを書いた「発注書」。書かれている決定事項に従い、「今回は入れないこと」は先回りして作らない
  (「今回は入れないこと」は、そのときの範囲の外にしただけ。ユーザーが求めたら、その仕様の決定事項に移して足してよい。説明するときも「しないことにしている」とは言わない。
  言うなら「0071 では入れなかった `--continue` を、今回入れます」。止めて確かめることではない)
- 仕様の「しないと決めたこと」(ユーザーが決めた原則)と、このファイルの技術方針は、守る約束。**依頼や作業がそれに反するときは、作業の前にそのことを指摘して確かめる**
  (黙って従わない・黙って破らない。言うなら「外部の LLM サーバーは使わない、と決めていることに反します(技術方針)。進めますか」。
  ユーザーが決め直したら、その仕様に誰がいつ決め直したかを書く。2026-12-01、ユーザーの指示)
- 仕様の「未決事項」は勝手に決めず、案を示してユーザーに確認する。作業中に新しく決めたことは、その仕様のファイルに書き足す
- 着手したら仕様の「状態」と `TODO.md` の行を 🔧 作業中にする。完了の条件を満たしたら、仕様の「状態」を ✅ 完了にし、`TODO.md` からは行を消す(済んだものは載せない。2026-11-03、ユーザーの指示)。
  確かめずに完了にしたことがあれば、`TODO.md` の「確かめていないこと」に1行足す
- `TODO.md` の行は短く保つ(ローカルのモデルも読む入口なので。0025)。段ごとの経過と決めたことは仕様のファイルに書き、TODO.md の行には書き足さない
- 仕様にした課題は `_docs/backlog.md` から節を消す。済んだことを backlog.md に残さない(経過は仕様に書く)
- 先の課題の機能を先回りして入れない
- 仕組みの詳細を書き足すときは、該当する `_docs/*.md` かパッケージの `AGENTS.md` に書く。このファイルには、全体に関わることと読む場所の案内だけを足す

## 技術方針

- **言語は Go**(1.27 以上。標準の `uuid` パッケージを使う)。Python など別言語の実装を持ち込まない
- Go の外部パッケージは次の7つだけ。それ以外は標準ライブラリで書く
  - yzma(github.com/hybridgroup/yzma): llama.cpp の呼び出し。`engine` パッケージだけで使う。llama.cpp との版の組み合わせは [_docs/engine.md](_docs/engine.md)
  - Wails v3: 画面。`_cmd/aibow` だけで使い、ルートの `go.mod` には入れない
  - `modernc.org/sqlite`: 会話の保存。`store` パッケージだけで使う
  - `github.com/pkg/diff`: 書き換えるツールの実行前の確認で見せる差分(diff)の計算。`tool` パッケージだけで使う(0005 の 3-2 でユーザーと決めた)
  - `github.com/modelcontextprotocol/go-sdk`: MCP の公式 Go SDK。`mcp/` の下(`mcp/client`・`mcp/server`)と、それを起動するだけの `_cmd/aibow-mcp` で使う(0006・0007 でユーザーと決めた)
  - `golang.org/x/net`(`html` と `html/charset`): URL を読むツール(`fetch_url`)で、HTML の字句と木の組み立て・文字コードの判定と変換。`tool` パッケージだけで使う。本文の取り出しと Markdown への書き直しは自分で書く(0036 でユーザーと決めた)
  - `github.com/wenteasy/log`: ログの土台(レベルの段階と、出口の部品 `SimpleHandler` など)。`log` パッケージだけで使い、aibow を使う人には wenteasy/log の型を見せない(2026-10-14、ユーザーの指定。shinte/ikkyoku の log と同じ形)
- C コンパイラなし(`CGO_ENABLED=0`)でビルドできる状態を保つ
- 外部パッケージ(Go・npm とも)を足すときは、理由と代替案を示してユーザーに確認してから足す
- チャットテンプレートなど、学習の対象になる仕組みはライブラリ任せにせず自分で書く
- 設定は `AIBOW_` で始まる環境変数にし、[_docs/usage.md](_docs/usage.md) の表に追加する(今ある環境変数はその表と [_cmd/aibow/AGENTS.md](_cmd/aibow/AGENTS.md))。
  画面のアプリと aibow-cli は、鍵と画面で変えられる設定を除いて、同じ設定を起動の引数でも決められるようにする(引数が強い。ほかのアプリから呼ぶとき、環境変数は設定しにくいため。0073)。
  画面で変えられる設定の環境変数は「DB にまだ値が無いときの初期値」で、画面で変えたら DB の値が優先
- 画面で変える設定は DB、手で書く設定(その PC でどう起動するか。aibow-server のつなぎ先 `serverUrl` など)は設定ファイル `settings.json`、画面で変えるがその PC の人が決めること(ツールの扱い)は `tools.json`、MCP のサーバーは `mcp.json`(画面で足す。settings.json に手で書いた `mcpServers` は起動したときにここへ移す。0034)、ワークスペース(PC のフォルダの組。会話は ID だけを持つ)と会話の worktree の結び付け(0039)は `workspaces.json`(0035)([_docs/mcp.md](_docs/mcp.md))、aibow-server のつなぎ先とアプリのログインは `connection.json`(0019。手で書いた `serverUrl` が強い)。会話をサーバーに置く形にしても手元に残るものを、会話の DB に入れない

## コードの書き方

- コメントは日本語。「何をしているか」より「なぜそうしているか」「ここで何を学べるか」を書く
- 1つの関数に処理を詰め込みすぎず、流れが上から読めるようにする
- エラーは握りつぶさず、原因と対処が分かる日本語のメッセージで画面かログに出す
- 画面・お知らせ・Notice / Warn / Error のログ・コマンドの出力の文は、読む人から見て書く(0048。2026-11-20、ユーザーと決めた):
  - 先に「使う人が何をすればいいか」(無ければ、使う人から見て何が起きたか)。中の事情(なぜそうなったか)は後ろか括弧に
  - その人に関係あるときだけ出す。条件でしぼれないもの(プロキシを使っているかなど)は、起動のログでなくドキュメントに書く
  - 開発する人向けの詳細(HTTP のメソッドとパス・戻り値・`[DONE]` などの印)は文の頭に置かず、括弧の後ろかログへ。Go の型名(`%T`)は画面に出さない
  - 学習用の詳細は Info / Debug のログ・マウスを乗せた説明に置く。Info / Debug のログ・ツールの説明と結果(読み手はモデル)・API を直接呼ぶ人向けの断り・`_cmd/dev` の出力は、この決まりの外
    (ただし造語を使わない、は Info のログにも当てる。確認の手順でログを読んでもらうことがあるため。2026-11-21)
  - 造語を使わない。仕様の中で付けた呼び名(札・水位・一歩・組など)は、画面・ログ・確認の手順に持ち出さない。使う人に見えるもの(会話の上限・ツールの結果・この質問への返事の途中)で言う
  - 画面の操作を頼むときは、場所と見た目まで書く(✕「「渡さない」にしてください」○「返事の下の作り直すボタン(↻)を押してください」)。押せば済む操作があれば、それを案内する
  - 言い訳にしない。「モデルが…できていません」のような、何かのせいにする説明を頭に置かない。起きたこと → 試すこと、の順で短く(6〜8 は 2026-11-21 に足した)
- 学習用のログ(トークン数、再利用数、速度、終了理由など)は残す。仕組みが観察できることが目的の一部
- ログは `aibow/log`(`log.Infof` / `log.Warnf` / `log.Errorf` など)から出す。標準の `log` や `slog`、wenteasy/log を直接使わない(`_cmd/aibow` も同じ)。レベルは、開発中・学習で観察するものは `Info`(生成の統計・ツールの実行・compact など)、レベルを上げても常に残したいものは `Notice`(起動した版・ログと会話の保存先・計算装置・読み込んだモデル・ほかの人に効く変更と権限の変更(配っているプロファイル・ツールの扱い・使えるモデル・サーバーのワークスペース)・削除・確認せずに実行したツール・つながった MCP のサーバー)、注意は `Warn`、失敗は `Error`(以前の「※」はレベルで表す)。
  ログは後から追いたい出来事の記録で、編集のたびには出さない(0053):自分にだけ効く設定の保存(自分のプロファイル・会話の設定)は `Info`、表示の設定(明るさなど)は出さない(`Debug`)。確定式の画面の「保存」は1回で1行にし、変えた項目を画面と同じ言葉で並べる(`aibow.ProfileChanges` / `SettingsChanges`。古い値と新しい値を比べるのはここだけ)。
  構造体・スライス・map を `%v` / `%+v` でそのまま出さない(スライスは「・」か「, 」でつなぐ)。ID だけでなく名前を書き、ID は括弧に入れる(「プロファイル「開発用」を削除しました(0193…)」)

## ユーザーとのやり取り

- **コマンドやツールを使うときは、それが何をするものかを必ず説明する**。説明なしにコマンドを並べない
- 新しい概念(例: KV キャッシュ、tool_call、MCP のトランスポート)を導入するときは、短い説明を添える
- ユーザーの環境: Windows、NVIDIA GPU(VRAM 8GB)、メモリ 64GB。シェルは bash(Windows 上の Git Bash など。PowerShell の `$env:` 構文は使えない)。パスは `/d/Go/Projects/aibow` の形で書く
- 主に使うモデルは Qwen3.5(4B / 9B)。ユーザーは Ollama でのモデル管理に慣れている
- **用語は、ユーザーが分かる言い方にする**。英語の技術用語を無理に和訳しない(例:証明書の fingerprint は「指紋」ではなく「フィンガープリント」。日本語の「指紋」は人の指紋にしか読めない。2026-10-26、ユーザーの指示)。画面・ログ・ドキュメントのどれも同じ
- 画面・ログ・ドキュメントには中の呼び名・造語を使わない(0048 の言い換え表。ドキュメントは 2026-11-21 にそろえた):「口」→ API(OpenAI 互換の API・aibow 専用の API)・「道」→ URL・「ログインなしの形」→ ログインなしで使うとき・
  「この PC の上」→ この PC・「サーバーの PC の事情」→ モデル・GPU の層数・置き場所(具体的に)・トークンを「包む」→ 暗号化して保存する・「ブラウザの会話」→ ブラウザから使う会話。
  「札」(短い札)→ 短い一文・「水位」→ 省き始める目安(会話の上限の 3/4)・「今の組の古い一歩」→ この質問への返事の途中で前に使ったツールの結果(と思考)・発言の ID(UUIDv7)→ 発言の ID(この4つは画面・ログ・確認の手順で。2026-11-21)。
  「作業領域」は今までの言葉として残す。画面のボタンと、その説明・確かめる文・トースト・エラーの言葉は [_docs/ui.md](_docs/ui.md) の「ボタンの言葉と見た目」の表にそろえる(0050。「降ろす」→ アンロード・「写す」→ 複製・「しまう」→ アーカイブ・「消す」→ 削除 など)
- デスクトップのアプリの動かし方は「**アプリモード**」(既定。アプリの中で llama.cpp を動かす)と「**サーバーモード**」(aibow-server につなぎ、生成と会話の保存を頼む)と呼ぶ。「アプリの中で動かす形」「直接の形」「今の形」のような言い方はしない(2026-11-20、ユーザーの指示)

## 確認方法

変更後は最低限、次を実行してください。

```bash
gofmt -l .                       # 整形が必要なファイルを表示(何も出なければ OK。_cmd も含む)
go test ./...                    # 書式(公式テンプレートとの一致)、思考とツール呼び出しの振り分け、ツール、エージェントループ、Ollama の目録、会話の仕組み、compact、設定の引き継ぎ、SQLite(マイグレーション)のテスト(モデル不要)
go test ./_cmd/aibow-server ./_cmd/aibow-mcp ./_cmd/dev  # aibow-server などのテスト(設定の強さの順・管理者の API など。_ で始まるフォルダは ./... に入らない)
(cd _cmd/aibow && go test .)     # 画面のアプリのテスト(起動のときの設定・aibow-server のつなぎ先。別モジュールなので ./... に入らない)
(cd _cmd/aibow && wails3 build)  # バインディング生成 → 画面の型チェックとビルド(tsc + vite)→ Go のビルド
go vet ./... ./_cmd/aibow ./_cmd/aibow-mcp ./_cmd/aibow-server ./_cmd/aibow-cli  # よくある間違いを静的チェック(./... は _cmd を含まないので並べる)
```

画面のビルド結果は共有のパッケージ `web/`(`web/dist/app`。Git には入れない)に出て、`_cmd/aibow` と `_cmd/aibow-server` が埋め込みます。画面をビルドしていなくても `go vet` / `go build` は通ります(「画面がビルドされていません」と出すだけの `web/dist/index.html` が入る)。画面を確かめるとき・exe を作るときは、先に `wails3 build` で画面をビルドします。aibow-server は `go run ./_cmd/dev server`(画面は vite から配る)・`go run ./_cmd/dev build`(画面をビルドしてから exe を作る)を使う(0021)。

アプリを起動して確かめるときは、**先に必ず [_docs/testing.md](_docs/testing.md) と、今いる環境のファイルを読んでください**。

- ユーザーの Windows 環境: [_docs/env-windows.md](_docs/env-windows.md)。worktree でやってはいけないこと(`lib\` / `models\` を作る、本体へのリンクを張る、ユーザーの DB やアプリに触れる)が書いてあります
- クラウドセッション(GUI の無い Linux): [_docs/env-cloud.md](_docs/env-cloud.md)。画面を server モードで確かめる方法が書いてあります
