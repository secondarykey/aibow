# 全体の構成とファイル

aibow がどう組み立てられているか(画面・Wails・llama.cpp・保存)と、リポジトリのファイルの役割です。
仕組みごとの詳しい説明は、同じフォルダの各ファイル(`engine.md`・`tools.md` など)にあります。

## しくみ

```
ウィンドウ(_cmd/aibow/frontend の React) ⇄ Wails ⇄ aibow ⇄ 関数呼び出し ⇄ llama.cpp(_cmd/aibow/lib の DLL)⇄ GPU
                                                  ⇅                           ↑
                                  会話の保存(SQLite)   _cmd/aibow/models\*.gguf  または  Ollama が保存したモデル
                                                  ⇅
                                  MCP のサーバー(mcp.json に書いたもの。子プロセスとして起動し、標準入出力で話す)
```

画面は [Wails v3](https://v3.wails.io/) のデスクトップアプリです。Wails は OS に入っている WebView(Windows なら WebView2)で HTML の画面を出し、
画面の JavaScript から Go のメソッドを呼べるようにする枠組みです。画面は React + TypeScript で書き、Vite でビルドして実行ファイルに埋め込みます。
Go のメソッドを呼ぶための TypeScript の関数と型(バインディング)は、`wails3 generate bindings` が Go のコードから自動で作ります。

aibow が llama.cpp(LLM を計算するライブラリ)を直接読み込み、モデルの読み込みから1トークンずつの生成まで、自分で行います。
Ollama のサーバーは使いません。ただし、**Ollama で `ollama pull` したモデルはそのまま使えます**。
Ollama が保存したファイルを aibow が直接読むので、Ollama は起動していなくて構いません。
「モデルの管理は Ollama、動かすのは aibow」という分担です。

## ファイル構成

| ファイル | 役割 |
|---|---|
| `aibow.go` | パッケージの説明。リポジトリのルートは会話の仕組み(`aibow` パッケージ)で、画面のことは知らない |
| `engine/` | llama.cpp を呼んで文章を生成する部分(モデルの読み込み・入れ替え、トークン化とトークン数を数えること、計算、選択の繰り返し、生成された文字の切れ目や文字にならないバイトの扱い)。会話の仕組みを知らないので、生成だけを使うこともできる。画像は、画像を読む部品(mmproj)で画像トークンにして読ませる(`vision.go`・`chunks.go`。0030)。aibow-server では作業領域の中に複数のシーケンス(KV キャッシュの列)を持ち、同時に来た生成を1回の計算にまとめられる(`sequence.go`・`parallel.go`。0023) |
| `models/` | 使えるモデルの一覧を作る(`models\` フォルダと Ollama の保存フォルダと、画面で足した置き場所。Ollama の目録に画像を読む部品 projector があれば、その場所も持つ)。GGUF の先頭からモデルの種類(`general.architecture`)だけを読む部分(`gguf.go`。起動のときに書式に未対応のモデルを飛ばすため) |
| `format/` | 書式(チャットテンプレート)。会話を、モデルが理解する書式の1本の文字列にし、生成された文字を「思考」「答え」「ツール呼び出し」に振り分ける。今ある書式は Qwen3.5・Gemma 4・Llama 3・Granite 4(4.0・4.1)・Granite 4.2(一覧は [usage.md](usage.md) の「使えるモデル(書式)」)。テストのデータは `format/testdata/<書式の名前>/` |
| `conversation.go` | 会話の仕組み。発言を保存し、送信のたびに履歴を並べ直してモデルに渡す(モデル自身は何も覚えていない) |
| `prompt.go` | モデルに渡す内容を組み立てる部分。システムプロンプト(会話の設定 + 環境の説明 + 作業の決まり)・要約と履歴を並べた発言の列・ツールの定義 |
| `files.go` | 読み込んだファイル(テキストのファイル・画像。0030)。中身の確かめ(テキストか画像か・文字コード・大きさ)、会話の上限に入るか、テキストのファイルを発言の文の前に展開する、画像をエンジンに渡す形にする |
| `agent.go` | エージェントループ。モデルがツールを呼んだら実行し、結果を渡して続きを書かせる、をツールを呼ばなくなるまで繰り返す |
| `tools.go` | 会話で使うツール。並べる・使わない / 確認する / 確認しないの決め方・設定の画面に出す状態・MCP のサーバーを起動してツールを受け取る |
| `tool/` | ツールの形と、組み込みのツール(現在時刻・計算)・作業フォルダのツール(ファイルを並べる・読む・書き換える・コマンドを実行する)。LLM や会話の仕組みを知らない独立したパッケージ(MCP でツールだけを使うため)。`edit_file` の当て方(`Replace`)と差分(`UnifiedDiff`)は、ほかのアプリからも使える(0045) |
| `worktree.go` | worktree で作業する会話(0039)。最初に書き換える前に、会話ごとの worktree をリポジトリの中の `.aibow/worktrees/` に作り、最後に差分を本体に取り込む / 捨てる |
| `git/` | アプリが行う Git の操作(`git` の exe を呼ぶ)。worktree を作る・差分を取る・本体に当てる・消す。モデルには Git の操作をさせない(0039) |
| `mcp/client/` | MCP のクライアント。`mcp.json` に書いた MCP のサーバーを起動してつなぎ、そのツールを `tool` の形で見せる(公式の Go SDK を使う)。組み込みのツールも、aibow の中で自作のサーバーを動かして MCP 越しに呼ぶ |
| `mcp/server/` | 自作の MCP のサーバー。`tool` のツールを MCP のツールとして出す(公式の Go SDK を使う)。書き換えるツールは、実行する前にサーバーの側からユーザーに確かめる。ほかのアプリが自分のツール(`Options.Custom`)を出すサーバーにも使える(0045。[mcp.md](mcp.md) の「ほかのアプリから使う」) |
| `mcp/internal/` | MCP のクライアントとサーバーの両方で使う部分 |
| `internal/proc/` | 起動したプロセスを、子プロセスまでまとめて止める仕組み(コマンドのツールと MCP のサーバーで使う) |
| `internal/secret/` | 手元に置くアプリ用のトークンを、Windows の DPAPI で包む(標準の `syscall` で `crypt32.dll` を呼ぶ。Windows 以外は包まない。0019) |
| `internal/appversion/` | aibow-mcp・aibow-server・aibow-cli が名乗るバージョン。`_cmd/aibow/version` の写し(`version`。`go run _cmd/version.go` が書き写す)を埋め込み、`go run` で起動したものは patch を1つ上げて `+dev` を付ける |
| `log/` | aibow のログ。aibow のコードはここからログを出す。aibow をライブラリとして使う人は `log.SetLogger` で aibow のログの出し先(`*slog.Logger`)を決められる(決めなければ `slog.Default()`) |
| `config/` | アプリと aibow-server の設定ファイルと環境変数を読む部分。アプリの設定ファイル `settings.json`(手で書く設定。aibow-server のつなぎ先など)の読み込みと、MCP のサーバーを移したあとに `mcpServers` を消す書き直し(`settings.go`)・設定の画面の「サーバー」で決めた aibow-server のつなぎ先 `connection.json` の読み書き(`connection.go`。アプリ用のトークンは `internal/secret` で包む。0019)・aibow-server の設定ファイル `server.json` の読み込み(`server.go`)・`AIBOW_` の環境変数の読み方(`env.go`。誤りをまとめて返す)・ツールの扱いとその PC の既定 `tools.json`(`toolprefs.go`)・設定の画面の「MCP」から足した MCP のサーバー `mcp.json` と `settings.json` に手で書いた分を移す係(`mcp.go`)・ワークスペースの `workspaces.json`(`workspaces.go`)・aibow-server が書く `server-models.json`(`servermodels.go`) |
| `workspacedirs.go` | 会話の仕組みとワークスペースのつなぎ(`SetWorkspaces`)と、前の作業フォルダ(`work_dir`)を移す `MigrateWorkDirs`。`workspaces.json` の読み書きは `config/workspaces.go` |
| `compact.go` | 長くなった会話を「会話の上限」に収める仕組み(古い発言を捨てる / 要約する)と、メーターの計算 |
| `store.go` | 会話の保存先の約束(interface)と、会話・発言・要約の形。会話の仕組みは保存先が SQLite かどうかを知らない |
| `appsettings.go` | アプリの設定(GPU の層数・最後に使ったモデル・画面の設定)と新しい会話の既定の設定(会話の上限・返事の上限も入る) |
| `profile.go` | 設定のプロファイル(名前の付いた新しい会話の既定。値と決まり)と、起動したときの引き継ぎ |
| `store/sqlite.go` | 会話・発言・要約・読み込んだファイルを SQLite のファイルに保存する部分の土台(開く・持ち主・値の変換)。中身は区切りごとのファイルに分けている(`migrate.go`(テーブルの作り変え = マイグレーション)・`conversations.go`・`share.go`(共有)・`messages.go`(発言と読み込んだファイル)・`compactions.go`(要約)・`profiles.go`・`settings.go`) |
| `store/users.go` | aibow-server の利用者・セッション・API キーを保存する部分(ステップ10) |
| `store/remote/` | 画面のアプリの会話を aibow-server に保存するための API(サーバーの側)と、その HTTP 版(アプリの側)。ステップ10 |
| `*_test.go` | テスト(モデルなしで実行できる) |
| `api/` | OpenAI 互換の API(`/v1/models`・`/v1/chat/completions`)。`engine` で生成し、会話の仕組みは持たない(履歴を持つのはクライアント)。HTTP は標準ライブラリの `net/http` |
| `auth/` | aibow-server の利用者とログイン(ステップ10)。パスワードのハッシュ・cookie のセッション・ログインの API(`/_aibow/auth/`)・画面のアプリ用のトークン・本人がパスワードを決めるリンク・証明書のフィンガープリント。保存は `store/users.go`(server.db) |
| `api/client/` | aibow-server につなぐクライアント(ステップ8)。画面のアプリが aibow-server につなぐとき、会話の仕組みに渡す生成の部品になる |
| `ui/service.go` | 画面から呼ばれる Go のメソッドの係(`Service`)と、その作り方・起動と終了。メソッドは画面の区切りごとのファイルに分けている(`models.go`(モデル)・`appsettings.go`(アプリ全体と画面の設定)・`profiles.go`(プロファイル)・`tools.go`(MCP のサーバーとツールの扱い)・`conversations.go`(会話・メーター)・`share.go`(共有・ほかの人の会話を読む)・`groups.go`(グループ)・`send.go`(送信・今すぐ要約・ツールの確認))。会話の仕組みとの中継だけをする。Wails を使わないので、デスクトップのアプリと aibow-server(ブラウザ向け。ステップ9)の両方で使う |
| `ui/modelhost.go` | モデルを扱う係。アプリモードとサーバーモードの2つ |
| `ui/serverhost.go` | aibow-server の中で、ブラウザの会話のモデルを扱う係(ステップ9)。作業領域は変えず、サーバーの PC の事情は見せない |
| `ui/web.go` | ブラウザの画面用の HTTP のAPI(ステップ9)。`POST /_aibow/ui/call/{メソッド}` で `ui.Service` のメソッドを呼び、`GET /_aibow/ui/events`(SSE)で経過を送る |
| `ui/settings.go` | 新しい会話の既定(システムプロンプトなど)。アプリと aibow-server のブラウザの会話で同じにする |
| `web/` | 画面のビルド結果(`web/dist/app`。Git には入れない)。デスクトップのアプリと aibow-server が同じものを埋め込む。ビルドしていなければ `web/dist/index.html` の「画面がビルドされていません」が出る |
| `config/modelplaces.go` | アプリモードのときに、設定の画面の「モデル」のタブで足した置き場所を `%APPDATA%\aibow\model-places.json` に覚える |
| `_cmd/aibow-server/` | aibow のサーバー(OpenAI 互換の API と、ブラウザに配る画面と会話)の exe。`config.go` は引数・設定ファイル(`%APPDATA%/aibow/server.json`)・環境変数を読む部分、`main.go` はモデルを読み込んで `api` を `127.0.0.1` で待ち受けるだけ、`browser.go` はブラウザの会話(会話を `server.db` に保存し、`ui/web.go` の API を同じポートに載せる。ステップ9。ツールは組み込みの時刻・計算と `server.json` の `mcpServers`、扱いの既定は `server-tools.json`、サーバーのワークスペースは `server.json` の `workspaces`(前の形の `folders` も読む)。ステップ12・0065。並列数・作業領域・サーバーのワークスペースは管理の画面から server.json に書き戻せる。0061)、`log.go` はログの出口(`aibow-server_<日付>.log`)、バージョンはアプリと同じ(`internal/appversion`)。ルートのモジュールに入っている。画面のアプリがアプリモードでモデルを動かしているときは同時に使わない(アプリを aibow-server につないでいるときは同時に動かせる) |
| `_cmd/dev/` | aibow-server を開発で動かす(`go run ./_cmd/dev server`。画面は vite の開発用サーバーから配る)・画面と一緒に exe を作る(`go run ./_cmd/dev build`)スクリプト |
| `cli/` | aibow-cli の中身(0071)。`args.go` は引数(`claude -p` にそろえる)、`tools.go` は `--allowedTools` の読み替えと使えるツール・フォルダ・`--mcp-config`、`server.go` はつなぎ先と鍵(画面のアプリと同じ `config.ResolveServer` を使う)、`run.go` は会話の仕組みの組み立てと1回の送信・`--resume`・`--continue`、`sessions.go` は `--continue` で続けるフォルダごとの最後の会話(`cli-sessions.json`)、`prompt.go` は依頼の文(標準入力はパイプかファイルのときだけ)、`terminal*.go` は端末かの見分け(Git Bash の mintty も)、`progress.go` は端末のときの待っている間の様子、`memstore.go` は `--no-save` の保存先(会話だけメモリ)、`output.go` は出力の形と終了コード |
| `config/serverconn.go` | aibow-server のつなぎ先・鍵・証明書をどの設定から取るか(settings.json > `AIBOW_SERVER_URL` > connection.json)。画面のアプリと aibow-cli が使う |
| `_cmd/aibow-cli/` | コマンドラインから非対話でエージェントを動かす exe(0071)。`main.go` は引数を読んで `cli.Run` を呼ぶだけ、`log.go` はログの出口(`aibow-cli_<日付>.log`。`--verbose` のときだけ標準エラーにも)。ルートのモジュールに入っている |
| `_cmd/aibow-mcp/` | 自作の MCP のサーバーの exe(標準入出力で話す)。`main.go` は引数の作業フォルダを読んで `mcp/server` を動かすだけ、`log.go` はログの出口(アプリと同じフォルダの `aibow-mcp_<日付>.log`)、バージョンはアプリと同じ(`internal/appversion`。`_cmd/aibow/version` の写しで、aibow-server と共通)。ルートのモジュールに入っている |
| `_cmd/aibow/main.go` | デスクトップアプリの起動(Wails のアプリとウィンドウを作る) |
| `_cmd/aibow/config.go` | 環境変数から設定を読む(`settings.json` も読み、aibow-server のつなぎ先を決める。MCP の係を作るのは `main.go`) |
| `_cmd/aibow/connection.go` | 設定の画面の「サーバー」から呼ぶメソッド(つなぎ先を確かめる・つなぐ(「接続」)・戻す。起動し直すと切り替わる。0019・0047)。ログインはログインの画面から(`account.go` の `Login`) |
| `_cmd/aibow/service.go` | `ui/service.go` のメソッドを Wails に渡す(`ChatService`)。Wails が要るもの(フォルダを選ぶダイアログ・画面へのイベント)だけを持つ |
| `_cmd/aibow/frontend/src/` | チャット画面(React + TypeScript)。`App.tsx` が全体、`backend.ts` が Go を呼ぶ係(Go を呼ぶのはここだけ。中身はデスクトップの `backendWails.ts` とブラウザの `backendWeb.ts`)、`use*.ts` が Go とのやり取り、`components/` が表示 |
| `_cmd/aibow/frontend/bindings/` | `wails3 generate bindings` が作る、Go のメソッドを呼ぶ関数と型(自動生成。手で直さない) |
| `_cmd/aibow/build/` / `Taskfile.yml` | `wails3 dev` / `wails3 build` の設定(アプリ名、アイコン、OS ごとのビルド手順) |
| `_cmd/aibow/version` | アプリのバージョン(唯一の正)。exe に埋め込まれ、タスクバーなどに出るウィンドウ名に入る |
| `_cmd/version.go` | `version` の値を `build/config.yml` / `frontend/package.json` に書き写す・上げるスクリプト |
| `_cmd/install.go` | 画面のアプリ・aibow-server・aibow-mcp・aibow-cli の4つを、画面から順にビルドして `_cmd/aibow/bin` に置き、インストール先(`_cmd/aibow/Taskfile.local.yml` の `DEPLOY_DEST`)へコピーするスクリプト(`go run _cmd/install.go`。`-lib` で llama.cpp の DLL も、`-build-only` でビルドだけ) |
| `go.work` | ルートと `_cmd/aibow` の2つのモジュールをまとめる(下の説明を参照) |
| `_cmd/aibow/lib\` | llama.cpp の DLL(自分で取得。Git には入れない) |
| `_cmd/aibow/models\` | 自分でダウンロードしたモデル(Git には入れない) |

llama.cpp の呼び出しには [yzma](https://github.com/hybridgroup/yzma) という Go のライブラリを使っています。
llama.cpp の C の関数を Go から呼べるようにするだけの薄い層で、C コンパイラ(cgo)は不要です。
会話の保存には SQLite のドライバー [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) を使っています。
SQLite の C のコードを Go に変換したもので、こちらも C コンパイラは不要です。
MCP のやり取りには公式の [Go SDK](https://github.com/modelcontextprotocol/go-sdk)(`mcp/` の下と、それを起動する `_cmd/aibow-mcp` だけで使う)、確認の差分の計算には [github.com/pkg/diff](https://github.com/pkg/diff)(`tool` だけで使う)を使っています。
ログの土台には [github.com/wenteasy/log](https://github.com/wenteasy/log)(`log` パッケージだけで使う。標準の `log/slog` に段階とハンドラを足すもの)を使っています。aibow を使う人には wenteasy/log の型は見えません。

Wails に依存するのは `_cmd/aibow` だけです。`_cmd/aibow` は自分の `go.mod` を持つ別のモジュールにしてあり、
ルートの `go.mod` は yzma・SQLite のドライバー・MCP の SDK・diff だけに依存します。`go.work` は「この2つのモジュールを一緒に扱う」という Go のワークスペースの設定で、
これがあるので、`_cmd/aibow` でビルドすると、ルートの `aibow` パッケージ(手元のコード)が使われます。
(`_` で始まるフォルダは `go test ./...` などの `./...` に含まれないので、ルートのテストは Wails なしで動きます)

モジュール名は GitHub の置き場所に合わせた `github.com/secondarykey/aibow` です(画面のアプリは `github.com/secondarykey/aibow/_cmd/aibow`)。
ほかのリポジトリから import したり、ほかの PC から `go install` したりするときは、この名前で探されます。
