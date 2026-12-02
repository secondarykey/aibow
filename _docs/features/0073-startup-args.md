# 0073: 環境変数の代わりに起動の引数でも決められるようにする(画面のアプリと aibow-cli)

- 状態: ✅ 完了(2026-12-03 にユーザーが画面のアプリも確かめた)
- ロードマップ: ロードマップの外
- 決めた日: 2026-12-02(Code でユーザーと決めた。0071 の aibow-cli を確かめているときに出た)
- 前提: 0071(aibow-cli)、0019(画面で決めたつなぎ先)、0015 の 20(`AIBOW_SERVER_URL`)

## 目的

画面のアプリと aibow-cli には、環境変数でしか決められない設定がある(ログ・DB・設定ファイルの置き場所など)。
ほかのアプリからコマンドとして呼ぶとき、引数は書けても環境変数は設定しにくい(呼び出しの設定にコマンドの文しか書けない、など)。
aibow-server はもう、引数・設定ファイル・環境変数のどれでも決められるので、画面のアプリと aibow-cli もそろえる。

学ぶこと:

- **設定の強さの順**:同じ設定を何か所でも決められるとき、どれが勝つかを1つの決まりにする(aibow-server の「引数 > 設定ファイル > 環境変数 > 既定」)
- **コンソールの無いアプリの誤り**:画面のアプリは Windows ではコンソールを持たないので、引数の誤りを標準エラーに書いても誰にも見えない

## 決定事項(ユーザーと決めたこと。2026-12-02)

1. **画面のアプリ(`aibow`)と aibow-cli の両方で、環境変数の代わりに起動の引数でも決められるようにする**。環境変数も今までどおり使える
2. **鍵(`AIBOW_SERVER_KEY`・`AIBOW_API_KEY`)は引数にしない**。プロセスの一覧からほかの人に見えるため(0071 の決定事項と同じ。aibow-cli はファイルで渡す `--key-file` がある)
3. **画面で変えられる4つの設定(`AIBOW_HISTORY_TOKENS`・`AIBOW_MAX_TOKENS`・`AIBOW_GPU_LAYERS`・`AIBOW_PRESENCE_PENALTY`)は引数にしない**。
   この4つの環境変数は「DB にまだ値が無いときの初期値」で、引数を同じ扱いにすると「書いたのに効かない」が起きる。画面で変えるものなので、引数で決める用が無い

## 決定事項(Code が案を書き、ユーザーが確かめたこと。2026-12-02)

4. **強さの順は「引数 > 環境変数 > 既定」**(aibow-server と同じく引数を一番強くする)。
   aibow-server のつなぎ先は「`--server` > settings.json の `serverUrl` > `AIBOW_SERVER_URL` > 画面で決めたもの(connection.json)」。
   引数で決めたつなぎ先は、手で書いたもの(settings.json・環境変数)と同じく、画面では変えられない
5. **引数の誤り(知らない引数・値が無い・数でない)は、ログファイルとウィンドウの両方に出す**(今の環境変数の誤りと同じ扱い)。
   引数を先に読んでからログの出口を組む。引数そのものが読めないときも、読めた分(`--log-dir` など)は使う。
   ウィンドウにも出すのは、ショートカットやほかのアプリから起動した人はログを開かないと気付けず、誤ったまま動くと困る(`--db` の書き間違いで、ふだんの DB を触るなど)ため
6. **引数の名前と書き方**:`--名前 値` か `--名前=値`(`-名前` も同じ)。名前は環境変数から `AIBOW_` を除いて小文字・`-` つなぎにしたもの。ただしつなぎ先は aibow-cli と同じ `--server`。
   値の無い印(`--llama-log`)は書けば `1` と同じ。aibow-server は今のまま(Go の標準の `-port` の形。`--port` も通る)

   画面のアプリ:

   | 引数 | 環境変数 |
   |---|---|
   | `--lib` | `AIBOW_LIB` |
   | `--models-dir` | `AIBOW_MODELS_DIR` |
   | `--model` | `AIBOW_MODEL` |
   | `--image-max-tokens` | `AIBOW_IMAGE_MAX_TOKENS` |
   | `--llama-log` | `AIBOW_LLAMA_LOG` |
   | `--db` | `AIBOW_DB` |
   | `--settings` | `AIBOW_SETTINGS` |
   | `--tools` | `AIBOW_TOOLS` |
   | `--mcp` | `AIBOW_MCP` |
   | `--window` | `AIBOW_WINDOW` |
   | `--model-places` | `AIBOW_MODEL_PLACES` |
   | `--connection` | `AIBOW_CONNECTION` |
   | `--workspaces` | `AIBOW_WORKSPACES` |
   | `--log-dir` | `AIBOW_LOG_DIR` |
   | `--server` | `AIBOW_SERVER_URL` |
   | `--server-cert` | `AIBOW_SERVER_CERT` |

   aibow-cli(`--server` はもうある):

   | 引数 | 環境変数 |
   |---|---|
   | `--log-dir` | `AIBOW_LOG_DIR` |
   | `--settings` | `AIBOW_SETTINGS` |
   | `--connection` | `AIBOW_CONNECTION` |
   | `--sessions` | `AIBOW_CLI_SESSIONS` |

7. **使われなくなった `AIBOW_CTX` と、Ollama の `OLLAMA_MODELS` は引数にしない**(前者は使われなくなった。後者は Ollama が決める名前で、aibow の設定ではない)

## 今回は入れないこと

- aibow-server の引数の書き方を `--名前` にそろえること(今の `-port` のままで `--port` も通る)
- 画面のアプリの `-h`(使い方を出す)。コンソールが無く、出しても見えないため

## 未決事項

なし

## 完了の条件

1. `aibow --db D:/tmp/x/aibow.db --log-dir D:/tmp/x/logs` で起動すると、その DB とログのフォルダを使う(ログの「会話の保存先」の行で分かる)
2. 画面のアプリに知らない引数を付けて起動すると、ウィンドウとログに理由が出る
3. `aibow-cli --log-dir … --settings … --connection … --sessions …` で、環境変数と同じに動く
4. 引数と環境変数の両方を書くと、引数が勝つ
5. `go test ./...`・`_cmd` のテスト・`wails3 build`・`go vet` が通る

## 作業の順番

1. 引数を読む部分を `config` に足す(画面のアプリが使う。`config.Env` が引数を先に見る)
2. 画面のアプリ:`main` の最初に引数を読み、ログ・設定の読み込みに渡す。つなぎ先の `--server` を `config.ResolveServer` に足す
3. aibow-cli:4つの引数を足す
4. `_docs/usage.md`(環境変数の表に引数の列・aibow-cli の引数の表)・`_cmd/aibow/AGENTS.md`

## 経過

- 2026-12-02:aibow-cli を確かめているとき、ユーザーが「ほかのアプリから引数で呼ぶものに、環境変数を設定すれば、は難しい」と指摘した。画面のアプリも対象にし、鍵と画面で変えられる4つの設定は引数にしないと決めた
- 2026-12-02:作った。`config.ParseStartArgs` で読んだ引数を `config.Env.Args` に持たせ、`Env` が環境変数より先に見る(読む側の `env.String("AIBOW_DB", …)` は変えずに済んだ)。
  つなぎ先は `config.ResolveServer` に `ArgURL`・`ArgCert` と出どころ `args` を足し、設定の画面の「サーバー」は「起動の引数(`--server`)で決めてあるので、画面では変えられません」と出す。
  aibow-cli は `--log-dir`・`--settings`・`--connection`・`--sessions` を足した(引数の読み方は今の `cli.Parse`)。
  aibow-cli は実物で確かめた(`--log-dir` のフォルダにログが書かれ、`--settings`・`--connection` のファイルからつなぎ先を決めた)。
  画面のアプリは、ユーザーが使っているアプリと WebView2 のデータフォルダが重なるので起動せず、`loadConfig` のテスト(引数が環境変数より強い・`--server` が settings.json より強い・知らない引数が起動の誤りになる)で確かめた
- 2026-12-03:ユーザーが画面のアプリを引数を付けて起動して確かめた(完了の条件 1・2)
