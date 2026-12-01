# 0034: MCP のサーバーを画面から足す・変える・消す(アプリ)

- 状態: ✅ 完了(2026-11-03。ユーザーが動作を確かめ、仮の形で確定した)
- ロードマップ: ロードマップの外(TODO.md の「ロードマップの外でやりたいこと」)
- 決めた日: 2026-11-02(Chat でユーザーと決めた。案は Chat が今のコードを読んで出した。検討メモ:Chat の `mcp-editor-options.md`)
- 前提: 0006(MCP クライアント・`settings.json` の `mcpServers`・`Manager`)、0010(ツールの信頼・`tools.json`)、0014(プロファイルの「ツール」)、0024(aibow-server の MCP のサーバー・`server.json`)、0032(管理の画面。決定事項 10 で server.json の項目を画面に出さないとした)

## 目的

今は MCP のサーバーを足すのに `settings.json` を手で書き、アプリを起動し直す必要がある(2026-11-01、ユーザーの要望)。
**アプリの設定の画面から、MCP のサーバーを足す・変える・消す・試しにつなげるようにする**。
aibow-server(`server.json`)の分は、あとで同じ部品で作る(今回は作らない)。

学ぶこと:

- **設定の置き場所を1つにする**:画面から変えるものは、aibow が書くファイル(`mcp.json`)に置く。`tools.json`・`connection.json` と同じ考え方。
  手で settings.json に書いたサーバーも、起動したときに mcp.json へ移す(決定事項 13。2026-11-03 に改めた)
- **動いている仕組みに設定の変更を流す**:今は起動したときだけ読んで `Manager` の名前の一覧を固定で持っている。変えたら、そのサーバーだけ止めて、次の送信で起動し直す(KV キャッシュの話と同じで、「何が変わったら作り直すか」を決める練習)
- **既製の形に合わせる利点**:`mcpServers` の形は Claude Desktop などと同じなので、MCP サーバーの説明にある JSON をそのまま貼れる

## 今の作り(2026-11-02、Chat がコードを読んで確かめた)

- `settings.json`(`%APPDATA%\aibow\settings.json`・`AIBOW_SETTINGS`)の `mcpServers` を、起動したときに `aibow.LoadSettingsFile`(今は `config.LoadSettingsFile`)で読む。`serverUrl`・`serverKey`・`serverCert` と同居している
- 確かめるのは `aibow.CheckMCPServers`(今は `config.CheckMCPServers`。名前の重なり・`ServerConfig.Validate`)。アプリと aibow-server(`server.json`)で共有している
- `_cmd/aibow/main.go` の `startMCP` が `client.New(configs)` で `Manager` を作る。**サーバーが1つも無ければ `Manager` を作らない(nil)**。`Manager` は名前の一覧 `names` を作ったときに固定で持つ
- 会話の仕組みは `RemoteTools`(`Servers`・`Start`・`Tools`・`ListTools`)だけを見る。`ListTools` は「一時的に起動して一覧だけ受け取り、すぐ止める」(設定の画面で使っている)
- 足したばかりのサーバーは、`tools.json` の `seen` に無ければ `notDefault` に入れる(`ToolPrefs.NoteServers`。起動したときだけ呼ばれる)
- 設定の画面のタブは「基本設定・モデル・会話・サーバー・グループ・アカウント」(`SettingsView.tsx`)。MCP のサーバーの一覧は、会話の「ツール」(`ProfileTools.tsx`)に出る

## 決定事項

ユーザーと決めたこと(2026-11-01・02):

1. **アプリ側(settings.json の分)から作る**。aibow-server(server.json)の分は、あとで同じ部品を使って作る(今回はやらない)

話の流れから Chat が決めて書いたこと(2026-11-03 にユーザーが確かめた):

2. **権限の仕組みは作らない**。アプリを使う人 = その PC で決める人で、command はその人が自分の PC で動かすだけ(手で書くのと同じ)。
   アプリが aibow-server につないでいる(`serverUrl`)ときも、MCP のサーバーは手元で動くので同じように使える。ブラウザ(aibow-server の画面)にはこの画面を出さない
3. **置き場所は設定の画面の新しいタブ「MCP」**(アプリだけ)。会話の「ツール」は扱い(使う・確認する)を決める場所、「MCP」はサーバーそのものを足す場所、と分ける。
   「MCP」で変えたら、会話の「ツール」と入力欄の上の「この会話のツール」の一覧にもすぐ出る(今の `onToolsChanged` の流れ)
4. **部品は aibow-server でも使える形にする**:
   - Go:`mcpServers` だけのファイルを読む・書く係を、アプリに縛らない形で作る(パスを受け取る。aibow-server では `server-mcp.json` に使う見込み)。確かめるのは今の `CheckMCPServers` をそのまま使う
   - 画面:一覧・フォーム・JSON を貼る欄・試しにつなぐ、を1つの部品にし、呼ぶ口(一覧・保存・消す・試す)を外から渡す形にする(`ServerTools.tsx` と `ProfileTools.tsx` のように、アプリとブラウザで中身を分けない)

ユーザーと決めたこと(2026-11-02。Chat のおすすめをユーザーが選んだ):

5. **書く先は、aibow が書く新しいファイル `mcp.json`**(`%APPDATA%\aibow\mcp.json`・環境変数 `AIBOW_MCP`)。
   形は `{"mcpServers": {...}}`(settings.json と同じ形。そのまま写し合える)。書き方は `tools.json` と同じ(一時ファイルに書いてから名前を変える)。
   `settings.json` の `mcpServers` も今までどおり読む。両方を合わせたものを `Manager` に渡す(2026-11-03 に、読んだら mcp.json へ移すに改めた。決定事項 13)
6. **反映は、保存したらすぐ**(起動し直さない)。
   - 足した:次にそのサーバーを使う送信で起動する(今までと同じ)
   - 変えた・消した:動いていればすぐ止める。止めたサーバーのツールを実行中だった送信には、ツールのエラーとして返る(落ちたときと同じ扱い。0006)
   - 名前の順は毎回同じに保つ(ツールの並びが変わると KV キャッシュが効かなくなるため。足したり消したりで並びが変わるのは仕方ない)
7. **JSON を貼る欄を作る**。受け付ける形は3つ:
   `{"mcpServers": {"名前": {...}}}`(説明によくある形)/ `{"名前": {...}}` / `{"command": ...}` か `{"url": ...}` だけ(この形は名前を打つ)。
   貼ったら読み取って、フォームに入れる(1つのとき)か、足すサーバーの一覧を出して確かめてから足す(いくつかのとき)。
   今ある名前と同じなら、そのサーバーは足さずに理由を出す(上書きはしない。変えるときはフォームで)
8. **「試しにつなぐ」ボタンを作る**。保存する前のフォームの中身で、一時的に起動して一覧だけ受け取って止める(今の `ListTools` と同じ動き。保存していない設定を受け取れる形にする)。
   成功ならツールの数と名前、失敗ならエラーの最後の行(今の起動の失敗のお知らせと同じ文)を出す。`${workdir}` を使うサーバーは空の一時フォルダで試す(今の `ListTools` と同じ)。
   試しただけでは何も書かない。保存したときに、そのとき受け取った一覧を `tools.json` の `known` に覚えてよい(Code が決めてよい)

それ以外に Chat が決めて書いたこと:

9. **フォームの項目**:名前・種類(command / url)・command・args(1行に1つ)・env(キーと値の組)・url・headers(キーと値の組)・startupTimeout・callTimeout(秒。空なら 60)。
   `type` はフォームに出さない(種類で決まる。貼った JSON に書いてあれば `Validate` で確かめる)
10. **秘密の値は伏せ字で出す**:headers の値と env の値は、一覧とフォームで伏せ字にする。変えるときだけ打つ(空のまま保存したら前の値のまま)。
    `mcp.json` には settings.json と同じく平文で書かれることを、画面に一言添える
11. **名前は変えられない**(変えるときは消して足し直す)。名前は会話の設定(`mcp_servers`)と `tools.json` の扱いのキーになっているため。
    消しても `tools.json` の扱いと `seen` は残す(今の「settings.json から消しても残す」と同じ)
12. **画面から足したサーバーも、新しい会話で最初から使わない**(今の `NoteServers` の決まり。2026-10-15、ユーザーの指示)。保存したときに `NoteServers` を呼び、お知らせを出す
13. **settings.json に手で書いたサーバーは、起動したときに mcp.json へ移し、settings.json からは `mcpServers` を消す**(2026-11-03、ユーザーが決めた)。
    移したあとは、画面から足したものと同じく変える・消すができる。settings.json のほかの項目(`serverUrl` など)は、並びも値もそのまま残す。
    あとで settings.json に手で書いても、次の起動で同じように移る(説明にある JSON を settings.json に貼る、今までの足し方も使える)。

    改めた理由:もとは「settings.json の分は一覧に印を付けて出し、画面からは変えも消しもしない(手で書いた JSON を書き戻すと、並びや書き方を壊すため)」としていた。
    これはユーザーが決めたことではなく、0032 の決定事項 10(server.json の項目を**今回は**画面に出さない)を Chat が原則にしたもので、確かめずに作った。
    書き戻して失うのは並びと字下げくらいで、知らない項目も残せる。一方、置き場所が2つあると、画面から消せないサーバーや「使われていない」サーバーができて分かりにくい。
    mcp.json で管理するなら、settings.json に MCP のサーバーを置き続ける理由は無い、とユーザーと確かめた
14. **保存の前に確かめる**:今の `CheckMCPServers` を、settings.json の分と合わせた全体にかける(名前がツールの名前で重なる・`${workdir}` を url に書いた、など)。エラーなら保存しない
15. **`Manager` はサーバーが無くても作る**(画面から最初の1つを足せるように)。会話の仕組みの `remote == nil` の分かれ道は、空の `Manager` で同じ動きになるなら消してよい(Code が決めてよい)
16. **`mcp.json` が壊れていたら**、お知らせで伝えて `mcp.json` の分を使わずに起動し、画面からは保存させない(壊れたファイルを上書きしない。`tools.json` と同じ)

## 今回は入れないこと(先回りしない)

- aibow-server(`server.json`)の分を画面から変える(決定事項 1。あとで別の仕様にする。そのときに権限(管理者だけ)と、command を画面から書ける危うさ(サーバーの PC で好きなプログラムが動く)を決める)
- 名前を変える(決定事項 11)
- MCP の OAuth(TODO.md の別の行)
- MCP サーバーの一覧(レジストリ)から選んで足す

## 未決事項(2026-11-03 に、作った仮の形でユーザーが確定した)

1. **タブ「MCP」の見た目**:一覧(名前・種類・command か url・「settings.json」の印)と、足す・変えるのフォームを、同じタブの中でどう並べるか(右に出す / 下に開く / 別の窓)。
   → 利用者の一覧と同じ「一覧の行を押すと下にフォームを開く」に決めた
2. **変えたサーバーを止める時の扱い**(決定事項 6):実行中のツールがエラーになるのが困るようなら、「送信が終わってから止める」に変えるか。
   → 今のまま「保存したらすぐ止め、実行中のツールは『設定が変わったので止めました』のエラーで打ち切る」に決めた

## 完了の条件

- 設定の画面の「MCP」から、command と url のサーバーを足せる・変えられる・消せる。`mcp.json` に書かれ、settings.json は変わらない
- 起動し直さずに、足したサーバーが「この会話のツール」に出て、選んで送信すると起動してツールが使える。変えた・消したサーバーは止まる
- 足したサーバーは、新しい会話で最初から選ばれていない(お知らせが出る)
- JSON を貼る欄に、filesystem サーバーの説明にある `{"mcpServers": {...}}` を貼って足せる
- 「試しにつなぐ」で、ツールの数と名前が出る。command を打ち間違えると、エラーの最後の行が出る
- headers・env の値が伏せ字で出て、空のまま保存しても前の値が残る
- settings.json に手で書いたサーバーは、起動すると mcp.json に移り、画面から変える・消すができる。settings.json のほかの項目は残る(決定事項 13。2026-11-03)
- テスト:`mcp.json` の読み書き(壊れていたら書かない)・settings.json との合わせ方(同じ名前)・`Manager` の差し替え(変えたものだけ止まる・名前の順)

## 作業の順番

1. **段1(Go)**:`mcp.json` を読む・書く係(パスを受け取る形)と、settings.json との合わせ方。`Manager` を常に作り、設定を差し替える口(変えた・消したものを止める)と、保存していない設定で試す口を足す。テスト
2. **段2(Go の口)**:画面から呼ぶメソッド(一覧・保存・消す・試す・JSON を読み取る)。保存したら `NoteServers` とお知らせ、画面に一覧が変わったことを知らせる
3. **段3(画面)**:タブ「MCP」と、共用できる部品(一覧・フォーム・JSON を貼る欄・試しにつなぐ)。見た目はユーザーに見せて決める(未決事項 1)
4. **段4(書類)**:`_docs/mcp.md` の「設定ファイル」の表に `mcp.json` を足し、`_docs/usage.md` の MCP の足し方に画面からの足し方を書く

## 経過

### 2026-11-02(段1〜段4。Code)

- 段1:`mcpfile.go`(今は `config/mcp.go`。`MCPFile`・`MergeMCPServers`・`MCPConfig`)。`Manager` は設定を差し替えられるようにした(`Update`・`TryTools`・`ServerConfig.Equal`)。テストは `mcpfile_test.go` と `mcp/client` の `TestUpdate`・`TestUpdateFromEmpty`・`TestTryTools`
- 段2:`ui/mcpedit.go`(`MCPServerList`・`AddMCPServers`・`UpdateMCPServer`・`DeleteMCPServer`・`TryMCPServer`・`ParseMCPJSON`)。ブラウザの口(`browserMethods`)には載せず、`mcpConfig` が無ければ断る
- 段3:設定の画面のタブ「MCP」と `McpEditor.tsx`(呼ぶ口 `McpEditorAPI` を外から渡す)
- 段4:`_docs/mcp.md` の「画面から足す」・`_docs/usage.md`(MCP のサーバー・`AIBOW_MCP`)・`_docs/ui.md`・`_docs/structure.md`
- 一時ビルド(CDP)で確かめたこと:一覧に settings.json の印・settings.json のサーバーを試しにつなぐ(ツール 7 個)・2つ入った `{"mcpServers": …}` を貼る(settings.json と同じ名前は理由つきで外れる)→ 足す → `mcp.json` に書かれ settings.json は変わらない・お知らせ・`seen` と `notDefault` に入る・「この会話のツール」にすぐ出る・env の値が伏せ字で、空のまま保存しても前の値が残る・打ち間違えた command で試すと理由が出る・消す
- 確かめていないこと:モデルを読み込んで、画面から足したサーバーを選んで送信し、ツールを使う(`Manager` の単体テストで、足したものが次の `Start` で起動することだけ確かめた)

Code が決めたこと:

- 決定事項 6 の「すぐ止める」:SDK の `ClientSession.Close` は実行中の呼び出しが終わるのを待つので、サーバーごとに打ち切り用の ctx を持たせ、実行中の `tools/call` を「設定が変わったので止めました」のエラーで打ち切ってから止める。
  起動している間に設定が変わったら、つながったあとで捨てる(古い設定のサーバーを残さない)
- 決定事項 8 の `known`:試しにつないだときの設定と一覧をサーバーの名前ごとに覚え、同じ設定(`ServerConfig.Equal`)で保存したら `tools.json` の `known` に書く
- 決定事項 15:会話の仕組みの `remote == nil` の分かれ道は残した(空の `Manager` でも同じ動きで、aibow-server の側の作りを変えずに済むため)
- 決定事項 13 の起動のお知らせ:「MCP のサーバー X は、settings.json と画面から足した分(mcp.json の場所)の両方にあります。settings.json のほうを使います」。
  一覧では mcp.json のほうにも「使われていない」の印を付けて出す(消すことはできる)
- settings.json が壊れていたら、settings.json のサーバーだけを使わずに起動する(mcp.json のサーバーは使う)
- 貼った JSON は、外側の `{}` を付けずに写したもの(`"名前": {...},`)も読む。ほかのツールの項目(`disabled`・`autoApprove` など)は捨てる。1つで足せる(か名前を打つ)ものはフォームに入れ、それ以外は一覧で選んでから足す
- 未決事項 1 の見た目は、利用者の一覧と同じ「一覧の行を押すと下にフォームを開く」で作った(ユーザーに見てもらう)

### 2026-11-03(決定事項 13 を改めた。Code)

- ユーザーが「ボタンが無い」と気づいた。手元のサーバー5つがすべて settings.json に書いたもので、決定事項 13(もとの形)のとおり変えも消しもできなかった。
  もとの 13 はユーザーが決めたことではなく(0032 の「今回は出さない」を Chat が原則にした)、確かめずに作っていた。ユーザーと話して「mcp.json に寄せる」に改めた(決定事項 13)
- `MCPFile.MoveFromSettings`(起動したときに settings.json の `mcpServers` を mcp.json へ移す)と `removeSettingsKey`(今は `config.RemoveSettingsKey`。settings.json から `mcpServers` だけを消し、ほかの項目は並びも値も残す)を足した。`_cmd/aibow` の `startMCP` が呼ぶ。
  テストは `TestMoveFromSettings`・`TestMoveFromSettingsFails`
- Code が決めたこと:
  - mcp.json に同じ名前があれば、settings.json の設定にする(動いていたのは settings.json のほうなので、移しても動きが変わらない)。お知らせで伝える
  - 先に mcp.json、あとで settings.json を書く。settings.json を書き直せなかったら、settings.json の分として持ち続ける(画面で変えても次の起動で戻ってしまうため)。お知らせで手で消すよう伝える
  - 移せなかったとき(mcp.json が壊れている・ツールの名前で重なる)は、今までの「settings.json の印つき」の扱いを残す(そのための `MergeMCPServers` などはそのまま)
  - settings.json の写し(バックアップ)は作らない(`mcpServers` は mcp.json に移り、ほかの項目は残るので、失うものが無い)
- 確かめていないこと:実際の `%APPDATA%\aibow\settings.json` で起動して移ること(ユーザーの設定なので worktree からは触らない)

### 2026-11-03(完了。ユーザー)

- ユーザーが動作を確かめた(0034〜0037 をまとめて)。未決事項の2つは作った仮の形で確定し、Chat と Code が決めたこと(決定事項 2〜4・9〜12・14〜16 と、上の「Code が決めたこと」)もそのままでよいとした
