# バージョンとローカルデプロイ・リリース

バージョンを上げる・アプリをインストールする・リリースする(GitHub Actions)ときに読みます。

| ファイル | 役割 |
|---|---|
| `_cmd/aibow/version` | バージョンの唯一の正。`//go:embed` で exe に入る |
| `_cmd/version.go` | `version` を config.yml / package.json / `internal/appversion/version` に書き写すスクリプト(リポジトリのルートで `go run _cmd/version.go`) |
| `internal/appversion/version` / `appversion.go` | MCP のサーバー(aibow-mcp)・OpenAI 互換 API(aibow-server)・aibow-cli のバージョン(3つの exe で1つを使う)。`_cmd/aibow/version` の写しで、手で書き換えない(`//go:embed` は自分のフォルダの下しか埋め込めないため写しを置く)。exe(`go build`・`go install`)は `version` のまま、`go run` で起動したものは patch を1つ上げて `+dev`(自分の exe が `go-build…` の一時フォルダにあるかで見分ける) |
| `internal/appversion` の `MinApp` | aibow-server が対応できる画面のアプリの最低バージョン(0054。返事の見出し `X-Aibow-Min-App-Version` で知らせる。[api.md](api.md) の「バージョンの受け渡し」)。`version` の写しではなく**手で書く定数**で、`go run _cmd/version.go` は書き換えず、`go run` でも `+dev` を付けない。下の「対応するアプリの最低バージョンを上げる」 |
| `_cmd/aibow/appversion.go` / `build_dev.go` / `build_production.go` | 画面・ウィンドウの名前・ログに出すバージョン。`wails3 dev` で起動したものは patch を1つ上げて `+dev` を付ける(`0.3.1` なら `0.3.2+dev`。まだデプロイしていない次のバージョンを作っている途中のため)。リリースのビルドは `version` のまま。見分けは、Taskfile がリリースのビルドにだけ付ける `production` のビルドタグ(Taskfile は変えない) |
| `_cmd/install.go` | 4つの exe(aibow・aibow-server・aibow-mcp・aibow-cli)を `_cmd/aibow/bin` に作り、インストール先へコピーするスクリプト(リポジトリのルートで `go run _cmd/install.go`)。npm install(無ければ)→ `wails3 build` → aibow-server・aibow-mcp・aibow-cli の `go build` → インストール先から起動しているものを止める → コピー。インストール先は `Taskfile.local.yml` の `DEPLOY_DEST` から読む。`-lib` で llama.cpp の DLL も、`-build-only` でビルドだけ(`Taskfile.local.yml` の deploy と install がビルドに使う) |
| `_cmd/aibow/Taskfile.local.yml` | ローカルデプロイ(`wails3 task local:deploy`)と、ビルドしてコピーするだけの `local:install`。各自が持つ個人用のファイルで、**Git に入れない(ひな形もコミットしない)**。`Taskfile.yml` から optional で読む |
| `.github/workflows/versionup.yml` | 正式なリリース。`main` への PR のマージで版を決め、ビルド情報が変われば PR(`chore: version …`)を作ってマージし、`v`+バージョンのタグを PAT で push する |
| `.github/workflows/release.yml` | `v` のタグの push で動き、3つの OS で aibow・aibow-server・aibow-mcp・aibow-cli を作って zip にし、GitHub のリリースの**下書き**を作る |
| `.github/variables` | CI が使う Go の版(`GO_VERSION`)と Wails の CLI の版(`WAILS_VERSION`)。Go は手元の `go version` と、Wails は `_cmd/aibow/go.mod` と同じ版にする(手元で Go や Wails を上げたら、ここも上げる)。`KEY=VALUE` の行だけを書く(コメントがあると CI が落ちる) |

### 対応するアプリの最低バージョンを上げる(`MinApp`)

- **アプリとサーバーのあいだのやり取り(`api/client` と aibow-server の API・欄・見出し)を、古いアプリが使えない形に変えたときに**、`MinApp` をその変更が入る版に手で上げる
  (入る版の決め方は下の「ローカルデプロイと正式なリリースの分け方」と同じ:`v`+今のバージョンのタグがあれば patch を1つ上げた版、無ければ今の版)
- 足すだけの変更(新しい API・古いアプリが読み捨てる欄)では上げない。ブラウザの画面は aibow-server が配るので同じ版で、`MinApp` に関係しない
- 初めの値は `0.9.3`(見出しを送り始めた版。それより古いアプリは版を送ってこないので、比べる相手にならない)
- 今は値を受け渡すだけで、版を比べて止めることはしない(判定のルールは将来決める。0054)

### ローカルデプロイと正式なリリースの分け方

- `wails3 task local:deploy` は手元へのインストール。バージョンの反映 → ビルド → ビルド情報だけのコミット → インストールまでを行い、**タグは打たない**。
  deploy した exe を人に渡しても、それは正式なリリースではない
- 正式なリリースは `main` への PR をマージしたとき。GitHub Actions(`versionup.yml`)が版を決めて `v`+バージョンのタグを打ち、`release.yml` がリリースの下書きを作る。
  下書きの zip を確かめてから、GitHub の画面で公開する
- 版の決め方は deploy も versionup も同じ `go run _cmd/version.go -auto`:`v`+今のバージョンのタグがある(= リリース済み)なら patch を上げ、無ければそのまま。
  リリースのあと `git fetch` で手元にタグを取ってくれば、次の deploy から次の版になる。main への PR をマージするたびにリリースが1つ作られる
- main は保護する(PR を通さないと入れない)ので、versionup もビルド情報を main に直接 push せず、`chore/version-<版>` のブランチで PR を作ってマージする(wails3 スキルの標準の形。2026-11-03、ユーザーと決めた)。
  手元で `local:deploy` してから PR を出せばビルド情報はそろっているので、この PR は作られない
- versionup が作る PR のタイトルは `chore: version` で始める。versionup はこのタイトルの PR のマージでは動かない(自分の PR で版をもう一度上げないため)
- push・PR・マージ・タグは PAT(secret の `MY_GITHUB_TOKEN`)で行う。`GITHUB_TOKEN` で push したタグではほかのワークフローが起動せず、release.yml が動かないため

### PAT を用意する

1. GitHub → Settings → Developer settings → Personal access tokens → Fine-grained tokens で、このリポジトリだけを対象にしたトークンを作る。
   権限は Contents: Read and write・Pull requests: Read and write・Workflows: Read and write(wails3 スキルの「PAT が必要な理由」と同じ)
2. リポジトリの Settings → Secrets and variables → Actions → New repository secret で、名前 `MY_GITHUB_TOKEN` で登録する
3. トークンには期限がある。切れると versionup が最初の「Check token」の次の checkout で失敗するので、作り直して secret を差し替える

main の保護(ブランチの保護かルールセット)で「マージの前に承認を必須にする」と、versionup が作った PR を自分でマージできずに止まる。
承認の数は 0 にしておく(PR を通すことだけを必須にする)
- zip に llama.cpp の DLL(`lib`)は入れない(GPU に合う版を各自が README の手順で取ってくるため)
- push や PR のたびにテストを流す CI(ci.yml)は置かない。3つの OS で毎回 wails3 build まで流すのは重すぎるため(2026-11-03、ユーザーと決めた)。
  テストは push の前に手元で AGENTS.md の「確認方法」を流す。ほかの OS で壊れていれば、main にマージしたときの release.yml のビルドで分かる

### CI で気を付けていること(wails3 スキルの注意事項)

- Go と Wails の CLI は `.github/variables` の版で入れる(`@latest` は使わない)。Go の版を使う Setup Go より前に読み込む。読み込むステップは `shell: bash`(Windows の既定の pwsh では `$GITHUB_ENV` に書けない)。
  Go を `go.mod`(`go-version-file`)から取らないのは、`go.mod` の `go` の行は「最低限の版」で、CI で使う版とは役目が違うため(上げると、使う人に新しい Go を求めることになる)
- Linux のランナーは、exe を作らないジョブ(versionup・release の下書きを作るジョブ)も含めて全部 `ubuntu-24.04` に固定する(`ubuntu-latest` は使わない)。`ubuntu-latest` は 2026-10-19 から Ubuntu 26 に移っていて glibc が新しく、そこで作った exe は古いディストリで起動しない。ジョブごとに OS が違うと、apt で入れるパッケージの名前なども食い違う。Linux 版を動かすには、使う PC に `libgtk-4-1` と `libwebkitgtk-6.0-4` が要る(zip では依存を伝えられない)
- macOS 版は `wails3 package` の ad-hoc 署名だけで、署名と notarize をしていない。ダウンロードした Mac では Gatekeeper が止める。`macos-latest` は arm64 なので Intel の Mac では起動しない
- `build/appicon.icon` はコミットしてある(無いと macOS 26 のランナーで `actool` が失敗する)
- Windows のランナーは `core.autocrlf=true` なので、checkout の前に `false` にする(CRLF になると gofmt -l に全部出る)
- `wails3 update build-assets` には `-name aibow -binaryname aibow` を必ず付ける(付けないと空になる)
- `package-lock.json` をそろえるのは `npx npm@11.20.0`(npm の版で lockfile の書き方が違うため。`_cmd/aibow/AGENTS.md`)
- `upload-artifact@v7` と `download-artifact@v8` が対(番号のずれは書き間違いではない)
- versionup がコミットするファイルは `Taskfile.local.yml` の `BUILD_INFO_FILES` と同じ一覧にする。片方を変えたらもう片方も直す

### ローカルデプロイ

- deploy は画面のアプリ(`aibow.exe`)と一緒に `aibow-server.exe`・`aibow-mcp.exe`・`aibow-cli.exe` も作ってインストールする(ビルドは `_cmd/install.go -build-only`。`Taskfile.local.yml` の `build-all` が呼ぶ)。
  aibow-server は画面(`web/dist/app`)を埋め込むので、`wails3 build` が画面をビルドした後に `go build` する。
  ビルドの手順を `Taskfile.local.yml` に書かず `_cmd/install.go` に置くのは、Git に入らない個人用のファイルに書くと、手順を変えたときに各自のファイルが古いまま残るため。
  `_cmd/install.go` の無いブランチでは、deploy と install は `build-all` の確かめで止まる。
  どちらも `CGO_ENABLED=0`・`-trimpath -ldflags="-w -s"` で、コンソールのアプリなので `-H windowsgui` は付けない。`go build` なので版は `version` のまま(`+dev` が付かない)
- `local:install` は deploy から版上げ・ビルド情報の反映・コミットを抜いたもの(止める → `_cmd/install.go -build-only` → コピー)。焼き込まれる版は `build/config.yml` などに今ある版
- `go run _cmd/install.go`(引数なし)は、`local:install` とほぼ同じことを Task なしで行う(ビルド → 止める → exe をコピー。`lib` は `-lib` のときだけ)。
  インストール先は `Taskfile.local.yml` の `DEPLOY_DEST` から読み、リポジトリには書かない。YAML は全部を読まず、`default "…"` の中の値か、そのまま書いた値だけを読む(外部パッケージを使わないため)。
  止めるのはビルドが通ってから(失敗したときに使えないままにしないため)で、aibow も含めてインストール先から起動しているものだけ(`stop-all` と違い、aibow も名前では止めない)。
  `build-all` は中で `-build-only` を付けて呼ぶ(付けないと、`DEPLOY_DEST=…` で変えた先と別の場所へもコピーしてしまうため)
- 起動中の exe は上書きできないので、deploy と install は最初に止める。aibow は名前で、aibow-server と aibow-mcp はインストール先から起動しているものだけを止める(`stop-tools`。`go run` や worktree で動かしているものを巻き込まない)
- バージョンを手で config.yml などに書かない。`_cmd/aibow/version` だけを変え、`go run _cmd/version.go` で書き写す(deploy は自動で行う)
- `v`+今のバージョンのタグがある(= リリース済み)なら、deploy が patch を自動で上げる。minor / major は `go run _cmd/version.go -bump` で上げてから deploy し、PR を出す
- `Taskfile.local.yml` とそのひな形・コピーはコミットしない(インストール先などローカルの設定をリポジトリに残さないため。ユーザーの方針)
- `Taskfile.local.yml` のタスクを、コミットする `Taskfile.yml` のタスクから呼ばない(持っていない環境で壊れる)
- deploy がビルド情報としてコミットするファイル(`Taskfile.local.yml` の `BUILD_INFO_FILES`)には `../../internal/appversion/version` も入れる(入れないと、バージョンを上げたときに写しだけがコミットされずに残る。2026-11-08 までは `../aibow-mcp/version` と `../aibow-server/version` の2つだった)
- deploy を試すときは `DEPLOY_DEST` を一時フォルダにし、試しに作ったコミットは消しておく
- 手でタグを作って push しない(`release.yml` が動き、リリースの下書きができる)。`git push --tags` も、手元にだけあるタグを全部 push してしまうので使わない
