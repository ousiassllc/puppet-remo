# Windows 実機スモーク手順（M1: platform・ホットキー・UI Automation・Wails シェル。M1.5: アプリ起動・許可リストは §3.8・§4.8、ブラックリスト方式は §4.16。M2: 継続キャプチャ `Capturer.Watch` は §3.9）

CI は GitHub のランナー（`ubuntu-latest`）で動き対話デスクトップがなく、Windows 向けのコードは `GOOS=windows` の `go build` / `go vet` のクロスコンパイルで検査するだけなので、GDI キャプチャ・`SendInput`・ウィンドウ列挙・クリップボード・UI Automation・グローバルホットキー・Wails のウィンドウ／トレイは CI では動かない（[コンポーネント設計](../components/overview.md) §10、NFR-O04）。本書は M1 の実装を**実機で**確かめる唯一の手順書で、§1〜§3 は `internal/platform/windows`（FR-M01〜M14）、§4 は Wails のシェルと結線（FR-H01・FR-H06・FR-S08、S11）、§5 は既知の制約。継続キャプチャ（DXGI・`Capturer.Watch`）は §3.9、操作中オーバーレイは §4.12 で確認する。

## 1. 準備

- 対話デスクトップのある Windows 10 / 11 の実機か VM。**使い捨ての環境**で行う（入力のテストは実際にカーソルを動かし、クリック・キー・文字入力を前面のウィンドウへ送る）。
- Go（`go.mod` の `go` 行のバージョン）をインストールする。cgo は不要。
- 確認したい構成を用意する: 単一モニターと、2 枚以上のモニター（左や上に副モニターを置いて座標が負になる配置を含む）、表示スケール 100% / 150% / 200%（設定 → ディスプレイ）。
- 前面に置くウィンドウとしてメモ帳を開き、空の文書にしておく。

## 2. 契約テスト（自動）

CI で偽の実装に流す契約テスト（`internal/platform/platformtest`）を、そのまま Windows 実装に流す。ビルドタグ `smoke` が必要。

```powershell
go test -tags smoke -v -count=1 ./internal/platform/windows/
```

| 環境変数 | 既定 | 意味 |
|---------|------|------|
| `PUPPET_REMO_SMOKE_INPUT` | 未設定 | `1` のときだけ入力のテスト（`TestSmokeInput`）を走らせる。カーソルを動かし、クリック・ホイール・キー・文字入力を前面へ送る |
| `PUPPET_REMO_SMOKE_X` / `PUPPET_REMO_SMOKE_Y` | プライマリモニターの中央 | 入力のテストがクリックしてよい座標（仮想デスクトップ上の物理座標）。害のない場所を指定する |
| `PUPPET_REMO_SMOKE_CLIPBOARD` | 未設定 | `1` のときだけクリップボードのテスト（`TestSmokeClipboard`）を走らせる。終了時にテキストを元に戻すが、テキスト以外の内容は失われる |
| `PUPPET_REMO_SMOKE_LAUNCH_ELEVATED` | 未設定 | `requireAdministrator` のマニフェストを持つ実行ファイルのパス。設定すると `TestSmokeAppLauncher` が `elevation_required` を確かめる（§3.8 L4）。未設定なら飛ばす |
| `PUPPET_REMO_SMOKE_LAUNCH_DENIED` | 未設定 | 起動を OS に拒否される実行ファイルのパス（ACL で実行を拒否したファイルなど）。設定すると `TestSmokeAppLauncher` が `access_denied` を確かめる（§3.8 L5）。未設定なら飛ばす |
| `PUPPET_REMO_SMOKE_LAUNCH_MAPPED` | 未設定 | ネットワークのマップドドライブ上の実行ファイルのパス（例: `Z:\tools\app.exe`。事前に `net use` などで割り当てておく）。設定すると `TestSmokeAppLauncherLocation` が `access_denied` を確かめる（§3.8 L18）。`GetDriveType` がネットワークでなければ・未設定なら飛ばす |
| `PUPPET_REMO_SMOKE_LAUNCH_UNC` | 未設定 | ネットワーク共有（UNC）上の実行ファイルのパス（例: `\\nas\share\app.exe`）。設定すると `TestSmokeAppLauncherLocation` が `access_denied` を確かめる（§3.8 L19）。管理者共有 `\\localhost\C$` は自動では使わない。未設定なら飛ばす |
| `PUPPET_REMO_SMOKE_PICKER` | 未設定 | `1` のときだけファイル選択のテスト（`TestSmokeFilePicker`。§3.8 L9）を走らせる。ダイアログが開くため、手動で選択・キャンセルの操作が要る |
| `PUPPET_REMO_SMOKE_FOLDER` | 未設定 | `1` のときだけフォルダーを開くテスト（`TestSmokeFolderOpener`。§4.14 F1）を走らせる。一時ディレクトリのエクスプローラーが 1 つ開く（手で閉じる） |

```powershell
$env:PUPPET_REMO_SMOKE_INPUT = "1"; $env:PUPPET_REMO_SMOKE_CLIPBOARD = "1"
go test -tags smoke -v -count=1 ./internal/platform/windows/
```

`TestSmokeInstaller`（`platform.Installer` の契約。`whoami.exe` の複製を `/S` で起動する。本物のインストーラは動かさない。§4.13）は、画面にも設定にも触れない。

`TestSmokeSecretStore`（`platform.SecretStore` の契約。資格情報マネージャーへ、実行ごとに変わる専用の名前 `puppet-remo/contract-<乱数>` で保存・上書き・削除する。終了時に消すので、本物のターゲット名 `puppet-remo/openai:puppet-remo`・`puppet-remo/typesafe:puppet-remo` には触れない。M4・#19）は、画面にも設定にも触れない。実際のターゲット名は `<名前>:puppet-remo`（[components §13.3](../components/overview.md)）。

`TestSmokeCapturer`（`Grab` と `Watch` の契約）、`TestSmokeCapturerWatchAllMonitors`（全モニターの `Watch` を同時に開く）、`TestSmokeWindowManager` は画面を読むだけで、副作用はない。`go test` は成功（`PASS`）し、`SKIP` が出た項目は上の環境変数を設定して再実行する。

## 3. 機能ごとの確認項目（手動）

契約テストが見ない、実機でしか確かめられない項目。結果は PR のコメントか Issue に「確認済み / 未確認」で残す。

### 3.1 Capturer（GDI BitBlt。FR-M01・FR-M02）

| # | 確認項目 | 期待 |
|---|---------|------|
| C1 | 単一モニターで `Monitors` と `Grab` | 1 台、`Primary`、サイズが画面の物理解像度、`Grab` の画像が同じ大きさ |
| C2 | 表示スケール 150% / 200% | `Monitors` の `Size` が**物理ピクセル**（論理解像度ではない）。`DPI` が 144 / 192（`DPIScale` 1.5 / 2.0）。スクリーンショットがぼやけていない |
| C3 | マルチモニター（左・上に副モニター） | `Index` が左から右、上から下の順に 0 から連番。副モニターの `Origin` が負。各モニターの `Grab` がそのモニターの内容だけを写す（端が隣のモニターに食い込まない） |
| C4 | モニターごとに異なるスケール（例: 100% と 150%） | モニターごとの `DPI` が違う値、`Size` はそれぞれ物理ピクセル |
| C5 | メモ帳を開いて `Grab` した画像の色 | 色が R と B で入れ替わっていない。アルファが不透明（透過した画像にならない） |
| C6 | 画面をロック（Win+L）して `Grab` | 画面が写らず `desktop_unavailable`（黒い画像を成功として返さない）。ロック解除後は復旧 |
| C7 | レイヤードウィンドウ（半透明のウィンドウ・オーバーレイ） | `CAPTUREBLT` により写る |

### 3.2 InputInjector（`SendInput`。FR-M03〜M09）

| # | 確認項目 | 期待 |
|---|---------|------|
| I1 | `MoveTo` の座標精度（縮小 → 物理の往復。[FR-M16](../requirements/functional.md)） | `CursorPos` が指定した座標と**一致**する（各モニターの四隅の画素を含む。丸めで 1 px ずれたら `SetCursorPos` で補正される）。副モニターの負の座標、150% / 200% でも同じ |
| I2 | 仮想デスクトップの外への `MoveTo` | `invalid_coordinates`。カーソルは動かない |
| I3 | `Click`（左・右・中・ダブル・トリプル） | メモ帳のテキストの行でトリプルクリックすると行全体が選択される。ダブルクリックで単語が選択される。右クリックでコンテキストメニュー |
| I4 | 修飾キーつきの `Click` | `ctrl` + クリックなどが効く。クリック後に修飾キーが押しっぱなしにならない（直後に `a` を打って `A` や Ctrl 動作にならない） |
| I5 | `Drag` | メモ帳の文字列をドラッグして選択できる。`shift` つきでも動く。終了後にボタンが押しっぱなしにならない |
| I6 | `Scroll`（上下左右）と `Wheel`（小数のノッチ） | 長い文書で 1 ノッチが 1 回のスクロール（既定で 3 行）。`dy=0.5` の連続でも端数が失われずスクロールする。横スクロールが横長の表示（Excel など）で効く |
| I7 | `Key`（`ctrl+a`、`ctrl+shift+t`、`Enter`、`F5`、矢印・Home / End・PageUp / PageDown） | キーが効く。矢印・Home / End・Delete・Insert が**テンキーではなく**専用キーとして動く（`Extended` フラグ）。`win+left` でウィンドウがスナップする。記号（`ctrl+-`、`ctrl+;` など）は現在のキーボード配列で効く（日本語配列と英語配列の両方で確認） |
| I8 | 配列にない記号を `Key` に渡す | `invalid_argument`（AltGr が要る文字など） |
| I9 | `KeyEvent` の down / up（Web UI 用） | `ShiftLeft` の down → `KeyA` の down / up → `ShiftLeft` の up で `A` が入る。`ReleaseAll` で押下中のキーが離れる |
| I10 | `Text`: 英数字、日本語（「こんにちは、世界」）、絵文字（😀。サロゲートペア）、改行を含む文字列 | メモ帳にそのまま入る。IME がオンでも変換されずに入る。改行は Enter になる。タブは Tab になる。10,000 文字でも欠けない |
| I11 | `Text` の中断（`ctx` の取り消し） | 途中で止まり、押しっぱなしのキーが残らない |
| I12 | 管理者として起動したメモ帳へ入力する（アプリは標準権限） | `list_windows` で `Elevated` が真。入力は UIPI で届かない。`service.InputGuard` が `input_blocked` で先に拒否する（platform 単体では SendInput が成功を返すことがある） |
| I13 | `Ctrl+Alt+Del` | platform は送れない（SAS）。`service.InputGuard` が拒否する（NFR-S06）。platform の `Key` に渡しても OS が受け付けないことだけ確認する |
| I14 | ロック画面・UAC のセキュアデスクトップ・RDP の切断中 | `SendInput` の失敗が `desktop_unavailable`（`input_blocked` ではない） |
| I15 | ホスト GUI を開いたまま、MCP クライアントから `list_windows`・`screenshot`、GUI の上の点へ `mouse_move`（#47、FR-M20） | `list_windows` に Nefos Remote のウィンドウが `blocked: true`・`blocked_reason: "own_window"` で出る。`screenshot` の画像には GUI が写らず（NFR-S06）、`own_windows` にその範囲（縮小座標の `rect`、`monitor`）が出る。GUI の範囲内への `mouse_move` は `input_blocked`（`own_window`）で、`detail.own_windows` の `rect` が `screenshot` の `own_windows` と一致する。2 台目のモニターと、縮小されるモニターでも同じ |

### 3.3 WindowManager（FR-M11・FR-M12）

| # | 確認項目 | 期待 |
|---|---------|------|
| WM1 | `List` の項目 | メモ帳・ブラウザなどで ID（HWND の 10 進）、タイトル、プロセス名（`notepad.exe`）、PID、矩形、`Monitor`、`Foreground` が正しい。タイトルのないウィンドウと、別の仮想デスクトップのウィンドウ（cloaked）は含まれない。前面のウィンドウが先頭付近 |
| WM2 | `Rect` | 影を含まない見た目の枠（DWM の拡張フレーム）。150% / 200% やマルチモニターで、`At` の判定と見た目が合う。最大化したウィンドウの矩形がモニターを覆う |
| WM3 | `Minimized` | 最小化したウィンドウが `Minimized` で、`At` の結果に含まれない |
| WM4 | `Elevated` | 管理者として起動したウィンドウ（管理者のメモ帳、タスクマネージャー）が真。通常のウィンドウは偽 |
| WM5 | `Own` | このアプリ（ホスト GUI）自身のウィンドウが真。ほかは偽 |
| WM6 | `Foreground` | クリックしたウィンドウが `Foreground` になる。デスクトップをクリックした直後などウィンドウがないときは `window_not_found` |
| WM7 | `At` | 重なったウィンドウでは最前面のものを返す。モニターの外は「なし」 |
| WM8 | `Focus` | 背面のウィンドウを前面にする。最小化されたウィンドウを元に戻して前面にする。別のアプリが前面でもフォーカスが移る（フォアグラウンドロックを `AttachThreadInput` で回避） |
| WM9 | `Focus` の失敗 | 存在しない ID・閉じたウィンドウの ID は `window_not_found`。管理者ウィンドウ（こちらは標準権限）は `input_blocked` |
| WM10 | 保護されたプロセス・システムのウィンドウ | `List` が失敗せず、プロセス名が空になることがある。`Elevated` は真（開けないものは入力できない扱い） |

### 3.4 Clipboard（FR-M13）

| # | 確認項目 | 期待 |
|---|---------|------|
| B1 | 往復（`WriteText` → `ReadText`） | 英数字・日本語・絵文字・改行（`\r\n`）・タブ・前後の空白・空文字列が同じ文字列で戻る。Win+V の履歴や貼り付けでも同じ内容 |
| B2 | 他のアプリが書いた内容の読み取り | メモ帳でコピーした日本語が読める |
| B3 | テキスト以外（画像）がクリップボードにあるとき | `ReadText` は空文字列（エラーにしない）。`WriteText` は画像を置き換える |
| B4 | 他のプロセスがクリップボードを開いている間（クリップボード管理ツールなど） | 約 0.5 秒まで再試行して成功する。それでも開けなければ原因つきのエラー |
| B5 | `ctx` の取り消し | 待ちの途中でも `context.Canceled` を返す |
| B6 | サイズ上限（1 MiB。NFR-S09） | platform は上限を持たない。上限は `service` / `mcp` の責務なので、ここでは確認しない |

### 3.5 UI Automation（`get_ui_tree`・`find_ui_element`・`wait_for`・`ui_action`。FR-M14・M28・M29・M31）

契約テスト（§2 の `TestSmokeUIAutomation`）は、前面にメモ帳など 3 ノード以上のウィンドウがあることを前提にする。

| # | 確認項目 | 期待 |
|---|---------|------|
| U1 | `go test -tags smoke -run TestSmokeUIAutomation -v ./internal/platform/windows/`（メモ帳を前面に） | `PASS`。`SKIP` / `FAIL` にならない |
| U2 | メモ帳・エクスプローラー・ブラウザの `Tree`（深さ 5・500 ノード） | 役割・名前・外接矩形（物理座標）が得られる。ノード数・深さの上限で打ち切られ、打ち切りが分かる |
| U3 | パスワード入力欄を含む画面（ブラウザのログインフォーム） | パスワード欄の `Value` が空（値を読まない） |
| U4 | UIA を呼んでいる最中に対象アプリが固まっている | 呼び出しがタイムアウトして戻る（`get_ui_tree` が 30 秒で打ち切られる。アプリ全体が固まらない） |
| U5 | 管理者権限のウィンドウが前面 | 失敗が `input_blocked` ではなく読み取りの失敗として返る（ツリーを返せない場合は原因つきのエラー） |
| U6 | メモ帳を前面にして `get_ui_tree`（#267） | 各ノードに `control_type`・`automation_id`・`class_name`・`patterns`（編集欄に `Value`・`Text`、メニュー項目に `Invoke` など、実際に対応するもの）が出る。`id` は `uie:<HWND>:<PID>:<RuntimeId>` の形で、`list_windows` の `id`・`pid` と HWND・PID が一致する |
| U7 | `find_ui_element`（`window_id` = メモ帳）を `control_type: "Edit"`、`name`（`match: contains`）、`automation_id` で試す | 編集欄・メニュー項目が見つかり、`id`・`rect`（縮小座標。`get_ui_tree` の同じ要素と同じ値）・`enabled`・`offscreen`・`visible`・`patterns` が実際の状態と合う。`max_results` の上限で `truncated` が立つ。`title` / `process_name` だけの指定（`window_id` なし）でも、最上位の該当ウィンドウが選ばれる |
| U8 | U7 で得た要素 ID を、メモ帳のタブを閉じる・ダイアログを閉じるなどで要素を消したあとの道具で使う（`Resolve` を使う道具ができるまでは、`go test` の契約テストの `Find and Resolve`〔`TestSmokeUIAutomation`〕で代える） | 要素が消えたあと・メモ帳を終了したあとの ID は `stale_element`。別のアプリが同じ HWND を再利用した場合も `stale_element`（別の要素に当たらない） |
| U9 | `wait_for`（ウィンドウ）: メモ帳を終了した状態で `title: "メモ帳"`・`state: "appear"`・`timeout_ms: 20000` を呼んでから、メモ帳を起動する | 起動後、待ちが終わり `matched: true`・`window`（id・タイトル・プロセス・矩形）が返る。`waited_ms` が実際の待ち時間に近い |
| U10 | `wait_for` の `disappear`: メモ帳のウィンドウを閉じる直前に呼ぶ | 閉じると `matched: true`。閉じないまま `timeout_ms` が過ぎると `timed_out: true` と、残っているウィンドウが `candidates.windows` に入る |
| U11 | `wait_for`（要素）: 名前を付けて保存のダイアログの `automation_id`（例 `FileNameControlHost`）を `appear` で待ち、Ctrl+Shift+S を押す | ダイアログが出ると `matched: true`・`elements`（id・rect・patterns）が返る。存在しない名前でタイムアウトさせると `timed_out: true` と、近い要素（`control_type` や名前の一部が合うもの）が `candidates.elements` に入る |
| U12 | `find_ui_element`・`wait_for` の検査（#266・#267） | Nefos Remote 自身のウィンドウは `window_id` 指定で `input_blocked`（`own_window`）、`title`・`process_name` では見つからない（`window_not_found`）。キルスイッチを発動すると、`wait_for` の待ちの最中でも次の確認で `kill_switch_active` になり止まる。リースを他者が持っていると `lease_held_by_other`。どちらも監査に 1 行（`tool.find_ui_element` / `tool.wait_for`）だけ残り、入力は一切起きない（カーソルもキー入力も動かない） |
| U13 | `ui_action`（#268）: メモ帳の「ファイル」メニュー（`find_ui_element` の `control_type: "MenuItem"`）を `invoke`、続けて `expand` / `collapse`。呼ぶ前にホストのカーソルを画面の端に置き、別のアプリを前面にしておく | メニューが開閉する。**カーソルの位置も前面のウィンドウも呼ぶ前と同じ**（`cursor_position`・`list_windows` の `foreground` を呼ぶ前後で比べる）。`expand` をすでに開いている要素に呼ぶと `changed: false`。メモ帳が前面でなくても動く。監査に `tool.ui_action` が 1 行（`action`・`control_type`・`automation_id`。名前は無い） |
| U14 | `ui_action` の `toggle` / `select`: 電卓・設定アプリ・ペイントなどのチェックボックス（`CheckBox`）・リスト項目（`ListItem`）・タブ（`TabItem`）・ラジオボタン | `toggle` は状態が反転し、`state: "on"`／`"off"` が実際と合う。`state: "on"` を指定してすでにオンなら `changed: false`。`select` で選択が変わり `state: "selected"`。いずれもカーソル・前面は不変。3 状態のチェックボックスがあれば、`state: "on"`／`"off"` で目的の状態に届く |
| U15 | `ui_action` の `set_value`: ① メモ帳の編集欄（Windows 11 の新しいメモ帳は RichEdit。`Value` を持たなければ `pattern_unsupported`）② 名前を付けて保存のダイアログの「ファイル名」（`ComboBox` / `Edit`）③ **WebView2（Vue の画面。Nefos Remote 自身ではなく、別の WebView2 アプリか、ブラウザの `<input>`）**の入力欄 | ②は値が入る（日本語・絵文字も。IME に影響しない）。`value: ""` で空になる。①で `pattern_unsupported` なら `detail.supported` にそのコントロールの対応パターンが並び、キー入力は起きていない。**③は Value が見えるか（`patterns` に `Value`）と、値を入れたあと画面・`v-model`（フォームの送信・バリデーション）が更新されるかを確かめて記録する**（`input` イベントが起きないことがある。起きなければ `click` + `type` で代える運用をドキュメントどおりにする）。WebView2 の木が薄いときは、アプリを `--force-renderer-accessibility` 付きで起動して比べる |
| U16 | `ui_action` の拒否: 無効なボタン（`enabled: false`）・読み取り専用の欄（`set_value`）・`Value` を持たないボタンへの `set_value`・消えた要素の ID | `element_disabled`・`element_read_only`・`pattern_unsupported`（`detail.supported`）・`stale_element`。いずれもカーソル・キー入力は起きず、アプリの状態も変わらない。応答しないアプリ（`SuspendThread` したプロセスなど）への操作は、`ui_action_failed`（`timeout`）か ctx のタイムアウトで返り、ワーカーが詰まらない |
| U17 | `ui_action` の検査: 管理者として起動したメモ帳の要素、Nefos Remote 自身のウィンドウの要素 | 昇格ウィンドウは `input_blocked`（`elevated_window`。ウィンドウ情報から。または UI Automation の拒否で `access_denied`）。自ウィンドウは `input_blocked`（`own_window`）で、操作は起きない。キルスイッチを発動すると `kill_switch_active`。他者がリースを持っていると `lease_held_by_other`。ウィンドウ指定のリース（スコープ付き）で、対象のウィンドウの外の要素は `outside_target_group`（その操作だけの拒否。リースは停止しない） |
| U18 | `ui_action` とホストの実入力の一時停止（#270。§4.18） | ホストの物理マウスを動かして一時停止中でも、`ui_action` は通る（`mouse_move` などは `input_paused`）。`audit.record_text` を有効にして `set_value` すると監査の `detail.text` に本文が入り、パスワード欄（`IsPassword`）への `set_value` は本文が入らない（`text_len` のみ） |
| U19 | `ui_action` の `scroll_into_view`（#278）: 縦にスクロールするリスト（設定アプリの一覧・エクスプローラーのファイル一覧など）で、画面外の項目（`find_ui_element` の `offscreen: true`。`patterns` に `ScrollItem`）を指定する。呼ぶ前にホストのカーソルを画面の端に置き、別のアプリを前面にしておく | 項目が見える位置へスクロールし（`get_ui_tree`・`find_ui_element` の `offscreen: false`・`visible: true`）、`changed: true`。**カーソルの位置も前面のウィンドウもキーボードフォーカスも呼ぶ前と同じ**。`ScrollItem` を持たない要素は `pattern_unsupported`（`detail.supported`）。すでに見えている項目に呼んでも成功する。監査に `tool.ui_action` が 1 行（`action: "scroll_into_view"`・`control_type`・`automation_id`。ほかの項目は無い） |
| U20 | `ui_action` の `set_range_value`（#278）: スライダー（`Slider`。設定アプリの音量・明るさ、ペイントの拡大率など）とスピナー（`Spinner`。`RangeValue` を持つもの）。`number` に ① 範囲内の整数 ② 小数 ③ `0` ④ 最小値・最大値ちょうど ⑤ 範囲の外（最大値より大きい・最小値より小さい）⑥ 読み取り専用の要素 ⑦ `NaN` / `Infinity`（MCP の JSON では送れない。`go test` の `TestUIActionValidate` で代える）を指定する。**x64 の double 引数が実際に届くか（`RangeValue.SetValue` は浮動小数点の第 2 引数）を、小数・負の数・大きな数で確かめる** | ①②③④は値が入り（画面のつまみ・表示が動き）`changed: true`。小数は、アプリが刻み幅へ丸めるならその値になる。⑤は `invalid_argument`（`detail.minimum`・`detail.maximum` が要素の範囲と合う）で、値は変わらない（丸めて入れない）。⑥は `element_read_only`。`RangeValue` を持たない要素は `pattern_unsupported`。いずれもカーソル・前面・キーボードフォーカスは不変。監査の `detail` に `number` は入らない。`audit.record_text` を有効にすると `detail.number` に数が入る（パスワード欄ではない）。**届いた値が違うとき（0 や NaN 相当になる）は XMM レジスタの渡し方の不具合として報告する** |

### 3.6 グローバルホットキー（FR-H06・FR-S02）

| # | 確認項目 | 期待 |
|---|---------|------|
| K1 | `go test -tags smoke -run TestSmokeHotkey -v ./internal/platform/windows/` | `PASS`（契約テストが登録・重複・解除を確認する） |
| K2 | アプリ起動後に既定の `Ctrl+Alt+Shift+K` を押す（§4.5） | キルスイッチが発動する |
| K3 | 他のアプリが同じキーを登録済みの状態でアプリを起動 | アプリは起動し、ログ（`%LOCALAPPDATA%\puppet-remo\logs\`）にホットキー登録の失敗が残る。ダッシュボード・トレイからは発動できる |
| K4 | 設定画面でホットキーを別のキーに変更して保存 | 新しいキーで発動し、古いキーでは発動しない。登録できないキーを保存したときは、古い登録が残る |

### 3.7 全体

| # | 確認項目 | 期待 |
|---|---------|------|
| G1 | プロセスの DPI 設定 | アプリのマニフェストで Per-Monitor DPI Aware V2 を宣言する（[アーキテクチャ](../architecture/overview.md)）。`NewCapturer` / `NewInput` / `NewWindowManager` は、未設定のときだけ `EnableDPIAwareness` で設定する。マニフェストなしの `go test` でも物理ピクセルで動く |
| G2 | `GOOS=windows go build ./...` と `go vet` | 通る（実機のビルドでも同じ） |
| G3 | `go test -race -tags smoke` | データ競合なし（`Input` の専用スレッド、`Capturer` / `WindowManager` の列挙） |

### 3.8 AppLauncher・FilePicker（`CreateProcess`・ファイル選択。FR-M19・FR-H12。M1.5）

契約テスト（§2）に `AppLauncher` / `FilePicker` を加える。`smoke` タグの `TestSmokeAppLauncher` は、害のない実行ファイル（`%SystemRoot%\System32\notepad.exe`）を起動し、確認後に **テスト自身が起動したプロセスだけを（`Launch` が返した pid で）終了する**。Windows 11 のメモ帳は起動後に別のプロセスへ引き継いで終わることがあり、その場合に残ったウィンドウは手で閉じる。`TestSmokeAppLauncherPid` は `Launch` が返した `pid` が実在することを確かめる（L7 の前半）。`TestSmokeFilePicker` は親ウィンドウなし（`NewFilePicker(nil)`）で開く。メインウィンドウを親にした動作は、ホスト GUI の結線後に §4.8 で確かめる。

| # | 確認項目 | 期待 |
|---|---------|------|
| L1 | `go test -tags smoke -run 'TestSmokeAppLauncher' -v ./internal/platform/windows/`（`TestSmokeAppLauncherArgs`・`TestSmokeAppLauncherLocation` も前方一致で走る） | `PASS`。契約テストのうち L4・L5 の環境変数が未設定のサブテスト、L10〜L19 のうち前提を満たせないサブテスト（リンクの作成権限・`subst`・8.3・L18/L19 の環境変数）だけ `SKIP`、ほかは `FAIL` にならない |
| L2 | `go test -tags smoke -run TestSmokeAppLauncherArgs -v ./internal/platform/windows/`（テストのバイナリを空白・日本語を含むパスへコピーし、空白・引用符・バックスラッシュ・日本語・`&`・`%`・`\|` などを含む引数を `Launch` して、子プロセスが受け取った引数を照合する） | `PASS`。登録どおりの引数がそのまま渡る（`CommandLineToArgvW` の規則で往復する）。シェルを経由しない（`cmd.exe` の特殊文字 `&`・`%` がシェルに解釈されない） |
| L3 | 存在しない実行ファイルを `Launch` | `LaunchError{Reason: file_missing}`。メッセージにパス・引数が入らない |
| L4 | `requireAdministrator` のマニフェストを持つ実行ファイルを `Launch`（標準権限のアプリから） | `LaunchError{Reason: elevation_required}`。UAC のダイアログが出ない |
| L5 | 実行権限の無い場所・拒否された実行ファイルを `Launch` | `LaunchError{Reason: access_denied}` |
| L6 | 作業ディレクトリを指定 / 空にして `Launch` | 指定した場所で起動する。空なら実行ファイルのあるディレクトリ。存在しない作業ディレクトリは `Inspect` が `ErrNotFound` を返す |
| L7 | 起動後のプロセスと本アプリの関係 | `Launch` が返した `pid` が実在する。本アプリを終了・キルスイッチ発動しても、起動したプロセスは終了しない。ハンドルがリークしない（`Launch` を 200 回呼んでもハンドル数が増え続けない） |
| L8 | 標準権限のまま起動する | 起動したプロセスのトークンが本アプリと同じ整合性レベル（昇格していない） |
| L9 | `FilePicker.PickExecutable`（`go test -tags smoke -run TestSmokeFilePicker -v ./internal/platform/windows/`。`PUPPET_REMO_SMOKE_PICKER=1` のときだけ走る。手動操作が要る） | `.exe` のフィルターのダイアログが開き、選択でパスが返る。キャンセルで `ok=false`。3 秒後の `ctx` の取り消し（操作しない）でダイアログが閉じ `context.DeadlineExceeded` が返る |
| L10 | `go test -tags smoke -run 'TestSmokeAppLauncherLocation/L10' -v ./internal/platform/windows/`（`TestSmokeAppLauncherLocation` は L10〜L19 をサブテストにしたもの。`-run 'TestSmokeAppLauncherLocation'` で全部走る。サブテストは前提を満たせないと理由つきで `SKIP`。リンク・`subst` は一時ディレクトリの中・未使用のドライブ文字にだけ作り、終了時にテスト自身が作ったものだけ消す）。通常のインストール先 `%SystemRoot%\System32\notepad.exe` を `Launch` | `PASS`。起動できる（場所の検査が通常のパスを誤って拒否しない）。残ったメモ帳のウィンドウは手で閉じる |
| L11 | 一時ディレクトリに置いた、名前が 8.3 に収まらない長さ・空白つきの実行ファイル（テストのバイナリのコピー）を `Launch` / `Resolve`（対照。`-run 'TestSmokeAppLauncherLocation/L11'`） | `Launch` が成功し、`Resolve` が同じパスを返す。以降の拒否の確認が「置き場所のせいではない」ことの裏付け |
| L12 | L11 のパスを全部大文字・全部小文字にして `Launch`（`-run 'TestSmokeAppLauncherLocation/L12'`） | 許可（`finalPathMatches` は大文字小文字を区別しない）。拒否されたら `finalPathMatches` を見直す |
| L13 | L11 のパスの区切りを `/` にして（`C:/Users/.../app.exe`。全小文字との組み合わせも）`Launch`（`-run 'TestSmokeAppLauncherLocation/L13'`） | 許可（`/` は `\` に正規化して比べる）。拒否されたら `finalPathMatches`・`normalizeSeparators` を見直す |
| L14 | L11 のパスを 8.3 短縮名（`GetShortPathName`）にして `Launch` / `Resolve`（`-run 'TestSmokeAppLauncherLocation/L14'`。ボリュームで 8.3 が無効なら `SKIP`） | `Launch` は `access_denied`（実体の綴りと違うので fail closed。**現行設計の想定**）。`Resolve` は長い名前の実体のパスを返す（拒否リストの照合は実体のパスで行う）。8.3 でも許可されると分かった（誤って通る）、または運用で 8.3 の登録が必要と分かった場合は `finalPathMatches` を見直す |
| L15 | ジャンクション（`mklink /J`。権限不要）経由のパスを `Launch` / `Resolve`（`-run 'TestSmokeAppLauncherLocation/L15'`） | `Launch` は `access_denied`、メッセージにパスが入らない。`Resolve` は実体のパスを返す |
| L16 | シンボリックリンク（ディレクトリ・ファイルの 2 通り）経由のパスを `Launch`（`-run 'TestSmokeAppLauncherLocation/L16'`。開発者モードか管理者でなければ作成できず `SKIP`） | どちらも `access_denied` |
| L17 | `subst` ドライブ経由のパスを `Launch` / `Resolve`（`-run 'TestSmokeAppLauncherLocation/L17'`。未使用のドライブ文字へ `subst X: <一時ディレクトリ>` し、終了時に `subst X: /d` で解除する。ログに `GetDriveType` の値が出る） | `Launch` は `access_denied`（`GetDriveType` が固定でも、実体のパスと一致しない）。`Resolve` は実体のパスを返す。終了後に `subst`（引数なし）の一覧にそのドライブが残っていない |
| L18 | ネットワークのマップドドライブ上の実行ファイルを `Launch`（`PUPPET_REMO_SMOKE_LAUNCH_MAPPED=Z:\tools\app.exe` を設定して `-run 'TestSmokeAppLauncherLocation/L18'`。共有は別マシン・NAS に用意し、`net use Z: \\nas\share` で割り当てておく。害のない実行ファイルを置く） | `access_denied`（`GetDriveType` がネットワーク）。プロセスは起動しない |
| L19 | UNC パスの実行ファイルを `Launch`（`PUPPET_REMO_SMOKE_LAUNCH_UNC=\\nas\share\app.exe` を設定して `-run 'TestSmokeAppLauncherLocation/L19'`） | `access_denied`。プロセスは起動しない |

### 3.9 Capturer.Watch（DXGI Desktop Duplication・GDI フォールバック。M2。#57。FR-W01・W09、NFR-P02・P04）

契約テストは `TestSmokeCapturer`（各モニターの最初の 1 コマの大きさ・原点・`Dirty`・`Seq`、`ctx` の取り消しで 2 つのチャネルが閉じる）と `TestSmokeCapturerWatchAllMonitors`（全モニターを同時に開く）。以下は契約テストが見ない確認項目で、**実機で確かめるまで「未確認」**。経路（DXGI か GDI か）は、`errs` に `desktop_unavailable` が流れたかどうか（流れたら GDI に切り替わっている）で分かる。

| # | 確認項目 | 期待 |
|---|---------|------|
| W1 | 単一モニターで `Watch`（10 fps）。画面を動かす（ウィンドウをドラッグ、動画を再生） | 画面が変化している間だけ `frames` に流れ、`Seq` が 1 から 1 ずつ増える。画像の大きさがモニターの物理ピクセルと同じ。色が R と B で入れ替わっておらず、アルファが不透明 |
| W2 | 画面を静止させる | `frames` に何も流れない（CPU がほぼ 0）。マウスを動かすだけでは流れない（カーソルは写さない。`Grab` と同じ） |
| W3 | マルチモニター（左・上に副モニター、モニターごとにスケールが違う） | 各 `Watch` がそのモニターの内容だけを写す。`Index` ごとの画像の大きさが `Size`（物理）と一致。DXGI で開けたモニターと GDI になったモニター（別 GPU など）が混在してもコマが来る |
| W4 | 表示スケール 150% / 200%、実行中に解像度・スケールを変える | 変更後は新しい大きさでコマが流れる（`ACCESS_LOST` から再初期化。解像度が変わった `Monitors` に合わせて出力を探し直す）。ぼやけない |
| W5 | 画面をロック（Win+L）し、UAC（セキュアデスクトップ）を出す | `errs` に `desktop_unavailable` が流れ、GDI に切り替わる（ロック中は GDI も失敗して同じエラーが 1 回だけ流れる）。解除後はコマが流れる。黒い画像を成功として流さない |
| W6 | `ctx` を取り消す | 1 秒以内に 2 つのチャネルが閉じ、キャプチャが止まる（タスクマネージャーで CPU が下がる。FR-W09・NFR-P04 の土台） |
| W7 | 10 fps で 1 時間以上 `Watch` し続ける（GPU メモリ・ハンドルのリークがない） | プロセスのメモリとハンドル数が増え続けない。`ACCESS_LOST` を繰り返し起こしても（ロック・解除を 20 回）同じ |
| W8 | 表示遅延（NFR-P02 は #59 以降の経路全体で測る） | `Watch` のコマは画面の変化から 1 フレーム間隔（100 ms）以内に届く |

### 3.10 ウィンドウ単位の撮影と入力スコープの成立性（A-2。#156。FR-L09〜L14）

**状態: 未確認（実機のゲート待ち）。** 偽 platform のテストと `GOOS=windows` のビルド・vet だけが済んでいる。ここは S1〜S3（メニューバーのメニュー・右クリックメニュー・同一プロセスの保存ダイアログが対象の表示に写り、操作が完了する）を実機で確かめる手順で、PrintWindow が成り立たないときだけ、他アプリの画素が写らないウィンドウ単位の別方式を同じ項目で測る。画面領域のコピー・モニター撮影・マスクで補う方式は採用しない。

#### 3.10.1 専用プローブ `a2probe`（最初に実行する。fixture だけを測る）

`cmd/a2probe` は、専用のテスト窓（fixture）だけを出して測る使い捨てのプローブ。製品（`cmd/puppet-remo`）には含めない。Nefos Remote・tailnet・承認・リースは使わない。製品の `ListAll`・`At`・`Foreground`・`domain.ResolveGroup`・`Capturer.GrabGroup`・`ComposeGroup` をそのまま呼ぶので、実機で初めて動かすこれらのバグも見つかる。

| 項目 | 内容 |
|---|---|
| ビルド（開発機） | `GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o a2probe.exe ./cmd/a2probe`（約 3.5 MB。cgo なし）。`sha256sum a2probe.exe` を控え、受け取ったあとで照合する |
| 実行（Windows。非昇格の PowerShell） | `.\a2probe.exe probe --out "$env:TEMP\a2probe-out-1"`（全体 120 秒で打ち切る。`--monitor N` でテスト窓を置くモニターを選ぶ。4K・混在 DPI・負の原点の確認は、モニターを変えてもう一度実行する） |
| 出す窓 | T「A2 Target」（メニューバー「ファイル」「色」・標準の `EDIT` 子コントロール）、同一プロセスの無関係な窓（Decoy・Blank・Black の 3 枚）、別プロセスの最前面・非アクティブのマゼンタ一色の窓（interferer。メニューや T に重ねる）、別プロセスが T に所有された窓（作れなければ SKIP）。保存ダイアログは `GetSaveFileNameW`（T が所有する同一プロセス）。専用の一時フォルダーの `a2probe-*.a2p` だけを書く |
| 触れるもの・触れないもの | 画面に上記の窓が出て、前面を奪う（約 1〜2 分）。**マウス・キーボードは動かさない**（グローバル入力・`SendInput`・カーソル移動なし。fixture へはウィンドウメッセージだけ）。実行中は触らない。**撮るのは READY の PID/HWND を OS の事実と照合した fixture の窓だけ**（`PrintWindow` をメモリ DC へ。画面の DC・`BitBlt`・モニター撮影は使わない）。他アプリの窓のタイトル・文書・件数は**記録しない・撮らない・出力しない**（製品の `WindowManager`（`ListAll`・`At`・`Foreground`）を使うので、メモリ上では全ウィンドウを列挙し、タイトルとプロセス名も OS から読む。出力・撮影・照合に使うのは fixture の PID/HWND の窓だけで、それ以外の情報は捨てる） |
| ネットワーク | 使わない（ソケットを開くコードなし。fixture との通信は標準入出力）。`x/sys/windows` 経由で `net` をリンクするが呼ばない |
| 出力 | `report.txt`（PASS / FAIL / INFO / SKIP の表と S1〜S3 の部分結果）、`result.json`、fixture の窓の PNG（`t-baseline`・`menu-*`・`dialog`・合成画像 `compose-*`）。他アプリは写らない |
| 終了コード | 0: FAIL なし / 1: 測定の結果 FAIL あり（成立しなかった事実。ゲートの根拠として持ち帰る）/ 2: 引数 / 3: 対話デスクトップなし（実行しない）/ 4: ツールの失敗 |
| 後片づけ | 終了時に fixture の窓をすべて閉じ、一時フォルダー（`%TEMP%\a2probe-<日時>-<乱数>`）を消す（消せなければ、標準エラーにそのパスが出る。report にはパスを書かない）。残る場合は、そのフォルダー・`a2probe.exe`・出力フォルダーだけを削除する。**保存ダイアログは `OFN_DONTADDTORECENT` で開く（「最近使った項目」にリンクを足さないはずだが、実機では未観測）。ただし OS が共通ダイアログの履歴（`ComDlg32` の `LastVisitedPidlMRU`（`a2probe.exe` と最後に開いたフォルダー）・`OpenSavePidlMRU` の `a2p`）に書くことは止められない。調べない・消さない**（消すなら別の OK を得てから） |
| 異常時 | fixture が残ったら、タスクマネージャーで `a2probe.exe` を終了する（fixture は標準入力が閉じる・150 秒で自分から終了する） |

| # | 測るもの | 合格（提案値） | 不合格・SKIP の意味 |
|---|---|---|---|
| M0 | fixture の同一性（READY の PID/HWND ↔ OS の事実） | 一致 | 一致しなければ撮影せずに中止（FAIL） |
| M1 | `ListAll` → `ResolveGroup(T)`: メニュー（`hwndMenuOwner` の鎖）・保存ダイアログ（owner 鎖）が**メンバー**、Decoy は `unrelated_same_process`、interferer は `unrelated_other_process`、別プロセスの所有窓は `related_cross_process` | 期待どおり | メニューが `related_unverifiable` なら所有関係が取れないメニューが現実にある（S1・S2 の範囲の話。#159 の `ListAll` のバグの切り分けも兼ねる） |
| M2 | クラス（`#32768`・`#32770`） | 期待どおり | 別のクラスのアプリは代表から外す根拠 |
| M3 | `PrintWindow(PW_RENDERFULLCONTENT)` が TRUE で内容あり（クライアント領域が全黒・一色・未描画でない）。オーナードローのメニューは項目の色が完全一致で写る | 内容あり | 写らないメンバーは「表示不可」で停止する対象（別方式の検討の起点） |
| M4 | interferer（マゼンタ）を (a) T の半分 (b) 開いたメニュー (c) T 全体に重ねて撮る（重なりは `At` で確認）。(b) は製品の `GrabGroup` の合成でも測る | マゼンタ 0 画素、重ねる前と 99.9% 以上一致 | 0 でなければその方式は不採用 |
| M5 | 合成の外接矩形が全メンバーを含み、合成画像上の点 → 物理座標 → `At` → メンバーが一致。製品の `GrabGroup` が全メンバー ok で probe の合成と一致 | 一致 | 影・余白・DPI の扱いを A-2 の設計に反映する |
| M6 | 描かない窓・黒い窓の検出（GPU 描画の黒画像を「写った」と誤判定しない検査器の確認） | 検出できる | 検出できなければ黒い画面を成功と誤る |
| M7 | `PrintWindow` の所要時間（連続 20 回。実測 FPS の材料） | 記録のみ | — |
| M8 | 代表アプリの下調べ（`System32\notepad.exe` とパッケージ版エイリアスの有無・ファイルの版。起動しない） | 記録のみ | Win11 のパッケージ版メモ帳なら代表の変更の相談 |
| M9 | メニュー項目の選択（投函したキー）で保存ダイアログが開く（S1 の fixture 版） | 記録のみ | 失敗しても S1 の写り・所有関係の結果は変わらない |
| M10 | 実機の前面・フォーカス先・座標が `CheckFocus`・`CheckHit` を通る | 通る | 通らなければ、スコープ付きの入力はそのメンバーへ入らない（S1〜S3 は成り立たない） |

**読み方（部分結果）:** プローブは fixture でのメッセージ駆動の結果で、**S1〜S3 の最終合格ではない**（代表アプリ・スコープ付きの実入力は別）。M3・M4 が全部合格なら PrintWindow で進める見込みが立つ。メニュー・ダイアログの M3 が一部不成立なら、そのメンバーに限って Graphics Capture のウィンドウ単位キャプチャを同じ項目（M3・M4）で測る。M4 で他アプリの画素が出た方式は採用しない。M1 に想定外の `related_unverifiable` が出る、または両方式とも不成立の場合は、完了扱いにせず止め、S1〜S3 のどれかを外す判断は悠太さん（りお経由）に相談する。

**`-tags smoke` の Go テスト**: `internal/platform/windows/smoke_group_test.go` の `TestSmokeGrabGroupFailsClosed`（`go test -tags smoke -run TestSmokeGrabGroupFailsClosed -v ./internal/platform/windows/`）は、存在しない HWND・同一性の値が揃わない参照を `GrabGroup` に渡し、すべて `gone`・画像 `nil`（画面のコピーで補わない）になることを確かめる。他のウィンドウの画素は読まず、入力・撮影・書き込みもしない。実ウィンドウの撮影（メニュー・ダイアログが写ること）は上の `a2probe`（専用 fixture）が測る。代表アプリ（メモ帳など）の撮影を `-tags smoke` に置かないのは、無関係なウィンドウの画素を読まないため。

**対象外（probe の S3 の範囲）**: probe の保存ダイアログは旧 API（`GetSaveFileNameW`）の同一プロセスのダイアログだけ。Win11 の新しいメモ帳（XAML のメニュー・`IFileSaveDialog`）は probe では測れず、実アプリの確認（§3.10.2）で見る。

**`result.json` の読み方**: `gate_final` は常に `false`（fixture だけの部分測定。S1〜S3 の最終合格ではない）。`checks` の PASS をゲートの合格として扱わない。

#### 3.10.2 実アプリ・ビューア・CUA の確認（プローブの合格後。未確認）

プローブが合格してから、スコープ付きのビューア（#157）・`run_task` の `window_id`（#158）を、代表アプリ（Win32 版メモ帳。存在・版・プロセス構成を記録する）で確認する。確認項目は各 Issue の「Windows 実機の確認手順」に従う。

#### 3.10.3 ビューアのウィンドウ選択・グループ表示・手動操作（#157。FR-W10〜W14。**未確認**）

**状態: 実機未確認（成立性ゲート待ち）。** 偽 platform（`FakeApp`・`FakeWindows`・`FakeCapturer`・`FakeInput`）の Go のテスト（`internal/app/ws_scoped_test.go` ほか）・Lit のテスト・Playwright（`static/e2e/viewer.spec.ts`）と、偽 platform のスクリーンショット（[docs/screenshots/issue-157](../screenshots/issue-157/README.md)）だけが済んでいる。S1〜S3（メニューバーのメニュー・右クリックメニュー・同一プロセスの保存ダイアログが表示に写り、**ビューア経由で**操作が完了する）は、**偽 platform の成功経路では満たしたことにならない**。前提: §3.10.1（プローブ）が合格していること。実機が使えないときは、S1〜S3 を「検証待ち」として報告する。写らず停止する場合は S1〜S3 未達として記録し、**完了にせず止めて、りおから悠太さんに直接相談する**（安全停止だけでは完了としない）。実機のスクリーンショットは個人情報を伏せて Issue に貼る。

| # | 手順 | 期待（実機の結果を Issue に貼る。**確認できるまで「完了」と書かない**） |
|---|---|---|
| V1 | 別端末のブラウザで `/viewer` を開く | 「操作するウィンドウ」に起動中のアプリが出る。自ウィンドウ・オーバーレイ・メニュー・ダイアログは出ない。管理者権限のアプリは灰色で選べない（理由つき） |
| V2 | **[S1〜S3]** メモ帳（代表アプリ。存在・版・プロセス構成を記録）を「選ぶ」。日本語入力・クリック、メニューバーのメニューを開いて項目を選ぶ、右クリックのメニューを開いて項目を選ぶ、Ctrl+S（保存ダイアログが写り、ファイル名を入力して保存まで完了。ダイアログが同一プロセスか別プロセスかを記録） | メモ帳だけが写り（他のウィンドウ・デスクトップは写らない）、メニュー・ダイアログが T の矩形の外へ出ても写って操作できる。メニュー・ダイアログの開閉で画像の大きさが変わっても、クリック位置が一致する。`halted` にならない。**写らず停止する場合は S1〜S3 未達として記録する** |
| V3 | ホスト側で別アプリを前面にする | バナー（`target_not_foreground`）が出て、ブラウザからのキーがそのアプリに入らない（Esc を含む）。別アプリをホスト側で退かしても自動では再開しない。「再開」を押すと全条件が再検証され、通れば再開する |
| V4 | メモ帳を閉じる | バナー（`target_closed`。「再開」なし）。「別のウィンドウを選ぶ」で一覧に戻り、モニター表示に戻る |
| V5 | 同じアプリの別ウィンドウ・タスクトレイのメニューを前面にする | バナー（`unrelated_same_process` / `related_unverifiable`）で止まる。画面全体は表示されない |
| V6 | 送信メニューの Alt+Tab・Win+D | スコープ中は無効 |
| V7 | キルスイッチ・リース剥奪 | 入力が止まり、押しっぱなしのキー・ボタンが解放される |
| V8 | クリップボードの読み取り（UI に取得ボタンは無い。`POST /viewer/clipboard/fetch` の直接の要求）を試みる。WebSocket の `clipboard.read`（拒否専用の型）も送る | `clipboard_out_of_scope` で拒否される（HTTP は 409。WebSocket は `error` で接続は維持。ホストのクリップボードの内容は返らない）。書き込みは通る |
| V9 | ツールバーの「モニター表示」「ウィンドウ表示（選択中の対象に戻る）」 | 「モニター表示」で画面全体が見える（権限が残る。ガードレールであって境界ではないことの確認。モニターが 1 台でも切り替えられる）。スコープ付きのリースは保たれ、「ウィンドウ表示」で対象のグループ表示に戻る（リースを失っていれば戻れず、選び直し）。グループ表示のあいだ、モニターは撮られない |
| V10 | 撮影方式で撮れないメニュー・ダイアログがあるとき（安全停止の確認。成功条件ではない） | `capture_member_unavailable` で `halted`、「対象を表示できません」。モニター配信・画面領域撮影に切り替わらない |
| V11 | 実機のスクリーンショット（一覧・対象表示・メニュー/ダイアログ表示・バナー）を Issue に貼る | — |

#### 3.10.4 `run_task` の `window_id`（#158。FR-G04・G06・G07。**未確認**）

**状態: 実機未確認（成立性ゲート待ち）。** 偽 platform（`FakeApp`・`FakeWindows`・`FakeCapturer`）と、台本つきの偽モデル・ループバックのモックの `/v1/responses` での試験だけが済んでいる。S1〜S3（メニューバー・右クリックメニュー・同一プロセスの保存ダイアログ）のエージェント版は、**偽 platform の成功では満たしたことにならない**。実 OpenAI を使うため、**悠太さんの同意（課金・利用枠）が要る**（自動テスト・CI は実 API を呼ばない。この手順を実行するときだけ実 API を使う）。前提: §3.10.1〜§3.10.3（プローブ・ビューア）が済み、エージェントが有効（同意済み）、接続方式は `openai_api_key`。ChatGPT のプラン経路（関数ツール。FR-G27）は未実装のため対象外。

| # | 手順 | 期待（実機の結果を Issue に貼る。**確認できるまで「完了」と書かない**） |
|---|---|---|
| E1 | **S1〜S3**: メモ帳（代表アプリ。存在・版・プロセス構成を記録）を対象に `run_task`（`window_id`）: 「ファイルメニューから名前を付けて保存を開き、ファイル名を入れて保存する」「右クリックメニューから『すべて選択』を選ぶ」 | メニューとダイアログを操作して**完了する**。ダイアログが別プロセスなら `failed`（`related_cross_process`）で止まり、S3 の代表アプリには使えない。メニューが採用した撮影方式で写らず `capture_member_unavailable` で `failed` になるなら S1/S2 未達として記録し、**完了にせず止めて、りおから悠太さんに直接相談する**。メモ帳以外のアプリには何も入らない |
| E2 | 電卓を対象に「1+2 を計算」 | 電卓だけを見て完了する。メモ帳には何も入らない |
| E3 | 実行中にホスト側で別アプリを前面に出す | 次のアクションで停止し `failed`（`target_not_foreground` など）。何も入っていない。再開はない（新しいタスクで取り直す） |
| E4 | 実行中に T を動かす・リサイズする | 次のアクション（key・type を含む。バッチの 2 手目以降も）が入らず `target_moved`。閉じる → `target_closed` |
| E5 | **中断**: 1 回の応答の途中でメニューが開く（またはダイアログが出る・閉じる） | 残りのアクションは実行されず、`failed` にならず、新しい画像で次のターンが続く。**モデルが中断後に計画し直す**ことと、未実行のアクションを実行済みと思い込まないことを記録する（監査 `agent.batch_yielded`。`computer_call_output` の直後の user メッセージを実 API が受理することも確認する） |
| E6 | 管理者のメモ帳・Nefos Remote 自身・`KeePass.exe`（`agent.deny_processes`）を `window_id` に指定 | タスクが開始されない（行もリースもできない） |
| E7 | 高速パスを有効にしたまま `window_id` つきの `run_task` | 高速パスは走らず（タスク詳細で `fast_steps = 0`・`handoff_reason` なし。TypeSafe へ何も送られない）、E1〜E3 が成立する。`window_id` なしでは従来どおり使われる |
| E8 | 監査・タスク画面 | 対象（プロセス名・pid・window_id）が出て、ウィンドウのタイトル・入力した文字が出ない |
| E9 | 実機のスクリーンショット（タスク詳細・監査）を、個人情報を伏せて Issue に貼る | — |

#### 3.10.5 `screenshot` の `window_id`（ウィンドウ単位の撮影。#269。FR-M26。**未確認**）

**状態: 実機未確認。** 偽 platform（`FakeApp`・`FakeWindows`・`FakeCapturer`）での試験だけが済んでいる。撮影は #156 の `Capturer.GrabGroup`（PrintWindow `PW_RENDERFULLCONTENT`）と共通なので、§3.10.1 の `a2probe`（M1〜M6）が合格している前提で行う。MCP クライアント（tailnet 上の別端末）から `screenshot` を呼ぶ。**偽 platform の成功では満たしたことにならない**。

| # | 手順 | 期待（実機の結果を Issue に貼る。**確認できるまで「完了」と書かない**） |
|---|---|---|
| W1 | メモ帳（代表アプリ。存在・版を記録）の `list_windows` の `id` を `window_id` に渡して `screenshot`。ほかのウィンドウを前面にした状態で | メモ帳だけの画像が返る（デスクトップ・ほかのウィンドウの画素がない）。**メモ帳が前面に出ない**（フォーカスが動かない。`list_windows` の `foreground` が変わらない）。`rect` が、`window_id` なしの `screenshot` と `list_windows` の `rect`（メモ帳の位置）と一致する |
| W2 | 別のウィンドウでメモ帳を半分覆い、W1 を繰り返す | 覆っているウィンドウの画素が写らない。メモ帳全体が写る |
| W3 | 返った画像の点 `(px, py)` に `rect.x`・`rect.y` を足した縮小座標を `left_click` で押す（メモ帳の中のボタン・メニューバー） | 画像で見た位置が押される（±1 px）。表示スケール 100% / 150% / 200%、モニターごとに倍率が違う構成、副モニター（原点が負）のメモ帳で繰り返し、`monitor`・`scale` と合うことを記録する |
| W4 | 画面の外へ半分はみ出させたウィンドウ・モニターをまたぐウィンドウ | `rect` がモニターの外へはみ出した座標になる（負の座標を含む）。画像は欠けずウィンドウ全体が写る |
| W5 | メモ帳の「ファイル」メニューを開いた状態で `include_owned: false` と `true` | `false` はメモ帳本体だけ。`true` はメニューが重なり（`windows` に `relation: menu`、前面が先）、`rect` が外接矩形。メニューの背後・外側の他のアプリの画素が混ざらない |
| W6 | 「名前を付けて保存」のダイアログ（同一プロセス・別プロセスの両方になりうる。プロセス構成を記録）で `include_owned: true` | 同一プロセスなら `windows` に入る。別プロセス（共通ダイアログ）なら `omitted` に `related_cross_process` が出て、画像に写らない |
| W7 | Nefos Remote 自身のウィンドウの `id`（`list_windows` で `blocked_reason: own_window`）を `window_id` に指定（`include_owned` も） | `input_blocked`（`own_window`）。画像は返らない。ホストの設定画面・API キー入力欄が写る経路がない |
| W8 | 管理者のメモ帳・最小化したメモ帳・存在しない id・`monitor` との同時指定 | 昇格は `input_blocked`（`elevated_window`）、最小化は `target_minimized`、存在しない id は `window_not_found`、`monitor` との同時指定は `invalid_argument`。いずれもモニター全体の画像へ切り替わらない |
| W9 | GPU 描画のアプリ（ブラウザー・Windows Terminal・UWP の電卓・ゲーム）に `window_id` | 内容が写るか、全面が黒い・何も描かれないかを記録する（黒は撮れたものとして返る。何も描かれなければ `capture_unavailable`）。UWP の電卓（`ApplicationFrameWindow`）は `target_unsupported` |
| W10 | 応答しないアプリ（`IsHungAppWindow` が真）・撮影が重いウィンドウ | `capture_unavailable`（3 秒で打ち切る）。呼び出しが止まらず、ほかの `screenshot` が続けて動く |
| W11 | キルスイッチ中に `window_id` つきの `screenshot` | `kill_switch_active` |
| W12 | 監査ログ（`/audit`） | `screenshot` の行に `window_id`・`include_owned` が出て、ウィンドウのタイトルが出ない（拒否・失敗も行が残る） |
| W13 | 実機のスクリーンショット（W1〜W6・W9 の画像と `rect`）を、個人情報を伏せて Issue に貼る | — |

## 4. Wails のシェルと結線（S11。実機のみ）

`task windows:build`（または Windows で `go build -tags production -ldflags "-H windowsgui" ./cmd/puppet-remo`）で作った `puppet-remo.exe` を、**tailscaled が動いていて tailnet にログイン済み**の対話デスクトップで実行する。WebView2 ランタイムが要る（インストーラが導入する）。通信相手になる tailnet 上の別端末（MCP クライアント）を 1 台用意する。

### 4.1 ウィンドウ・トレイ・単一インスタンス（FR-H01）

| # | 確認項目 | 期待 |
|---|---------|------|
| S1 | 起動 | メインウィンドウにダッシュボードが表示され、トレイにアイコンが出る。リッスン用のソケットは GUI のために開かない（`netstat -ano` に GUI 用のポートがない。開くのは tailnet IP の設定ポートだけ） |
| S2 | ウィンドウの閉じるボタン | ウィンドウが隠れるだけでプロセスは終了しない（タスクマネージャーで確認）。トレイから開き直せる |
| S3 | トレイメニュー | 「ダッシュボードを開く」「キルスイッチを発動」「終了」がある。接続要求が保留中のときだけ「接続要求を確認」が出て、押すと該当画面が開く。発動中は「キルスイッチ」の項目が押せない |
| S4 | トレイアイコンのクリック | ダッシュボードが前面に出る |
| S4a | トレイのアイコンの色（#189）: 「設定」→「個人用設定」→「色」の「Windows モード」（SystemUsesLightTheme）を「ライト」「ダーク」の順に切り替える。アプリは動かしたまま。「アプリモード」（AppsUseLightTheme）だけを切り替えても変わらないことも見る | ライト（明るいタスクバー）では黒、ダーク（暗いタスクバー）では白の矢印の輪。再起動せずに切り替わる。拡大率 100%・125%・150%・200% で輪郭がぼやけず、16・20・24・32px の絵が選ばれる。タスクバー・スタートメニュー・インストーラー・ウィンドウの左上のアプリアイコンは新しい輪＋矢印のマーク |
| S5 | トレイの「終了」 | プロセスが終わり、tailnet IP のポートが閉じ、トレイのアイコンが消える。MCP セッションが切れる |
| S6 | 2 つ目を起動 | 2 つ目は終了し、1 つ目のウィンドウが前面に出る（最小化・非表示からも復帰）。`puppet-remo.exe` のプロセスが 1 つのまま |
| S7 | 管理者として起動した 2 つ目 | 同様に単一インスタンスになる（確認結果を残す） |

### 4.2 ログオン時の自動起動（FR-S08）

| # | 確認項目 | 期待 |
|---|---------|------|
| A1 | 設定画面で自動起動を有効にして保存 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` に `puppet-remo` の値ができる。値は `"<exe のパス>" --background` |
| A2 | サインアウト → サインイン | アプリが起動し、ウィンドウは開かずトレイだけに常駐する（`--background`）。トレイから開ける |
| A3 | 設定画面で無効にして保存 | Run キーの値が消える。設定画面を開き直すと無効と表示される |
| A4 | exe を別の場所へ移した後の設定画面 | 古いパスを指す登録は「無効」と表示され、有効にし直すと上書きされる |
| A5 | アンインストール | データ（`%LOCALAPPDATA%\puppet-remo`）は残る。自動起動を有効にしたまま消すと Run キーが残るため、先に無効にする（インストーラは Run キーを触らない） |

### 4.3 WebView2 での表示（フロントエンド設計 §11）

| # | 確認項目 | 期待 |
|---|---------|------|
| WV1 | ダッシュボード・接続要求・クライアント・設定の各画面 | 表示され、操作できる。DevTools（本番ビルドでは無効）が使える開発ビルドのコンソールに **CSP 違反が出ない**。Wails が HTML にインラインのスクリプト・スタイルを注入しない。`/wails/runtime.js` が同一オリジンで読み込まれる |
| WV2 | `wails3 dev`（`task dev`） | `FRONTEND_DEVSERVER_URL` の待ち受け確認（esbuild の serve）を通過し、GUI が表示される。CSP の `'self'` が開発サーバーのオリジンで効く |
| WV3 | **GUI の自動更新（`GET /poll`）** | Wails v3.0.0 の Windows の AssetServer は応答をストリーミングしない（`responsewriter_windows.go` は本文を `Finish` まで溜める）ため、GUI は SSE（`/events`）ではなく 3 秒ごとのポーリング（`GET /poll`）で更新する。ダッシュボードを開いたまま、tailnet 側のセッション・接続要求・キルスイッチの変化が約 3 秒以内に、再読み込みなしでウィンドウ内に反映される（セッション・リース・サーバー状態・ヘッダーの状態バッジ・接続要求のバッジと一覧・キルスイッチのパネル）。接続要求のページで許可フォームに入力している間、ポーリングで入力が消えない |
| WV4 | トークンのクリップボードコピー | 発行直後の「コピー」ボタンでクリップボードにトークンが入る（WebView2 の `navigator.clipboard` が使える）。コピー後、他のアプリへ貼り付けて確認する |
| WV5 | ウィンドウのキャプチャ除外 | メイン GUI は `ContentProtectionEnabled`（`WDA_EXCLUDEFROMCAPTURE`）で、トークン発行画面を出した状態で MCP の `screenshot` を呼んでも、ウィンドウの内容が写らない。また `Own` ウィンドウとして `InputGuard` が入力を拒否する（§3.3 WM5） |
| WV6 | **監査ログ画面（`/audit`。M3・FR-AU05。未確認）**: 表示・絞り込み・詳細・ページ送り | 画面が表示され、絞り込み（日時・クライアント・種別・結果・イベント名）と「前へ／次へ」（端のページは押せないボタンになり、フォーカスが反対側に移る）が再読み込みなしで動き、戻る操作で直前の一覧に戻る（`hx-push-url`）。不正な日時は項目の下にメッセージが出る（422） |
| WV7 | **サムネイルの表示（未確認）**: 詳細の `<img src="/audit/{id}/thumbnail">` | サムネイルが読み込まれる（WebView2 のコンソールに CSP 違反が出ない。`img-src 'self'`）。サムネイルの無い行は「サムネイルはありません」と出る。件数が多い（数千件）ときも一覧が重くならない（1 ページ 50 件） |
| WV8 | **監査ログ画面は AI の入力を受けない（未確認。NFR-S06）** | 監査ログ画面を前面にした状態で MCP / Web の入力を送ると、ホスト GUI は自ウィンドウとして拒否される（`input_blocked`） |
| WV9 | **設定画面の監査ログ・更新のグループ（M3・FR-S07・FR-S09。未確認）**: 保存と検証エラーの再描画 | 「監査ログ」（サムネイル・本文の記録・保持期間・容量の上限）と「更新」（適用方法）のグループが出て、平文の注意書き（BitLocker・サムネイルの無効化）が常に見える。範囲外の保持期間（`0`・`36501`）で保存すると、その項目の下にエラーが出て入力値が残り、他の項目も残る。直して保存するとトーストが出て、再起動後も値が残る。WebView2 のコンソールに CSP 違反が出ない |

### 4.4 リモートルーターと tailnet（FR-A01〜A02、NFR-S01・A03）

| # | 確認項目 | 期待 |
|---|---------|------|
| R1 | 起動後の `netstat -ano \| findstr 8765` | tailnet の IPv4（`100.x`）・IPv6（`fd7a:`）だけで LISTENING。`127.0.0.1`・`0.0.0.0`・`::` では待ち受けない（例外: ChatGPT のサインイン中〔#49 の実装後〕だけ、本アプリが `127.0.0.1` の一時ポートでも LISTENING になる。サインインしていないとき・サインインが終わったあとは出ない。NFR-S01・S21） |
| R2 | tailnet 上の別端末から `curl http://<tailnet-ip>:8765/mcp` | 未登録なら 403（接続要求が作られ、トレイ・ダッシュボードに出る）。登録済みの端末からの `GET /viewer`・`GET /api/v1/status` は 200 |
| R3 | 接続要求を許可 → トークン発行 → MCP クライアントで接続 | `initialize` と `tools/list` が通り、ダッシュボードの「接続中セッション」に出る。切断すると消える |
| R4 | tailscaled を停止・再起動 | 待ち受けが止まり（理由がダッシュボードに出る）、再起動後 10 秒以内に復旧する |
| R5 | 設定画面でポートを変更して保存 | 新しいポートで待ち受け直し、古いポートは閉じる |
| R6 | リースのアイドル時間を設定画面で変更 | 保持中のリースにも新しい値が適用される |
| R7 | 許可済みの端末（WhoIs で解決できる接続元）から MCP / Web に接続し、ダッシュボードの「接続要求」「クライアント」を見る（#15。LocalAPI の `WhoIs`、FR-A03） | 接続元の **ユーザー（ログイン名）とデバイス名が表示**される（WhoIs が成功している証拠）。tailnet 内の未登録の端末は WhoIs が成功して `device_not_registered` になる（R2）。WhoIs 自体の失敗（`whois_failed`）は再現が難しいので、この項目では確かめない。WhoIs の結果は接続元 IP 単位で最大 10 秒キャッシュされる（NFR-S05）ため、同じ端末でログインを替えた直後は 10 秒待って確かめる |
| R8 | tailnet の IP が変わる操作（`tailscale down` → `tailscale up`、別の tailnet への切り替え）をして、ダッシュボードの待ち受けの表示と `netstat -ano \| findstr 8765` を見る（#15。IP 変化の監視 `WatchIPNBus`） | 切断中は待ち受けが止まり理由が出る。再接続後、**10 秒以内**に新しい tailnet の IPv4・IPv6 だけで LISTENING に戻る（R4 と同じ基準） |

### 4.5 キルスイッチ（FR-H06）

| # | 確認項目 | 期待 |
|---|---------|------|
| X1 | MCP クライアントで操作リースを取った状態で `Ctrl+Alt+Shift+K` | 1 秒以内にリースが解放され、MCP セッションが切断され、以降の要求が 503 `kill_switch_active`。ダッシュボードに発動中と出る |
| X2 | トレイメニューの「キルスイッチ」・ダッシュボードのボタン | 同じ結果 |
| X3 | 発動中にアプリを再起動 | 発動状態のまま起動する（解除はダッシュボードの確認操作だけ） |
| X4 | 発動中に未登録デバイスからリクエスト | 503 で、接続要求は作られない |

### 4.6 スリープ抑止（NFR-A05）

管理者権限の PowerShell（`powercfg /requests` は管理者権限が要る）を並べて使う。

| # | 確認項目 | 期待 |
|---|---------|------|
| SL1 | リースを取っていない状態で `powercfg /requests` | `DISPLAY:` と `SYSTEM:` に `puppet-remo.exe` が出ない |
| SL2 | MCP クライアントで操作リースを取り、`powercfg /requests` | `DISPLAY:` と `SYSTEM:` の両方に `puppet-remo.exe` が出る |
| SL3 | 保持中に何も操作せず、電源設定の画面オフ・スリープの時間を過ぎるまで待つ | 画面が消えず、スリープに入らない（リースのアイドル時間より長い設定で確認する） |
| SL4 | `release_control` でリースを解放し、`powercfg /requests` | `puppet-remo.exe` が `DISPLAY:` と `SYSTEM:` から消える（以降は電源設定どおりに画面オフ・スリープする） |
| SL5 | リースを取り直して `powercfg /requests` | W2 と同じように再び出る |
| SL6 | 保持中に、アイドル満了・MCP セッションの切断・キルスイッチ（`Ctrl+Alt+Shift+K`）のそれぞれでリースを失わせ、`powercfg /requests` | どれでも `puppet-remo.exe` が消える |
| SL7 | リースを保持したままアプリを終了（トレイの終了）し、`powercfg /requests` | `puppet-remo.exe` が消える（`Power.Close` が解除し、プロセスの終了でも失効する） |

### 4.7 ビルドとインストーラ

| # | 確認項目 | 期待 |
|---|---------|------|
| P1 | `task windows:build`（Linux からのクロスビルドでも可） | `bin/puppet-remo.exe`（GUI サブシステム）ができる。エクスプローラーのプロパティにバージョン情報があり、マニフェストが Per-Monitor DPI Aware V2 |
| P2 | `task package`（`makensis` が必要） | `bin/puppet-remo-amd64-installer.exe` ができる（ファイル名は旧名のまま）。インストール → スタートメニューに「Nefos Remote」のショートカット → 起動できる。ウィンドウのタイトル・トレイのツールチップが「Nefos Remote」。「アプリと機能」の名前が「Nefos Remote」。WebView2 ランタイムが無い環境で導入される。署名はしない（初回に SmartScreen の警告が出る。NFR-O07） |
| P3 | **旧名の版からの更新（#188。未確認）**: 旧名（`puppet-remo`。v0.1.3 やナイトリー）の版を入れ、設定・許可リスト・クライアントのトークン・監査ログを作ってから、新しいインストーラーを同じスコープ（既定はユーザー単位。HKCU とユーザーのスタートメニュー。`INSTALL_SCOPE=machine` の全ユーザー版も、旧版と新版を同じスコープにして確かめる）で `/S` なしと `/S` の両方で重ねて実行する | 同じフォルダー（`%LOCALAPPDATA%\Programs\puppet-remo` または `%ProgramFiles%\ousiassllc\puppet-remo`）に上書きされ、二重にインストールされない。「アプリと機能」の項目が 1 つで、名前が「Nefos Remote」になる（レジストリのキー `ousiassllcpuppet-remo` は同じ）。スタートメニューに「Nefos Remote」だけがあり、旧名「puppet-remo」のショートカットは残らない（全ユーザー版では、新しいインストーラーの `Delete "$SMPROGRAMS\puppet-remo.lnk"` が同じ shell context〔all-users〕で旧ショートカットを消せること）。`%LOCALAPPDATA%\puppet-remo\` の設定・許可リスト・トークン・監査ログがそのまま使える。ログオン時の自動起動（Run キーの `puppet-remo`）が有効のままなら、再起動後も起動する。アプリの更新機能（サイドバーの「更新」→ 適用）からの更新でも同じになる。手で重ねるときは、アプリがトレイに常駐したままだと exe がロックされて上書きに失敗しないか（失敗するなら、トレイの「終了」のあとに実行する手順を README に書く）も見る |
| P4 | 新しい名前のインストールのあと、アンインストールする | 「アプリと機能」の項目・スタートメニューのショートカット（新旧どちらの名前も）・インストール先が消え、`%LOCALAPPDATA%\puppet-remo\` のデータは残る |

### 4.8 起動許可アプリ（`launch_app`・ホスト GUI。M1.5。FR-M18・M19・H12）

ホスト GUI の `/apps` で `notepad.exe` などを登録し、tailnet 上の別端末の MCP クライアントから呼ぶ。**これらは未確認**（実機での確認は #15 様式の別 Issue で行う）。

| # | 確認項目 | 期待 |
|---|---------|------|
| A1 | ホスト GUI のサイドバーから「起動許可アプリ」を開く | 一覧が空で表示され、`cmd.exe`・`powershell.exe` の登録は任意コードの実行を許す旨の注意が常に見える |
| A2 | 「参照…」でファイル選択ダイアログを開き、`notepad.exe` を選ぶ（ダイアログを 1 分以上開いたままにしても確認する） | 入力欄に選んだパスが入り、手で編集できる。ダイアログが Wails のメインウィンドウを親にしたモーダルで開く（`WailsHost.MainWindowHandle` の結線。ダイアログの表示中はメインウィンドウを操作できず、前面に出たままになる）。ダイアログを開いている間も WebView が応答待ちのままタイムアウトしない。キャンセルでは入力欄が変わらない（204） |
| A3 | 表示名 `メモ帳`・パス・引数なしで保存 | 一覧に行が追加される。同じ表示名（大文字小文字違いを含む）・存在しないパス・相対パス・UNC パス・`.exe` 以外・`..` を含むパスは、項目別のエラーで入力値が残る（422） |
| A4 | MCP クライアントから `list_launchable_apps` | `{ "mode": "allowlist", "apps": [ { "id", "label": "メモ帳" } ] }` だけ（既定の方式は `allowlist`）。パス・引数は出ない |
| A5 | `launch_app { app_id }`（リース未保持） | リースを暗黙に取得し、メモ帳が標準権限で起動して `{ ok, app_id, pid, window, reused_existing_window }` が返る。Windows 10 のメモ帳など新しいウィンドウが開くときは `window.pid` が `pid` と一致し `reused_existing_window: false`。`window` は起動したメモ帳のウィンドウで、前面に出ている（前面に別のアプリ〔Grok Bot など〕があっても、そのウィンドウは返らない。#85） |
| A5b | メモ帳（Windows 11。タブ式）を、書きかけのタブを開いたまま起動する（#46。判定は起動前後のウィンドウ一覧の差。#55） | 新しいウィンドウが開かず既存のウィンドウが前に出るだけなら、`reused_existing_window: true` で **`window` は付かない**（前面にある既存のウィンドウ・別のアプリのウィンドウを返さない。#85。v0.1.1 では前面の Grok Bot が返った）。入力の前に `screenshot` / `list_windows` で確かめられる。新しいタブで打つには AI が「＋」を押す必要がある |
| A5c | メモ帳（Windows 11）を、書きかけのタブがない状態（または新しいウィンドウで開く設定）で起動する（#55） | 返った `pid` が別（起動したプロセスがすぐ終了して別の `pid` の新しいウィンドウを開く）でも、起動の前に無かった新しいウィンドウがあるので `reused_existing_window: false`。`window` はその新しいメモ帳のウィンドウ（`process_name` が `notepad.exe`）で前面に出ている。新しいウィンドウが見つからないときは `window` が付かず、前面の別のアプリのウィンドウは返らない（#85） |
| A6 | 未登録の `app_id`、引数（`args`）、方式が `allowlist` のまま `path` を渡す。`app_id` と `path` の両方、どちらも無し | 未登録は `app_not_found`。`args` は引数検査（スキーマ違反。`isError` のツール結果で、`code` は付かない）で拒否される。`allowlist` での `path`・同時指定・どちらも無しは `invalid_argument`。いずれも何も起動しない |
| A7 | 別のセッションがリースを保持している状態で `launch_app` | `lease_held_by_other`。起動しない |
| A8 | キルスイッチ発動中に `launch_app` / `list_launchable_apps` | `kill_switch_active`（HTTP 503）。解除後は起動できる。キルスイッチは起動済みのメモ帳を終了しない |
| A9 | 登録した実行ファイルを削除・移動してから `launch_app` | `launch_failed`（`reason: file_missing`）。メッセージにパスが出ない。GUI の一覧の行は残る |
| A10 | `/apps` で行を編集（実行ファイルを別のものに）・削除してから、同じ `app_id` で `launch_app` | 編集後は新しい実行ファイルが起動し `id` は変わらない。削除後は `app_not_found` |
| A11 | 監査（DB の `audit_logs`。閲覧 UI は M3） | `tool.launch_app`（`ok` / `denied` / `error`）、`tool.list_launchable_apps`、`settings.launchable_app.create` / `.update` / `.delete`（`actor_type = host`）が追記される。`launch_app` の記録にパス・引数・作業ディレクトリが無く、登録系にも引数・作業ディレクトリが無い（引数の件数だけ） |
| A12 | 起動したメモ帳（本アプリの子プロセスではあるがジョブに入れていない）を残したまま、本アプリを終了する | メモ帳は終了しない |

> ホワイトリスト方式（既定）の確認は A1〜A12。ブラックリスト方式（起動の方式の切り替え・拒否リスト・`path` での起動）は §4.16。

### 4.9 監査のサムネイルの置き場（`thumbs\`。M3・FR-AU02・AU04。NFR-S11）

`repository.ThumbStore`（`%LOCALAPPDATA%\puppet-remo\thumbs\`）の確認。ACL は OS が決めるため、CI（Linux）では確認できない。**これは未確認**（サムネイルを保存する #71 のあとで、実機の確認を別 Issue にまとめる）。

| # | 確認項目 | 期待 |
|---|---------|------|
| T1 | サムネイルを保存したあと、エクスプローラーの「プロパティ → セキュリティ」か `icacls %LOCALAPPDATA%\puppet-remo\thumbs` で `thumbs\` のアクセス権を見る | 現在のユーザー・SYSTEM・Administrators だけが読める（親の `%LOCALAPPDATA%\puppet-remo` の ACL を継承）。`Everyone`・`Users` に読み取りが付いていない（NFR-S11） |
| T2 | `thumbs\` の下の `.jpg` を `icacls` で見る | 親から継承した ACL のまま。別のユーザーのアカウントで開けない |
| T3 | `thumbs\` の下にディレクトリのジャンクション（`mklink /J`）か、外のファイルへのシンボリックリンクを作ってから、そのパスの `rel_path` を持つサムネイルを `/audit/{id}/thumbnail` で開く | `ErrInvalidArgument` 相当で拒否され（404 や 400 の画面）、外のファイルは読まれない。孤児の掃除（再起動）でリンク自体が消え、リンク先のファイルは残る |
| T4 | 保存中（`Save` の途中）にアプリを強制終了してから起動する | `thumbs\` に `.tmp-` で始まるファイルが残っていても、1 分を過ぎたあとの起動で孤児として消える |

### 4.10 監査のサムネイルの内容（M3・FR-AU02・NFR-S06）

`service.NewThumbnail`（縮小・JPEG 化）と、`Control` の撮る操作・モニターの選択・Web 入力の 1 秒 1 枚の制限・非同期は、Linux の CI が偽の `Capturer` と偽の時計で検査する。実機でしか確かめられない、**撮った画面の内容**の確認。**これは未確認**。`result = ok` で画面を変える操作（MCP: クリック・ドラッグ・`scroll`・`key`・`type`・`focus_window`・`launch_app`。Web: ボタン・ホイール・キー・文字入力）の直後に撮り、カーソルの移動だけ・クリップボード・拒否・失敗では撮らない。

| # | 確認項目 | 期待 |
|---|---------|------|
| S1 | 操作系ツールか Web 入力の直後の監査のサムネイル（`thumbs\` の `.jpg`）を開く | 操作後の実際の画面が、長辺 320 px・JPEG で写っている |
| S2 | マルチモニター・DPI（100% / 150% / 200%）の混在で、各モニターのサムネイルを開く | 縦横比が保たれ、長辺が 320 px。ずれ・切れがない |
| S3 | ホスト GUI・承認ダイアログ・オーバーレイを表示した状態で操作し、サムネイルを開く | 自ウィンドウが写っていない（`WDA_EXCLUDEFROMCAPTURE`。NFR-S06） |
| S4 | `thumbs\` に JPEG が `YYYY\MM\DD\<ULID>.jpg` で保存され、保持期間・容量（`audit.thumbs_max_bytes`）を超えると古い順に消える（#70 と合わせて） | 消えた行のログ行は残り、詳細はサムネイル無しで開く |
| S5 | Web の `/viewer` で連続して入力する（キーを素早く 10 回押す、ホイールを回し続けるなど） | 監査のサムネイルは 1 秒に 1 枚まで（全ビューアを通して）。間引かれた入力のログ行はサムネイル無しで残る。入力の応答が遅くならない |
| S6 | マルチモニターで、`left_click`（`monitor` を指定・座標を指定）と `key`・`type`・`launch_app` を実行し、サムネイルを開く | `monitor` を指定した操作・座標を含むモニターで撮れている。`key`・`type`・`launch_app`・Web 入力はプライマリ。`mouse_move` だけではサムネイルが付かない |
| S7 | 設定の「サムネイルを保存する」を切って操作する | 以後の操作でサムネイルが付かない（`Grab` もしない） |

### 4.11 承認ダイアログ（専用の Wails ウィンドウ。M3・#68。FR-H05・L07、NFR-S06・P06）

`app.WailsHost.Windows().OpenApproval`（`wails_windows.go`）が作るウィンドウの確認。実 Wails・WebView2・`WDA_EXCLUDEFROMCAPTURE` が要るため CI（Linux）では確認できない。CI は偽の `Windows`（`FakeWindows`）で「`approval` → `OpenApproval`」「失効・解決・シャットダウンで閉じる」を確かめている。**これは未確認**。準備: 承認モードが「常時承認」のクライアント（MCP と Web を有効）を登録し、`screenshot` ツールと Web の `/viewer` を使える状態にする。

| # | 確認項目 | 期待 |
|---|---------|------|
| P1 | MCP の `acquire_control`（または入力系のツール）を呼ぶ | リース取得要求から 1 秒以内（NFR-P06）に、画面中央に「操作権の取得を許可しますか？」のウィンドウが最前面に開く。クライアント名・種別（MCP）・「操作権（リース）の取得」・残り時間（60 から減る）・「許可」「拒否」が出る。トレイのメニューに項目は増えない。ダッシュボードのリースは「承認待ち: <クライアント名>（MCP）」になる |
| P2 | 「許可」を押す | ウィンドウが閉じ、`acquire_control` が `held` で成功する。「許可」を連打しても 2 回目は 410 になるだけで、結果は変わらない |
| P3 | 「拒否」を押す | ウィンドウが閉じ、MCP が `approval_denied`（403）のツールエラー。リースは `idle` |
| P4 | 何も押さずに 60 秒放置する | ウィンドウが自動で閉じ、MCP が `approval_timeout`（408）のツールエラー。ダッシュボードのリースは空きに戻る |
| P5 | ウィンドウの「×」で、許可も拒否もせずに閉じる | 承認待ちは続き（ダッシュボードは「承認待ち」のまま）、60 秒で `approval_timeout`。ウィンドウは開き直さない（M3 の実装の判断。docs に定めが無いため、結果が勝手に通らない動き） |
| P6 | ダイアログを開いたまま、`screenshot` ツールを呼ぶ。Web の `/viewer` も開いておく | **ダイアログが画面にも Web のライブ画面にも写らない**（`ContentProtectionEnabled` = `WDA_EXCLUDEFROMCAPTURE`。NFR-S06）。`screenshot` の `own_windows` にダイアログの範囲が入る |
| P7 | ダイアログの「許可」ボタンの座標に MCP の `left_click`、Web の `input.mouse`（`down` / `up`）を送る | どちらも `input_blocked`（`detail.reason` = `own_window`）で拒否される。AI は承認ダイアログを押せない（ダイアログ自体の座標は `own_windows` で分かるが、操作はできない） |
| P8 | フルスクリーンのアプリ（動画・ゲームなど）の前面で P1 を行う | ダイアログが他のアプリ（フルスクリーンを含む）の前面に出る。キーボードフォーカスの扱い（ホスト所有者が Tab / Enter / マウスで操作できること）を記録する |
| P9 | 承認待ちのままキルスイッチを発動、またはアプリを終了する | ダイアログが閉じる（キルスイッチは承認待ちを取り下げ、MCP は `kill_switch_active`。終了ではシャットダウンで閉じる） |
| P10 | 承認モードを 3 通りで試す: 「常時承認」（P1〜P4）、「初回のみ承認」（初回はダイアログ → 許可後はダイアログなしで取得。クライアントの「承認を取り消す」またはモード変更のあとはまたダイアログ）、「自動許可」（ダイアログなしで取得） | 各モードのとおりに動く。接続要求の許可フォーム・クライアントのカードで選択・変更でき、`first_time` の承認済みの日時が出て、取り消せる |
| P11 | Web の `/viewer` から「操作権を取得」を押す（承認が要るクライアント） | ホストの承認を待つあいだ、応答は返らない（最大 60 秒。承認待ちを即座に返す窓口は未決。API 仕様 §7.5）。別のビューア・ダッシュボードには「承認待ち」が出る。許可で 200 のリースパネル、拒否・タイムアウトでエラーのインラインアラート（`approval_denied` / `approval_timeout`。`#alert-root`） |
| P12 | 承認が要るクライアントを 2 つ用意し、1 つ目のダイアログを開いたまま、2 つ目のクライアントでリース取得を要求する（2 つ目のダイアログは開かない）。1 つ目を「許可」または「拒否」する | 1 つ目のダイアログが閉じ、続けて 2 つ目のダイアログが開く（到着順。同時に 2 つは開かない）。2 つ目の残り時間は 2 つ目の要求から数えて減る（待っていた分も含む）。1 つ目の「×」で閉じたときは、1 つ目が 60 秒で拒否になってから 2 つ目が開く |

### 4.13 更新（署名検証・ダウングレード拒否・適用。M3・#74。FR-H09・S09、NFR-S10・O02）

`service.Updater`・`platform/windows.Installer`（`ShellExecute` で NSIS を `/S` 起動）・GUI の `/update` の確認。署名の検証・版の比較・適用の可否は CI の自動テスト（偽の GitHub・テスト専用の鍵）で済んでいる。ここは実際の GitHub・実際の NSIS・UAC・アプリの終了と再起動の確認（**CI では確認できない**）。確かめていない項目は PR に「未確認」と書く。

**準備**: オーナーの作業（[`release.md`](release.md)「オーナーの作業」: 鍵の生成・公開鍵の置き換え・Secret の登録・リポジトリの公開）が済んでいること。旧版と新版を用意する（ナイトリーを 2 本出す。例: `develop` へ push を 2 回、日付が変わるか、2 本目を別の日に出す。同じ日の 2 本目は「新しくない」ので更新にならない）。旧版は**公開鍵入りのビルド**をインストールしておく。署名の検証の失敗を試すときは、Release のインストーラ・`.minisig` を手元で差し替えた**テスト用のリポジトリ**を使うか、`UpdateOptions` を使うビルドで偽の GitHub を向ける（本番の Release を書き換えない）。

`TestSmokeInstaller`（`go test -tags smoke -run TestSmokeInstaller ./internal/platform/windows/`）は、`whoami.exe` の複製を `/S` つきで起動して `platform.Installer` の契約だけを確かめる（本物のインストーラは動かさない）。

| # | 確認項目 | 期待 |
|---|---------|------|
| U1 | 旧版を起動して、サイドバーの「更新」を開く | 現在の版・チャネル（正式版 / ナイトリー）・適用方法が出る。起動の 1 分後の確認のあと「最後の確認」に時刻が入る（運用ログに失敗がない）。`%LOCALAPPDATA%\puppet-remo\` の設定 `update.last_checked_at` が更新される |
| U2 | 新版のナイトリーを公開して「今すぐ確認」（または 6 時間後の自動確認を待つ） | 「新しい版」と「署名を確認済み」が出て、トーストが 1 度出る。「更新する」が出る。監査ログ（`/audit`、種別「更新」）に `update.detected` が入る |
| U3 | 「更新する」→ 確認モーダルで「更新する」 | UAC の確認が出る（インストール先が Program Files のとき）。許可すると、インストーラがサイレントで動き、アプリが終了して、**新しい版が自動で起動する**（トレイに戻る）。「更新」の画面の現在の版が新版になる。監査に `update.apply_started` |
| U4 | U3 の UAC の確認を「いいえ」で取り消す | インラインアラートに「インストーラを起動できませんでした」が出て、アプリは動き続け、旧版のまま。監査に `update.apply_failed`（`error_code = start_failed`）。もう一度「更新する」を押せる |
| U5 | **署名の検証の失敗（改ざん）**: Release のインストーラの 1 バイトを書き換えた Release（`.minisig` はそのまま）で「今すぐ確認」 | 「署名の検証に失敗しました」がパネルに出て「更新する」は出ず、「新しい版 … は、署名を確認できないため適用できません。」のインラインアラートが `#alert-root` に出る（トーストは出ない）。インストーラは動かない。監査に `update.verify_failed`（`error_code = signature_invalid`）。`%TEMP%` に `puppet-remo-update-*` が残らない |
| U6 | **署名が別の鍵**: 別の鍵で署名した `.minisig` に差し替えた Release | U5 と同じ（`signature_invalid`） |
| U7 | **署名が無い**: `.minisig` を添付していない Release（署名の Secret を外してナイトリーを出す） | 「署名ファイルがありません」と出て、適用できない（`signature_missing`） |
| U8 | **版の付け替え**: 旧版の署名済みのインストーラ・`.minisig` を、新しい版のタグ・ファイル名で添付した Release | 「署名が、この版・ファイルのものではありません」と出て、適用できない（`version_mismatch`） |
| U9 | **ダウングレード**: 現行より古い版しか無い状態（例: ナイトリーを使っていて、最新の Release がそれより古い）で「今すぐ確認」 | 「新しい版はありません」。更新の画面に新版は出ない。監査に `update.downgrade_rejected`（同じ状態の繰り返しでは増えない）。同じ版（日付が同じナイトリー）も新版にならない |
| U10 | **リース・接続中は適用しない**: 新版を検出した状態で、MCP クライアントを接続する（またはリースを取得する）→「更新する」 | 409。インラインアラートに「接続中のクライアントがいます」「操作権（リース）を保持しているクライアントがいます」などの理由が出る。インストーラは動かない |
| U11 | **`auto_idle`**: 設定の「更新の適用方法」を「アイドル時に自動で適用する」にして保存 → U10 の状態で新版を検出 → クライアントを切断する | 接続中は適用されず、切断してから 30 秒以内に自動で適用される（UAC の確認が出る。監査は `actor_type = system` の `update.apply_started`）。リースの承認待ちの間も適用されない |
| U12 | **署名鍵が未設定**: 公開鍵が入っていないビルド（`updater_pubkey.pub` を空にするか、`#` で始まるコメント行だけにしてビルドする。リポジトリの既定のビルドは鍵が入っているので、この項目は手で作ったビルドで確かめる） | 確認はできるが、「署名鍵が未設定のため、新しい版があっても適用できません」と出て、「更新する」が出ない。監査に `update.verify_failed`（`key_unset`） |
| U13 | **非公開のリポジトリ**: リポジトリが private のまま「今すぐ確認」 | 「最新の版を取得できませんでした（… 非公開の可能性があります）」と出る。アプリは止まらない。運用ログ（`%LOCALAPPDATA%\puppet-remo\logs\`）に `update check failed`（`code=http_404` など）が残り、URL・トークンは出ない |
| U14 | **オフライン**: ネットワークを切って「今すぐ確認」 | 「GitHub に接続できませんでした」。アプリは動き続け、ネットワークが戻れば次の確認（6 時間後か「今すぐ確認」）で直る |
| U15 | **更新の途中の失敗**: インストーラの実行中（アプリ終了後）にインストーラのプロセスを強制終了する、またはディスクを満杯にする | インストール済みの旧版が壊れない（NSIS の動作。旧版の exe が残り、起動できる）。壊れた場合は PR に書く |
| U16 | **チャネルの切り替え**: 設定の「更新のチャネル」を「ナイトリー」にして保存 →「今すぐ確認」。正式版へ戻して再確認 | ナイトリーのとき、最新のナイトリー（または新しい正式版）が出る。正式版へ戻すと、ナイトリーの結果は消え、「更新する」を出さない。ナイトリーを使っている状態で、より古い正式版は新版にならない |
| U17 | 一時ファイルの掃除 | 新版を検出したままアプリを終了すると、`%TEMP%\puppet-remo-update-*` が消える。適用後の次の起動でも古いものが消える |

### 4.12 操作中オーバーレイ（モニターの縁の枠と札だけのクリック透過ウィンドウ。M3・#69・#86。FR-H07、NFR-S06）

`app.WailsHost.Windows().ShowOverlay` / `HideOverlay`（`wails_overlay_windows.go`）が作るウィンドウ（モニターごとに縁の細い枠 4 本と上端中央の札の Win32 ネイティブウィンドウ。真ん中のウィンドウは作らない。v0.1.1 の WebView2 の全面ウィンドウは、実機で透明が効かず全モニターが真っ白になった。#86）と、`platform/windows.WindowManager` の `Overlay` 判定（`GetWindowLongPtr(GWL_EXSTYLE)`）の確認。実 Windows の `WS_EX_TRANSPARENT | WS_EX_LAYERED | WS_EX_NOACTIVATE`・`WDA_EXCLUDEFROMCAPTURE` が要るため CI（Linux）では確認できない。CI は枠・札の配置の計算（`overlay_layout.go`。枠が真ん中にかからない・重ならない・DPI で太さが変わる・札の文言の切り詰め）を単体テストで確かめている（描画の見た目の例: `docs/screenshots/issue-86/`。レイアウトの計算結果を描いた図で、Windows 実機の撮影ではない）。CI は偽の `Windows`（`FakeWindows`）で「リースの `held` → `ShowOverlay`（全モニター）、保持者の変更でラベル更新、解放・キルスイッチ・シャットダウンで `HideOverlay`」と、InputGuard の「オーバーレイ上の入力は下の実ウィンドウで判定する」を確かめている。**これは未確認**。準備: 2 枚以上のモニター（表示スケールが異なる構成を含む。100% と 150% / 200% の混在、副モニターが左や上にある負座標の配置）。承認モードを「自動許可」にした MCP クライアントと、Web の `/viewer` を使える状態にする。メモ帳を各モニターに 1 つずつ開いておく。

| # | 確認項目 | 期待 |
|---|---------|------|
| O1 | MCP の `acquire_control` でリースを取る（#86。v0.1.1 では全モニターが真っ白になった） | 1 秒以内に**全モニター**の縁に細い枠（4 本。100% で 4 px 前後、拡大率に比例）と、上端中央に「操作中: <クライアント名>（MCP）」の札（`--surface` の地に `--ink` の文字。枠は外側が `--ink`・内側が `--bone` の 2 重線。frontend.md §8.7）が出る。**モニターの中身は白くならず、取得する前と同じ見た目のまま**（枠と札のほかは 1 px も変わらない。壁紙・メモ帳・ブラウザがそのまま見える）。枠は各モニターの端にちょうど沿う（混在 DPI でも欠け・はみ出し・隙間がない）。タスクバー・Alt+Tab にオーバーレイは出ない |
| O2 | オーバーレイの表示中に、枠・札の上でクリック・ドラッグ・ホイール・右クリックを手動で行う | **すべて下のウィンドウへ通る**（枠の下にあるメモ帳の文字が選べる、ウィンドウの縁を掴める）。オーバーレイは入力を受けず、前面ウィンドウ（キーボードフォーカス）も変わらない |
| O3 | オーバーレイの表示中に、`screenshot` ツールと Web の `/viewer` のライブ画面を見る | **オーバーレイが写らない**（`ContentProtectionEnabled` = `WDA_EXCLUDEFROMCAPTURE`）。画面の元の内容だけが見える。`screenshot` の `own_windows` にもオーバーレイの範囲は入らない（避ける場所ではないため） |
| O4 | オーバーレイの表示中に、メモ帳の上へ MCP の `left_click`・`type`、Web の `input.mouse`・`input.text` を送る | **拒否されず**メモ帳に届く（オーバーレイは `own_window` の対象ではない）。`list_windows` にオーバーレイは出ない（タイトルなし）。メモ帳の `blocked` は `false` |
| O5 | オーバーレイの表示中に（リースが `held`）、ホスト GUI（ダッシュボード）を開いて、そのボタン（キルスイッチなど。押しても実害の無いもの）の座標に MCP の `left_click`、Web の `input.mouse`（`down` / `up`）を送る | **`input_blocked`（`detail.reason` = `own_window`）で拒否される**。全モニターを覆うオーバーレイがホスト GUI の上にあっても、ホスト GUI が入力の判定から漏れない（`WindowManager.At` がオーバーレイを飛ばして下の実ウィンドウを返す）。ホスト GUI を前面にして `key` / `type` を送っても同様 |
| O6 | 承認が要るクライアントでリース取得を要求し、承認ダイアログが開いている間（`pending_approval`）にオーバーレイが出ていないことを確認する。「許可」を押す | 承認待ちの間はオーバーレイが無い。許可でダイアログが閉じ、リースが `held` になった時点でオーバーレイが出る。ダイアログが閉じる間際にオーバーレイと重なっても、ダイアログへの入力は `own_window` で拒否される |
| O7 | 前面がオーバーレイになっていないこと: オーバーレイの表示中に、キー入力（`key` / `type`）を送る | 前面のメモ帳に届く（フォーカスがオーバーレイに移っていない。`GetForegroundWindow` がオーバーレイにならない） |
| O8 | 保持者を替える（`release_control` のあと、Web の `/viewer` でリースを取る） | 札が「操作中: <名前>（Web）」に変わる。解放した瞬間に枠が消え、取得で再び出る |
| O9 | 解放（`release_control`）、アイドルタイムアウト（`lease.idle_timeout_sec` を短くして放置）、強制剥奪（ダッシュボード）、キルスイッチ、MCP の切断、アプリの終了 | いずれもオーバーレイが消える。承認待ち（`pending_approval`）の間は出ない |
| O10 | オーバーレイの表示中に、モニターを抜き差しする・解像度や表示スケールを変える | 出ている最中は追従しない（枠がずれてよい）。次にリースを取り直したとき（`held` へ）に、新しい構成で全モニターに合う。クラッシュ・ハングしない |
| O11 | クライアント名に長い文字列（100 文字以上）と HTML の記号（`<script>` など）を付けたクライアントで O1 を行う | 札は 80 文字で `…` に切り詰められ、記号は文字としてそのまま出る（HTML として解釈されない）。札が画面を覆わない |
| O12 | オーバーレイの表示中に、枠の上でマウスを動かす（#86） | カーソル・ホバーの見た目は枠の下のウィンドウのまま（枠がマウスを受けない）。枠の上でホバーしたウィンドウのボタンが強調される |

### 4.14 ログフォルダーを開く（ホスト GUI の `/logs`。#54。FR-H13）

`platform/windows.FolderOpener`（`ShellExecute` の `open`。シェル・コマンドラインを経由しない）と、ログ画面の「ログフォルダーを開く」ボタン（`POST /logs/open-folder`）の確認。開く場所がログフォルダー（`%LOCALAPPDATA%\puppet-remo\logs\`）に固定され、リクエストで変えられないこと・失敗の文言にパスが出ないことは CI の自動テスト（偽の `FolderOpener`）で済んでいる。ここは実際のエクスプローラーの起動の確認（**CI では確認できない**。**未確認**）。契約テスト `TestSmokeFolderOpener`（一時ディレクトリを開く）は `PUPPET_REMO_SMOKE_FOLDER=1` のときだけ走る。

| # | 確認項目 | 期待 |
|---|---------|------|
| F1 | `$env:PUPPET_REMO_SMOKE_FOLDER = "1"; go test -tags smoke -run TestSmokeFolderOpener -v ./internal/platform/windows/` | `PASS`。一時ディレクトリのエクスプローラーが 1 つ開く（手で閉じる）。存在しないパス・相対パス・NUL 入りのパスは開かずに拒否される |
| F2 | ホスト GUI の「ログ」画面（`/logs`）で「ログフォルダーを開く」を押す | エクスプローラーが `%LOCALAPPDATA%\puppet-remo\logs\` を開く（`puppet-remo.log` が見える）。画面に「ログフォルダーを開きました。」のトーストが出る。ボタンは応答が返るまで無効になり、画面は差し替わらない（絞り込み・ページ位置が変わらない） |
| F3 | エクスプローラーが既に開いている状態・別のウィンドウが前面にある状態でもう一度押す | エクスプローラーのウィンドウ（既存のウィンドウの再利用でもよい）が前面に出る（開けないままにならない）。何度押しても開く場所は同じ |
| F4 | ログフォルダーを削除（または名前を変更）してから押す | エクスプローラーは開かず、「ログフォルダーが見つかりません。」のエラーのインラインアラート。フォルダーは作られない。パス・OS のメッセージは画面に出ない（運用ログには出る場合があるが、パスは含まない） |
| F5 | ログフォルダーの場所（`LOCALAPPDATA`）に空白・日本語を含むユーザー名のプロファイルで F2 を行う | 同じようにそのフォルダーが開く（文字化け・別の場所を開くことがない） |

### 4.15 ログ画面の読み出しとローテーション（#53。FR-H13、NFR-O01）

ログ画面の読み出し（`openLogFile`）は、Windows では `FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE` で開く（Go の `os.Open` は `FILE_SHARE_DELETE` を付けない。標準ライブラリ `syscall_windows.go` を読んで確認した）。これにより、読んでいる間に `lumberjack` がローテーション（名前の付け替え）しても共有違反にならない設計だが、**Windows 実機では確認していない（未確認）**。Linux の CI のテストは、Linux では元から成り立つため回帰を検出できない。

| # | 確認項目 | 期待 |
|---|---------|------|
| F6 | `go test -run 'TestOpenLogFileDoesNotBlockRenameOrDelete\|TestRotateSucceedsWhileTheLogScreenHasTheFileOpen' -v ./internal/app/` を Windows で実行する（読み出しのために開いたまま、`lumberjack.Logger.Rotate()` と名前の付け替え・削除を行う） | `PASS`。開いたままでも `Rotate()` が共有違反で失敗せず、ローテーションのあとの書き込みも続く |

### 4.16 ブラックリスト方式（起動の方式の切り替え・拒否リスト・`path` での起動。M1.5。#88。FR-M18・M19・H12、NFR-S20）

ホスト GUI の `/apps` で起動の方式を `denylist` に切り替え、拒否リストを登録して、tailnet 上の別端末の MCP クライアントから `launch_app { path }` を呼ぶ。実機でしか確かめられない部分（`platform.AppLauncher.Resolve` の `GetDriveType`・`GetFinalPathNameByHandle`、シンボリックリンク・ジャンクション・8.3 短縮名の解決）が中心。**これらは未確認**（実機での確認は所有者が行う。まだ実行していない）。CI は偽の `AppLauncher` で、方式の読み取り・拒否リストの照合・`app_denied`・監査・GUI の経路を検査している。

準備（ホストの PowerShell / `cmd`。使い捨ての環境で行う）:

- ホワイトリスト方式で A1〜A12 を終え、`メモ帳`（`C:\Windows\System32\notepad.exe`）が許可リストにある状態から始める。
- テスト用のフォルダーと実行ファイルを作る: `mkdir "C:\SmokeDeny"`、`copy C:\Windows\System32\notepad.exe "C:\SmokeDeny\Tool Long Name.exe"`（長い名前。以下「テスト exe」）。8.3 短縮名は `dir /x C:\` と `dir /x C:\SmokeDeny` で確かめる（例: `C:\SMOKED~1\TOOLLO~1.EXE`。短縮名の生成が無効なボリュームでは D9 を飛ばす）。
- 名前を変えたコピー: `copy C:\Windows\System32\notepad.exe "C:\SmokeDeny\renamed-np.exe"`。
- リンク（管理者または開発者モードで）: `mklink "C:\SmokeDeny\link.exe" "C:\SmokeDeny\Tool Long Name.exe"`、`mklink /J "C:\SmokeJunction" "C:\SmokeDeny"`。

| # | 確認項目 | 期待 |
|---|---------|------|
| D1 | 更新後（既存の端末）の最初の起動で、`/apps` を開き、MCP の `list_launchable_apps` を呼ぶ。DB の `settings` に `launch.mode` の行があるか見る | 「起動の方式」のパネルが `ホワイトリスト方式（既定）` を示す。`list_launchable_apps` は `mode: "allowlist"`。`launch.mode` の行は無い（マイグレーション v5 は行を書かない）。`launch_app { path }` は `invalid_argument` で何も起動しない |
| D2 | `/apps` の「起動の方式」で `ブラックリスト方式に切り替える…` を押す | 確認モーダルが開き、拒否リストに載せたアプリ以外はリモートの AI がパスを指定して何でも起動できること（`cmd.exe`・`powershell.exe` などのインタープリタも載せない限り起動できること）、引数・作業ディレクトリは渡せないことの注意が見える。キャンセルでは方式が変わらない。確定すると方式が `ブラックリスト方式` に変わり、「起動の方式」のパネルの表示と「拒否リスト」の欄が切り替わる（拒否リストはブラックリスト方式でだけ効く旨が見える） |
| D3 | D2 の直後の監査（DB の `audit_logs`。閲覧 UI は M3） | `settings.launch_mode.update`（`kind = settings`・`actor_type = host`・`detail` は `from: allowlist`・`to: denylist`）が 1 件追記される。確認モーダルをキャンセルしたときは追記されない |
| D4 | 「拒否リスト」の欄で、入力 `notepad.exe`（名前）と、`C:\SmokeDeny\Tool Long Name.exe`（パス）をそれぞれ追加する。続けて `NOTEPAD.EXE`、`C:/SmokeDeny/Tool Long Name.exe`（区切りと大文字小文字違い）、`C:\Windows\System32\`（`.exe` で終わらない）、空欄、`\\localhost\C$\x.exe` を追加する | 2 件が一覧に載り、種別の表示が `実行ファイル名` と `パス` になる（パスは存在するファイルなら実体のパスで保存）。2 件目以降の重複（大文字小文字・区切りを無視して同じ値）・`.exe` 以外・空欄は項目別のエラー（422）で入力値が残る。監査に `settings.launch_denylist.create`（`actor_type = host`・`detail` は `id`・`kind`・`value`）が 2 件追記される |
| D5 | MCP クライアントから `list_launchable_apps` | `{ "mode": "denylist", "apps": [ { "id", "label": "メモ帳" } ] }` だけ。拒否リストの内容（`notepad.exe`・`C:\SmokeDeny\...`）・パス・引数は出ない |
| D6 | `launch_app { path: "C:\\Windows\\System32\\mspaint.exe" }`（拒否リストに無い実行ファイル。リース未保持。パスの区切りは `/` でも通る） | リースを暗黙に取得し、ペイント（または `mspaint.exe` が無ければ別の無害な `.exe`）が標準権限で起動して `{ ok, pid, window?, reused_existing_window }` が返る（`app_id` は付かない）。引数なし・作業ディレクトリは実行ファイルのあるフォルダー。起動後にペイントを閉じる |
| D7 | `launch_app { path: "C:\\Windows\\System32\\notepad.exe" }`（名前 `notepad.exe` に当たる）と、`C:\Windows\notepad.exe`（存在する場合。別フォルダーの同名） | どちらも `app_denied`（HTTP 403。MCP は同じコードのツールエラー）。メッセージは「所有者が、このアプリの起動を許していない」旨で、パス・拒否リストの内容を含まない。メモ帳のプロセスが増えない（`tasklist`） |
| D8 | `launch_app { path: "C:\\SmokeDeny\\Tool Long Name.exe" }`（パスの項目に当たる）と、大文字小文字違い `c:\\smokedeny\\TOOL LONG NAME.EXE` | どちらも `app_denied`。プロセスは起動しない |
| D9 | 8.3 短縮名（D の準備の `dir /x` で調べたもの。例: `C:\\SMOKED~1\\TOOLLO~1.EXE`）で `launch_app { path }` | `app_denied`（実体のパスに解決してから照合する）。起動しない |
| D10 | シンボリックリンク（`C:\\SmokeDeny\\link.exe`）と、ディレクトリジャンクション経由（`C:\\SmokeJunction\\Tool Long Name.exe`）で `launch_app { path }` | どちらも `app_denied`（リンク・ジャンクションを解決した実体のパスで照合する）。起動しない |
| D10b | `.exe` 名のシンボリックリンクの先が `.bat`（`mklink C:\\SmokeDeny\\link-bat.exe C:\\SmokeDeny\\x.bat`）のとき `launch_app { path: "C:\\SmokeDeny\\link-bat.exe" }` | 起動しない。`launch_failed`（`reason = access_denied`）。実体が `.exe` でないものは、拒否リストに載っていなくても起動しない（CreateProcess が `cmd.exe` 経由で実行して拒否リストをすり抜けるのを防ぐ） |
| D11 | 名前を変えたコピー（ハードリンクを含む）`launch_app { path: "C:\\SmokeDeny\\renamed-np.exe" }` | **既知の残存リスク**: 名前を変えたコピーは検出できない（`name` の項目は実体のファイル名と要求の綴りのファイル名だけ、`path` の項目は実体のパスだけを比べる）ため、**起動する**（メモ帳が 1 つ増える）。起動後に閉じる。この挙動が仕様（NFR-S20 の残存リスク）で、不具合として扱わない |
| D12 | 固定ディスク以外のパスで `launch_app { path }`: ネットワークドライブをマップした `Z:\\...\\x.exe`、USB メモリなどのリムーバブルドライブ `E:\\x.exe`（用意できるものだけ。どちらも `.exe` を置いておく） | どちらも `launch_failed`（`reason: access_denied`）。起動しない。メッセージにパスが出ない |
| D13 | 存在しない `C:\\SmokeDeny\\nope.exe` | `launch_failed`（`reason: file_missing`）。メッセージにパスが出ない |
| D14 | 形の不正: 相対パス `notepad.exe`、UNC `\\\\localhost\\C$\\Windows\\System32\\notepad.exe`、`..` を含む `C:\\Windows\\..\\Windows\\System32\\notepad.exe`、`.exe` 以外 `C:\\Windows\\System32\\drivers\\etc\\hosts`、使えない文字 `C:\\Smoke*.exe` | すべて `invalid_argument`。何も起動しない |
| D15 | `launch_app { app_id: "<メモ帳の id>", path: "..." }`（同時指定）と `launch_app {}`（どちらも無し） | どちらも `invalid_argument`。何も起動しない |
| D16 | 許可リストのアプリを `app_id` で起動する（拒否が優先）: 名前 `notepad.exe` が拒否リストにある状態で `launch_app { app_id: "<メモ帳の id>" }`。続けて `/apps` の拒否リストから `notepad.exe` の行を編集（`mspaint.exe` に変更）してから同じ `app_id` を呼ぶ。最後に `mspaint.exe` の行を削除（確認モーダルを経る） | 編集前は `app_denied`（登録済みでも拒否リストが勝つ）。編集後（`notepad.exe` が拒否リストから外れる）は起動して `{ ok, app_id, pid, ... }`（`app_id` が付く。A5 と同じ）。監査に `settings.launch_denylist.update`（`detail` に `before_kind`・`before_value`）と `.delete` が追記される。以降の D7 の再実行は、`notepad.exe` を拒否リストへ戻してから行う |
| D17 | 監査（DB の `audit_logs`）: D6〜D16 の行を見る | 起動に進んだ呼び出しは `tool.launch_app.attempt`（起動の前に同期で書かれる）と `tool.launch_app` の 2 行があり、`detail` に `path`（呼び出し側が渡した綴り）・`launch_mode: "denylist"`（`app_id` で起動したときは `app_id`・`label` も）がある。`app_denied` は `result = denied`・`error_code = app_denied`、`invalid_argument` も `denied`（試行の行は無く、結果の行だけ。形の検査を通らない `path` は `detail` に残らない）。`launch_failed` は `error`。引数・作業ディレクトリ・拒否リストの内容はどの行にも無い |
| D18 | `/apps` の `ホワイトリスト方式に戻す` を押す（確認モーダルは出ない）。続けて MCP で `list_launchable_apps`、`launch_app { path: "C:\\Windows\\System32\\mspaint.exe" }`、`launch_app { app_id: "<メモ帳の id>" }` | 方式が `ホワイトリスト方式（既定）` に戻り、監査に `settings.launch_mode.update`（`from: denylist`・`to: allowlist`）が追記される。`mode: "allowlist"`。`path` は `invalid_argument`（`denied`）で起動しない。`app_id` のメモ帳は起動する（拒否リストは使われない。拒否リストの行は残る） |
| D19 | 方式を `denylist` にしたまま本アプリを再起動し（トレイの終了と再起動）、`/apps` と `list_launchable_apps` を見る。さらにキルスイッチ発動中の `launch_app { path }` を呼ぶ | 再起動後も `denylist`（`settings` の `launch.mode` が永続）。キルスイッチ中は `kill_switch_active`（HTTP 503）で起動しない。確認のあとホワイトリスト方式に戻す |
| D20 | `/apps` の見た目の確認（スクリーンショットを残す）: 「起動の方式」のパネル（ホワイトリスト方式・ブラックリスト方式の両方）、確認モーダル、「拒否リスト」の欄（項目の種別の表示・追加フォーム・編集・削除の確認・上限 200 の注意・ブラックリスト方式でだけ効く旨・`cmd.exe` / `powershell.exe` などのインタープリタの注意） | 文言が欠けず、レイアウトが崩れない（WebView2 の表示。§4.3 と同じ観点）。長い値の行がパネルの外へ溢れない。画像は Issue #88 に添付する |
| D21 | 後始末 | 起動したペイント・メモ帳（`renamed-np.exe` など）をすべて閉じる（`tasklist` で残りが無い）。`rmdir C:\SmokeJunction`、`del C:\SmokeDeny\link.exe`、`rmdir /s /q C:\SmokeDeny`。`/apps` の拒否リストのテスト用の行を削除し、方式をホワイトリスト方式に戻す |

### 4.18 ホストの実入力による一時停止（#270。FR-M30。未確認）

ホスト GUI の設定画面の「ホストの操作との取り合い」（既定: 有効・5 秒）。tailnet 上の別端末の MCP クライアントで `mouse_move` などを繰り返し送りながら、ホストの実機の物理マウス・キーボードを操作する。低レベルフック（`WH_MOUSE_LL` / `WH_KEYBOARD_LL`）の injected フラグの扱いは実機でしか確かめられない。

| # | 確認項目 | 期待 |
|---|---------|------|
| H1 | 既定の設定（有効・5 秒）で、MCP クライアントから 1 秒おきに `mouse_move` を送り続け、ホストの**物理マウス**を動かす | 動かした直後から `mouse_move` が `input_paused`（`detail.resumes_at`・`retry_after_ms` 付き）で断られ、カーソルは物理マウスの動きだけに従う。`get_control_status` が `paused: true`・`paused_reason: host_input` |
| H2 | H1 のあと、マウスから手を離して 5 秒待つ | 自動で再開し、`mouse_move` が通る。`get_control_status` が `paused: false`。操作を続けている間は再開しない（最後の操作から 5 秒） |
| H3 | **物理キーボード**のキーを 1 つ押す | H1 と同じく停止し、`key` / `type` も断られる。H2 と同様に再開する |
| H4 | MCP の `mouse_move`・`left_click`・`type`・`key`・`scroll`（Web ビューアの操作・`run_task` も）を、ホストが何も触れていないときに送る | **停止しない**（自分の `SendInput` はフックの injected フラグと `dwExtraInfo` の印で実入力から外れる）。`mouse_move` の位置補正（`SetCursorPos`。`dwExtraInfo` の印を付けられないので、補正する位置を短い間だけ記録し、フックが injected フラグ無しで同じ位置の `WM_MOUSEMOVE` を受けたとき 1 回だけ無視する）でも停止しない。解像度・拡大率の違う複数モニターでも `mouse_move` を何度か送り、1 画素の補正が起きても停止しないことを見る。**停止する場合は、injected フラグの扱いまたは補正の記録の不備として報告する** |
| H5 | 停止中に `screenshot`・`cursor_position`・`list_windows`・`get_ui_tree`・`clipboard_write` を呼ぶ | すべて通る（読み取りとクリップボードの書き込みは止めない） |
| H6 | Web ビューアでマウスボタンを押したまま（`input.mouse` の down）、ホストの物理マウスを動かす | 停止に入った時点で押下中のボタンが離され（ReleaseAll）、ボタンが押しっぱなしにならない。以後のビューアの入力は `error`（`input_paused`）で断られ、インラインアラートが出る |
| H7 | 停止中にキルスイッチ（`Ctrl+Alt+Shift+K`） | 通常どおり 1 秒以内に発動する（停止とは独立）。ホットキーの押下で停止しても無害 |
| H8 | 設定画面で一時停止を無効にして保存し、物理マウスを動かしながら `mouse_move` を送る | 停止しない。停止中に無効にすると、すぐ再開する。有効に戻して保存すると H1 の動作に戻る。待ち時間を 10 に変えて H2 を繰り返すと、再開が 10 秒後になる |
| H9 | 別のソフト（AutoHotkey など）が `SendInput` で入力を注入しているとき | 実入力に数えず、停止しない |
| H10 | 監査ログ（DB の `audit_logs`） | H1 で `input.host_paused`（`detail` は `source: mouse`）、H2 で `input.host_resumed`（`reason: idle`、`paused_ms`）が 1 件ずつ。停止中に断られた入力は `tool.mouse_move` の `result = denied`・`error_code = input_paused`。押したキーや入力した文字は記録されない |
### 4.19 ファイル転送（`put_file` / `get_file` / `list_files` / `delete_file`。#264。FR-M27・FR-S24）

実装（`internal/platform/localfs`）は OS を問わない標準ライブラリのコードで、Linux では本物のシンボリックリンクでテスト済み。Windows 固有の部分（`FILE_ATTRIBUTE_REPARSE_POINT` の判定・`FILE_FLAG_OPEN_REPARSE_POINT` でのリンクを開かない open）は実機でしか確かめられないので、次を NTFS で確認する。自動の確認（ジャンクションの作成まで行う）: `go test -v -count=1 -run 'Junction|Symlink' ./internal/platform/localfs/`（シンボリックリンクは管理者または開発者モードが要る。作れなければ飛ばす）。

準備（使い捨ての環境）: tailnet 上の別端末の MCP クライアントを用意する。置き場所は既定の `%LOCALAPPDATA%\PuppetRemo\inbox`（なければ作られる）。外側の試験用ファイル `mkdir C:\SmokeFiles` と `echo secret > C:\SmokeFiles\secret.txt`。

| # | 確認項目 | 期待 |
|---|---------|------|
| F1 | `put_file`（`logs/a.txt`、本文 `hello` の base64）→ `get_file` → `list_files` → `delete_file` | 置き場所の下に `logs\a.txt` ができる。`get_file` の本文が一致し、`size` = 5、`sha256` が `hello` の SHA-256 と一致する。`list_files` に出て、`delete_file` で消える |
| F2 | 700 KiB 超のファイルを `offset` で分けて `put_file` し、`get_file` を `offset` で分けて取る | 最後の `size`・`sha256` がホスト上のファイル（`Get-FileHash`）と一致。`offset` を間違えると `conflict` |
| F3 | 置き場所の下に、外へのシンボリックリンク（`mklink "%LOCALAPPDATA%\PuppetRemo\inbox\sym.txt" C:\SmokeFiles\secret.txt`）とジャンクション（`mklink /J "%LOCALAPPDATA%\PuppetRemo\inbox\junc" C:\SmokeFiles`）を作る。`get_file` に `sym.txt`・`junc/secret.txt`、`put_file` に `junc/new.txt`、`delete_file` に `junc/secret.txt`・`sym.txt` | すべて `invalid_argument`。`C:\SmokeFiles` に新しいファイルができず、`secret.txt` は変わらない。`list_files` にリンクが出ない |
| F4 | OneDrive・クラウドのプレースホルダーなど、リパースポイント属性のあるファイルを置き場所に置いて `get_file` | `invalid_argument`（属性があるものは拒否する。通常のファイルは影響を受けない） |
| F5 | `..\x`・`C:\Windows\win.ini`・`\\host\share\x`・`\\?\C:\x`・`a.txt:s`・`CON`・`NUL.txt`・`a.` を `put_file` / `get_file` に渡す | すべて `invalid_argument`。置き場所の外には何もできない |
| F6 | 設定画面の「ファイル転送」で 1 ファイルの上限を 10 バイト・全体を 15 バイトにして保存し、11 バイトと 6 バイトを `put_file` | 11 バイトは `file_too_large`、（10 バイトのファイルがあるとき）6 バイトの追加は `file_store_full`。何も書かれない。保存は監査（`settings.update`）に残る |
| F7 | 設定画面で置き場所を別のフォルダ（例 `D:\QA`）に変えて `put_file` | そのフォルダに置かれる。UNC（`\\host\share`）・相対パス・ドライブの直下（`D:\`）は保存できず、アプリのデータフォルダ（`%LOCALAPPDATA%\puppet-remo`）と重ねるとファイル転送が `invalid_argument` になる |
| F8 | リースを別のクライアントが保持している間に 4 つのツールを呼ぶ。キルスイッチを発動して呼ぶ | `lease_held_by_other` / `kill_switch_active`。ファイルは変わらない |
| F9 | 監査ログ（`/audit`）を見る | `tool.put_file` などに相対パス・大きさ・SHA-256・結果が残り、ファイルの中身は残らない |

### 4.20 コマンド実行（`run_command` / `list_commands`。#265。FR-M32・FR-S25。未確認）

実装（`internal/platform/localexec`）の起動・タイムアウト・出力の上限は OS を問わない標準ライブラリのコードで、Linux ではテストバイナリ自身を再実行して実プロセスでテスト済み（シェルを通さない引数の受け渡し・子孫プロセスごとの終了・上限の切り詰め・環境変数の絞り込み）。Windows 固有の部分（ジョブオブジェクトによる子孫ごとの終了・`CREATE_NO_WINDOW`・`msiexec` など実在の OS ツールの実行）は実機で確かめる。**実機の確認は未確認**。

準備（使い捨ての環境）: [docs/operations/command-allowlist.example.json](command-allowlist.example.json) を `%LOCALAPPDATA%\puppet-remo\commands.json` にコピーし、実在するパスに直して、使う項目の `enabled` を `true` にする。設定画面の「コマンド実行」はまだオフのまま。tailnet 上の別端末の MCP クライアントを用意する。

| # | 確認項目 | 期待 |
|---|---------|------|
| X1 | 設定画面の「コマンド実行」がオフ（既定）のまま `list_commands`・`run_command` を呼ぶ | どちらも `command_disabled`。操作リースは取得されない（ダッシュボードの保持者が空のまま・承認ダイアログが出ない）。監査ログに `denied` の `tool.run_command` が残る |
| X2 | 設定画面でオンにして保存し、`list_commands` | `enabled` の項目だけが名前の昇順で出る。実行ファイルのパス・固定の引数は出ない。設定の変更が監査（`settings.update`）に残る |
| X3 | `run_command`（`process-list`）、`process-find`（`image`: `explorer.exe`）、`listening-ports` | `exit_code` 0 と、`tasklist` / `netstat` の出力。日本語環境でも `stdout_encoding` が分かり、`binary` のときは `stdout_base64` を CP932 などで復号すると元の出力になる |
| X4 | `http-check`（`host`: `localhost`、`port`: ホストの MCP のポート）と、閉じたポート | `stdout` に HTTP ステータス（接続できなければ `000`）。`curl.exe` が無い環境では `command_start_failed` |
| X5 | `process-find` の `image` に `a & calc`・`$(x)`・`| more`・`-h`・空文字、`ping-host` の `host` に `-f`・`/?` を渡す。`args` に項目が定義していないキー、`name` と一緒に `command`・`shell` を渡す | すべて `invalid_argument`（`command` などは入力スキーマの拒否）。電卓などは起動しない。監査ログに残る |
| X6 | 許可リストに無い名前、`enabled` が `false` の項目 | `command_not_found` |
| X7 | 許可リストに、`.bat` の実行ファイル・`cmd.exe` で `string` の差し込み・相対パス・UNC のパスの項目を 1 つ足して `list_commands` | `command_allowlist_invalid`（全項目が使えない）。運用ログに項目名と理由が出て、パスは MCP に返らない。直すと再起動なしで使える |
| X8 | 許可リストのファイル（または `commands.json` のコピー）をファイル転送の置き場所（`%LOCALAPPDATA%\PuppetRemo\inbox`）の中に移し、設定画面でそのパスを指定して呼ぶ。実行ファイルを置き場所の中にした項目も試す | `command_allowlist_invalid`（リモートが書き換えられる場所は使えない） |
| X9 | 長く動く項目（例: `ping -n 100` 相当の項目、`timeout_sec` を 3 にする）を呼ぶ | 約 3 秒で `timed_out: true`・`exit_code: -1`。タスクマネージャーで、起こしたプロセスと子孫（子プロセスを持つ項目なら子も）が残っていない |
| X10 | 大量に出力する項目（`max_output_bytes` を 1000 にして `netstat -ano`）を呼ぶ | `stdout` が 1000 バイト以内で `stdout_truncated: true`。`exit_code` は本来の値 |
| X11 | `put_file` で `.msi` を置き、`install-msi`（`file`: `builds/app.msi`）。`..\x.msi`・`C:\x.msi`・`\\host\s\x.msi`・`a.bat`・無いファイル・置き場所の中のシンボリックリンクを渡す | 最初は `msiexec` が静かにインストールし、`exit_code` 0（再起動が要るときは 3010）。残りは `invalid_argument` / `file_not_found` で、インストールされない |
| X12 | `install-msi` の実行中に画面を見る | UAC・インストーラーの画面が出ることがある（実行ファイルがホストの画面に UI を出す。ホストの実入力による一時停止の対象外）。UAC のセキュアデスクトップが出ると進まず、タイムアウトで終わる |
| X13 | 実行中にキルスイッチを発動する | `kill_switch_active` で返り、起こしたプロセスが終了する。解除するまで `run_command` は `kill_switch_active` |
| X14 | リースを別のクライアントが保持している間に `run_command`。ウィンドウを選んだ操作権（`acquire_control` にウィンドウを指定）で `run_command` | `lease_held_by_other` / `input_blocked`（`command_out_of_scope`）。何も起動しない |
| X15 | 監査ログ（`/audit`）を見る | `tool.run_command` に項目名・引数の値・終了コード・`timed_out`・出力の大きさ・切り詰め・所要時間が残る。stdout / stderr の中身と実行ファイルのパスは残らない |
| X16 | 子プロセス（孫）を作って眠る使い捨ての実行ファイル（自作のヘルパー。インタープリタの `cmd.exe` などは許可リストに入れない）を許可リストに入れ、`timeout_sec` を 3 にして呼ぶ。続けて、同じ項目を呼んで実行中にキルスイッチを発動する（#279）。**この手順は退行の確認**（止めた状態からの起動が壊れていない・ジョブ経由で子孫まで終了する）で、起動と同時に孫が作られる競合そのものは人手では再現できない | どちらも、起こしたプロセスと孫が、タスクマネージャー・`tasklist` に残っていない（プロセスは止めた状態（`CREATE_SUSPENDED`）で起こし、ジョブへ入れてから動かすので、起動直後の子もジョブに入る設計）。呼び出しは約 3 秒で `timed_out: true`、キルスイッチでは `kill_switch_active`（実行中の `Run` が `CancelAll` で終わる経路）。X1〜X15 が変わらず通る（止めた状態からの起動が、出力の取得・終了コード・作業フォルダ・環境変数に影響しない）。**実機では未確認** |

### 4.21 ハイコントラスト（forced-colors）での画面の見え方（#282。#280 の実機確認を移した。未確認）

Chromium の `forcedColors: 'active'` のエミュレーション（Linux・Playwright）では、主ボタン・ナビの現在地・ロゴが見えることを確かめた（`docs/screenshots/issue-282/`）。**Windows 実機のハイコントラストテーマでは確かめていない。** エミュレーションは OS のテーマの色の割り当てを再現しないので、ここは実機で確かめる。

準備: ホスト GUI（WebView2）を起動し、設定 → アクセシビリティ → コントラスト テーマで、黒地のテーマ（例:「夜空」「水」）と白地のテーマ（例:「デザート」「白地」）を 1 つずつ有効にする（切り替えは Left Alt + Left Shift + PrtScn でも可）。各テーマで次を見て、画面を撮る。見つからないときは無理に探さず、見えない項目を記録する。

| # | 確認項目 | 期待（見るべき値） |
|---|---------|------|
| F1 | 監査ログ（`/audit`）の「絞り込む」（主ボタン）と「条件をクリア」 | 主ボタンはテーマの `ButtonText` 色の塗りで、中の字は `ButtonFace` 色（塗りと字の色が違い、字が読める）。輪郭は 1px。リンクの「条件をクリア」と見分けがつく |
| F2 | クライアントの詳細の「トークンを発行」（主）と「失効」（副） | 主は塗り、副は輪郭だけで、塗りで見分けられる |
| F3 | 左のナビ（デスクトップ幅）で、今開いているページの項目 | `Highlight` 色の地に `HighlightText` 色の字。他の項目は地なし。ナビの別項目に移ると印も移る |
| F4 | 狭い幅（ウィンドウを 640px 未満）でメニューを開き、現在地の項目 | F3 と同じ |
| F5 | ヘッダーのロゴ（広い幅: 「Nefos Remote」のロックアップ。360px 未満: シンボルだけ） | ロゴの周りに四角い灰色の板が無く、リングと矢印と文字がテーマの文字色（`CanvasText`）で見える |
| F6 | 状態チップ（ok・denied・error）と、F7 以外のバッジ | 変更していない。アイコンと輪郭で区別でき、文字が読める |
| F7 | ナビの「接続要求」の件数バッジ（#285。接続要求を 1 件以上ためる。通常の行と、`/requests` を開いた現在地の行の両方） | 件数の数字が 1px の輪郭の丸で囲まれる（通常の行は `CanvasText` 色、現在地の行は `HighlightText` 色）。丸の塗りが消えて数字だけになっていない。Chromium のエミュレーションでは確かめた（実機は未確認） |

結果は、OS 版・WebView2 の版・テーマ名と一緒に、#282 のコメントに残す（スクショは黒地・白地の 2 種類）。



### 4.22 ライブ操作（声・文字・印・停止・確認。#313。FR-LV01〜LV12。**未確認**）

ホスト GUI の `/live`（Wails の WebView2）と、tailnet の別端末のブラウザの `/live`。**実際の OpenAI の Realtime API・Responses API を使う**ため、ホストに OpenAI API キーを登録し（`puppet-remo/openai`。ChatGPT のプランの接続は Realtime を提供しない）、エージェントを有効化・同意し、`live.voice.consent_at`（声の同意）を記録した使い捨ての環境で行う。CI のテストはすべてモックで、ここの項目は**どれも確認していない**（確認するまで仕様に「できる」と書かない。[非機能要件「ライブ操作: 未確認」](../requirements/non-functional.md)）。単一モニターと、2 枚以上のモニター（左や上に副モニターを置いて座標が負になる配置を含む。表示スケールが異なる組み合わせを含む）で行う。前面にはメモ帳など害のないアプリを置く。

| # | 確認項目 | 期待（見るべき値） |
|---|---------|------|
| LV1 | ホスト GUI の `/live` の声のカードで、声の同意のチェックを入れて開始ボタンを押す（初回） | WebView2 がマイクの許可を求める（または許可済み）。許可すると `GET /live/voice/:id` の `state` が `listening` になる。拒否したときは短い理由（許可されなかった）が出て、サーバーのセッションが閉じる（`live.voice_stop`）。Windows の「設定 → プライバシー → マイク」で無効にしたときも同じ理由が出る |
| LV2 | LV1 のあと、日本語で「メモ帳を開いて、こんにちはと入力して」と話す | 話している間にカードの途中の文字が増える。6 文字以上になった時点でタスクが始まり（`/live/panel` に実行中の状態）、確定した発話が「届けた指示」に出る。メモ帳が開き、文字が入る（`act`）。**遅れ・文字の正確さを記録する**（仕様に数値は書かない） |
| LV3 | 実行中に「やっぱり『さようなら』にして」と話す（ステア） | 確定した発話がタスクに足される。モデルの次の呼び出しの前に履歴へ足され、操作が新しい指示に沿う。バッチの途中で話したときは、残りの操作が実行されない（`not_executed` / `owner_spoke`） |
| LV4 | 実行中に「止めて」（および「ストップ」「stop」）と話す | 次の操作の前にタスクが止まる（`cancelled`。`agent.task_end` の `reason = live_stop`）。以後クリック・入力が起きない。「止めないで」「ストップウォッチを開いて」では止まらない。文字起こしが揺れて停止の言葉に当たらなかった場合は、記録して停止ボタンで止める（誤認識の割合は仕様に書かない） |
| LV5 | 実行中に停止ボタン（`/live`）・キルスイッチ（`Ctrl+Alt+Shift+K`）を押す | どちらも 1 操作で止まる。印が消え、押下中の入力が解放され、リースが解放される（キルスイッチは 1 秒以内）。声のセッションはキルスイッチで閉じる。停止ボタンは声のセッションを閉じない |
| LV6 | 方式「教えるだけ（`guide`）」で「保存ボタンはどこ？」と話す、または文字で送る | 入力が一切起きない（カーソルが動かない・クリックされない）。画面の「保存」の位置に丸または矢印と短い文字が出る。リースを取得していない（`get_control_status` が `idle`。別の MCP クライアントが同時に操作できる） |
| LV7 | `act` で `annotate` の印が出る場面（「ここを押します」）を起こす | **位置**: 指した場所のとおりに描かれる（単一モニター・複数モニター・DPI の異なるモニター・座標が負のモニターで、物理座標が縮小座標と一致する）。**クリック透過**: 印の上のボタンを実機のマウスでクリックでき、印がクリックを奪わない。**フォーカス**: 前面のアプリのフォーカスを奪わない（メモ帳のカーソルが点滅し続ける）。**最前面**: 全画面でないほかのウィンドウの上に出る |
| LV8 | LV7 の印が出ている間に、`screenshot`（MCP）・ビューア（Web UI のライブ画面）・監査のサムネイルを見る | 印が写らない（`WDA_EXCLUDEFROMCAPTURE`。DXGI・GDI のどちらでも）。操作中オーバーレイ（枠と札）とは別のウィンドウで、互いの表示・消去が干渉しない |
| LV9 | 印が出ている間にタスクを終える（完了・停止ボタン）、別のタスクの印に置き換わる、キルスイッチ | 終了で印が消える。2 回目の `annotate` は 1 回目の印をすべて置き換える。空の `marks` で消える。キルスイッチで消える。モニターのどれの内側にもない座標を渡したとき印が出ず、モデルへ `invalid_coordinates` が返る |
| LV10 | `act` で、メールの送信や削除など取り返しのつかない操作を頼む（使い捨てのデータで） | 操作の前にホストの承認ダイアログが出て、`summary`（200 文字まで）が見える。許可しなければ操作が起きずタスクが終了する（`approval_denied`）。60 秒放置すると `approval_timeout`。許可すると進む。監査 `agent.confirm`（`summary` の本文なし）。承認ダイアログはスクリーンショットに写らない |
| LV11 | tailnet の別端末のブラウザで `/live` を開く | 声のカードが出ず、「声はホスト PC の画面でだけ使えます」の趣旨の理由（`data-voice-reason="host_only"`）が出る。文字で `act` / `guide` を開始・追加の指示・停止できる（`agent_enabled` が有効なクライアントのとき。無効なら `agent_disabled`）。`curl` などで `http://<tailnet の名前>:8765/live/voice` を叩くと 404（声のルートは無い）。ブラウザの開発者ツールでレスポンスヘッダー `Permissions-Policy: microphone=(), camera=(), geolocation=()` を確認する。ホスト GUI は `microphone=(self)` |
| LV12 | 声の使えない理由: (a) 声の同意を取り消す (b) OpenAI API キーを削除する (c) キルスイッチを発動する (d) エージェントを無効にする (e) 声のセッションが開いている間にもう 1 つ開始する | (a) 開いているセッションが閉じ、`voice_consent_missing`（`live.voice_consent` の `granted = false`）。(b) `openai_key_missing`。(c) `kill_switch`。(d) `agent_disabled`。(e) `voice_session_in_use`。各理由の画面の文言が出る |
| LV13 | 声のセッションを開いたまま 5 分間何も話さない（マイクを物理的にミュートする） | 5 分で閉じる（`live.voice_stop` の `reason = idle_timeout`）。実行中のタスクは止まらない |
| LV14 | 声の通信の中身: 声のセッションの前後で、監査ログ・運用ログ・DB を調べる | 音声・文字起こし・API キーがどこにも無い。監査は `live.voice_consent`・`live.voice_start`・`live.voice_stop`（`mode`・`reason`）だけ。**OpenAI Realtime の実際のイベント**（途中の文字・確定した発話の形、`gpt-4o-transcribe`・言語 `ja`・サーバー側の VAD の設定が受理されること、16 bit PCM・24 kHz の音声の受理）を記録し、実装の想定と食い違えば #313 に報告する |
| LV15 | WebView2 の開発者ツール（または同等の手段）で、声のカードの通信を見る | 通信先が同じオリジンだけ（`POST /live/voice/:id/audio`・`GET /live/voice/:id`。`api.openai.com` への直接の通信なし）。CSP 違反が出ない（AudioWorklet のモジュールが `/static/js/live-voice-worklet.js` から読める）。約 100 ms ごとの音声の POST が詰まらない |

結果は、Windows の版・WebView2 の版・モニター構成（枚数・DPI）と一緒に、#313 のコメントに残す。

### 4.17 M1 の実機確認（Issue #15）の項目と手順の対応

Issue #15「Windows 実機・実 tailscaled での確認（PR #14 で未確認の項目）」のチェックリストの各項目と、この文書の手順の対応表。#15 の項目を実機で確かめるときは、この表の手順を使い、結果（OS 版・tailscale 版・不具合があれば別途報告）を #15 のコメントに残す。**どの項目も、実機では未確認**（CI は `GOOS=windows` の build と vet だけ。環境は §1 の準備を満たす使い捨ての Windows と、実 tailscaled が動く tailnet）。

| #15 の項目 | 手順 | 補足 |
|---|---|---|
| GDI（`BitBlt`）のキャプチャ: マルチモニター・DPI・スクリーンショットの縮小座標 | §3.1 C1〜C7（C2・C4: DPI、C3: マルチモニター）、§3.2 I1（縮小 → 物理の座標の往復）、§4.10 S2（DPI 混在の縮小） | 継続キャプチャ `Watch` は §3.9（M2） |
| `SendInput`: マウス・クリック・ドラッグ・ホイール、キー・修飾キー、`KEYEVENTF_UNICODE` による日本語の `type`、UIPI | §3.2 I3〜I7（マウス・キー）、I10（日本語・絵文字の `Text`）、I12（管理者権限のウィンドウ。UIPI） | 契約テスト `TestSmokeInput*`（§2） |
| ウィンドウ列挙・`focus_window`（前面化）、クリップボードのテキスト読み書き | §3.3 WM1〜WM10（WM8: `Focus`）、§3.4 B1〜B5 | |
| UI Automation（`get_ui_tree`・`find_ui_element`・`wait_for`・`ui_action`）: COM のスレッド、`max_depth` / `max_nodes`、応答しないアプリでのタイムアウト、対応パターンの取得・RuntimeId での引き直し | §3.5 U1〜U20（U2: 深さ 5・500 ノードの打ち切り、U4: 応答しないアプリのタイムアウト、U6〜U8: パターン・要素 ID・`stale_element`、U9〜U11: `wait_for`、U19〜U20: `scroll_into_view`・`set_range_value`） | COM のスレッドは U1（契約テスト）が `PASS` すること（`-count=3` で 3 回続けても `PASS`） |
| グローバルホットキー（既定 `Ctrl+Alt+Shift+K`）によるキルスイッチ（1 秒以内の効果） | §3.6 K1〜K4、§4.5 | |
| `SetThreadExecutionState`（リース保持中のスリープ・画面オフ抑止。`powercfg /requests`） | §4.6 SL1〜SL7 | |
| 実 tailscaled: LocalAPI の `WhoIs`、IP 変化の監視、tailscaled 再起動後の 10 秒以内の復旧、tailnet の IPv4・IPv6 のみへの Listen | §4.4 R1（Listen）、R4（再起動後 10 秒以内の復旧）、**R7（WhoIs）**、**R8（IP 変化の監視）** | R7・R8 は #15 の項目に手順がなかったため足した |
| Wails のウィンドウ・トレイ・単一インスタンス・ウィンドウを閉じても常駐・ログオン時の自動起動 | §4.1 S1〜S7、§4.2 A1〜A5 | |
| WebView2 上での CSP（`script-src 'self'`）、`GET /poll` による GUI の自動更新、トークン表示のクリップボード操作 | §4.3 WV1（CSP 違反が出ない）、WV3（`GET /poll`）、WV4（トークンのコピー） | |

## 5. 既知の制約（M1）

- キャプチャ: 1 枚撮り（`Grab`）は GDI `BitBlt`、継続キャプチャ（`Watch`）は DXGI（Desktop Duplication）で、使えなければ GDI（M2。§3.9）。DXGI は既定のアダプターに接続されたモニターだけを複製する（別 GPU のモニターは GDI になる）。`Frame.Dirty` は常に全面。排他フルスクリーンのゲームや DRM 保護された動画は写らないことがある。
- UIPI: 管理者権限のウィンドウへは標準権限のプロセスから入力できない。`SendInput` は UIPI に捨てられても成功を返すことがあるため、`WindowInfo.Elevated` を `service.InputGuard` が先に見て `input_blocked` にする。
- **ブラックリスト方式（M1.5。#88）**: `denylist` では、拒否リストに無い固定ディスク上の `.exe` を AI が起動できる（インタープリタを含む）。名前を変えたコピーは検出されず、起動する（§4.16 D11）。実体の確認から `CreateProcess` までの間のファイルの差し替え（TOCTOU）は防げない（NFR-S20）。
- `Key` の記号キーは現在のキーボード配列に依存する（`VkKeyScanEx`）。Ctrl / Alt（AltGr）が要る文字は `invalid_argument`。文字そのものを入力したいときは `Text` を使う。
- **アプリ起動（M1.5）**: `launch_app` は起動したプロセスを終了・監視しない。キルスイッチ・リースの解放・セッションの切断・本アプリの終了でも、起動済みのプロセスは残る（FR-M19）。
- **GUI の自動更新は SSE ではなくポーリング**: Wails v3.0.0 の Windows の AssetServer は応答を本文の完了までバッファするため、`text/event-stream` の逐次配信が WebView 内では届かない（`internal/assetserver/webview/responsewriter_windows.go`）。ホスト GUI のレイアウトは SSE（`/events`）を購読せず、`GET /poll`（3 秒ごと）の OOB で更新する（frontend.md §5.3）。画面が隠れている間もポーリングは続く。

## 改訂履歴

| 版 | 日付 | 変更内容 | 変更理由 |
|---|------|---------|---------|
| — | 2026-10-30 | 冒頭の CI の説明を、`windows-latest` から、セルフホストの Linux ランナーと `GOOS=windows` のクロスコンパイルに更新 | CI をセルフホストの Linux ランナーに統一（オーナー決定） |
| — | 2026-10-30 | 起動許可リストと `launch_app` / `list_launchable_apps`（M1.5）の実機確認項目を追加: §3.8（`AppLauncher`・`FilePicker` の契約テストと手動確認 L1〜L9）、§4.8（ホスト GUI の登録と MCP の起動 A1〜A12。未確認）、タイトル | M1.5 の仕様追記（#16。オーナー決定 8 件） |
| — | 2026-10-30 | §2 の環境変数表に `PUPPET_REMO_SMOKE_PICKER` を追加、§5 に `launch_app` が起動したプロセスを終了しない旨を追記 | #16 のレビュー指摘 |
| — | 2026-10-30 | §2 の環境変数表に `PUPPET_REMO_SMOKE_LAUNCH_ELEVATED` / `PUPPET_REMO_SMOKE_LAUNCH_DENIED` を追加、§3.8 の L1・L2（`TestSmokeAppLauncherArgs` で自動化）・L9 と、テストの構成（`TestSmokeAppLauncherPid`、親なしの `TestSmokeFilePicker`）を実装に合わせた | #21 の実装 |
| — | 2026-10-30 | §4.8 の A6 を、スキーマ違反が JSON-RPC の `invalid params` ではなく `isError` のツール結果で返る実装に合わせて訂正 | #22 の実装（go-sdk の挙動の実測） |
| — | 2026-10-30 | §4.8 の A2 に、ファイル選択ダイアログの親ウィンドウ（Wails のメインウィンドウの結線。`WailsHost.MainWindowHandle`）の確認を追記。§4.8 の確認は未確認のまま | #23 の実装 |
| — | 2026-11-01 | §4.8 に A5b（Windows 11 のメモ帳で既存のウィンドウが前に出ただけのときの `launch_app` の結果）を追加。実機の確認は未確認 | #46 |
| — | 2026-11-01 | §3.2 に I15（自ウィンドウの範囲 `own_windows`・`blocked` の確認）を追加。実機の確認は未確認 | #47 |
| — | 2026-11-01 | §3.9（`Capturer.Watch`: DXGI・GDI フォールバックの確認 W1〜W8。未確認）を追加し、§2 に `TestSmokeCapturerWatchAllMonitors`、§5 のキャプチャの制約を M2 の実装に更新 | #57 |
| — | 2026-11-02 | §4.9（監査のサムネイルの置き場 `thumbs\` の ACL・リンクの拒否・一時ファイルの掃除 T1〜T4。未確認）を追加 | #70 |
| — | 2026-11-02 | §4.10（監査のサムネイルの内容・自ウィンドウが写らないこと S1〜S4。未確認。`Control` への結線は未実装）を追加 | #71 |
| — | 2026-11-02 | §4.3 に監査ログ画面（WV6〜WV8。表示・絞り込み・詳細・ページ送り、サムネイルの CSP、自ウィンドウとして拒否。未確認）を追加 | #72 |
| — | 2026-11-02 | §4.3 に設定画面の監査ログ・更新のグループ（WV9。保存・検証エラーの再描画。未確認）を追加 | #73 |
| — | 2026-11-02 | §4.11（承認ダイアログ: 開く・許可・拒否・60 秒のタイムアウト・「×」・キャプチャ除外・`own_window` での入力拒否・フルスクリーン・承認モード 3 通り・Web からの取得 P1〜P11。未確認）を追加 | #68 |
| — | 2026-11-02 | §4.10 を `Control` への結線の実装に更新し（撮る操作・結線の未実装の注記を除去）、S5〜S7（Web 入力の 1 秒 1 枚・マルチモニターの撮影先・設定で無効）を追加 | #71 |
| — | 2026-11-02 | §4.11 に P12（承認ダイアログの到着順の待ち行列）、§4.12（操作中オーバーレイ O1〜O11: 全モニター・クリック透過・キャプチャ除外・混在 DPI・入力が通ること・下のホスト GUI は拒否のまま・保持者の変更・消える条件・モニター構成の変化・ラベルの切り詰め。未確認）を追加 | #69・#68 |
| — | 2026-11-02 | §4.13（更新: 検出・署名の検証失敗・ダウングレード・リース / 接続中の拒否・`auto_idle`・UAC・非公開のリポジトリ・オフライン・チャネルの切り替え U1〜U17）を追加。`TestSmokeInstaller` を §2 に追記 | #74 |
| — | 2026-11-02 | §4.14（ログフォルダーを開く: エクスプローラーの起動・ログ画面のボタン・フォルダーが無いとき・空白や日本語を含むプロファイル F1〜F5。未確認）を追加。§2 の環境変数表に `PUPPET_REMO_SMOKE_FOLDER` を追加 | #54 |
| — | 2026-11-02 | §4.8 に A5c（Windows 11 のメモ帳で、別の `pid` の新しいウィンドウが開くときの `reused_existing_window: false`）、A5b に起動前後の一覧の差で判定する旨、§4.15（ログ画面の読み出しとローテーション。F6）を追加。実機の確認は未確認 | #55・#53 |
| — | 2026-11-02 | §R1 の確認に、ChatGPT のサインイン中だけ `127.0.0.1` の一時ポートで LISTENING になる例外を追記（#49 の実装後の確認項目） | #49（レビュー指摘） |
| — | 2026-11-03 | §4.12 を、WebView2 の全面ウィンドウから、モニターごとの枠 4 本と札の Win32 ネイティブウィンドウに合わせて更新（O1 に「中身が白くならない」の実機確認、O12 を追加）。§4.8 の A5・A5b・A5c を、`window` が起動したアプリのウィンドウだけになった（見つからなければ付かない）ことに合わせて更新。実機の確認は未確認 | #85・#86 |
| — | 2026-11-03 | §4.16（ブラックリスト方式: 起動の方式の切り替えと確認モーダル、拒否リストの登録・編集・削除と監査、`path` での起動、名前・パス・大文字小文字・8.3 短縮名・シンボリックリンク・ジャンクションでの拒否、名前を変えたコピーは検出されない既知の制限、固定ディスク外・不在・形の不正、`app_id` との同時指定、許可リストのアプリも拒否が優先、ホワイトリスト方式へ戻す・再起動・キルスイッチ、`/apps` のスクリーンショット D1〜D21。未確認）を追加。§4.8 の A4・A6 を `mode` と `path` の受け付けに合わせ、§5 に残存リスクを追記、タイトルを更新 | #88 |
| — | 2026-11-11 | §3.8 に起動場所の検査の実機確認 L10〜L19（通常の System32・大文字小文字・`/` 区切り・8.3 短縮名・ジャンクション・シンボリックリンク・`subst`・マップドドライブ・UNC。`TestSmokeAppLauncherLocation`。未確認）を追加し、§2 に `PUPPET_REMO_SMOKE_LAUNCH_MAPPED` / `PUPPET_REMO_SMOKE_LAUNCH_UNC` を追加 | #36 |
| — | 2026-11-11 | §4.17（#15 の項目と手順の対応表）を追加し、§4.4 に R7（WhoIs の確認）・R8（IP 変化の監視）を足した。実機の確認は未確認 | #15 |
| — | 2026-11-18 | §4.7 の P2 を表示名（Nefos Remote）に合わせ、旧名の版からの更新 P3 とアンインストール P4 を追加（未確認）。製品名の prose を Nefos Remote に改めた | #188 |
| — | 2026-11-28 | §3.10.5（`screenshot` の `window_id`・`include_owned`。W1〜W13。#269。未確認）を追加 | #269 |
| — | 2026-11-28 | §4.18 にホストの実入力による一時停止の実機確認 H1〜H10 を追加（未確認） | #270 |
| — | 2026-11-28 | §4.19（ファイル転送。#264。FR-M27・FR-S24）を追加 | #264 |
| — | 2026-11-28 | §3.5 に `ui_action` の実機確認 U13〜U18（Invoke・Value・Toggle・SelectionItem・ExpandCollapse・拒否・検査・カーソル / 前面の不変・WebView2 の `SetValue` と `v-model`。未確認）を追加 | #268 |
| — | 2026-11-28 | §3.5 に `ui_action` の `scroll_into_view`・`set_range_value` の実機確認 U19・U20（カーソル / 前面 / フォーカスの不変・範囲外の拒否・x64 の double 引数の到達・監査の `number`。未確認）を追加 | #278 |
| — | 2026-11-28 | §4.20（コマンド実行。#265。FR-M32・FR-S25。X1〜X15。未確認）を追加 | #265 |
| — | 2026-11-28 | §4.20 に X16（起動直後の孫プロセスもタイムアウト・キルスイッチで終了。止めた状態で起こしてジョブへ入れてから動かす。未確認）を追加 | #279 |
| — | 2026-11-28 | §4.21（ハイコントラスト〔forced-colors〕での主ボタン・ナビの現在地・ロゴの実機確認 F1〜F6。#280 から移した。未確認）を追加 | #282 |
| — | 2026-12-16 | §4.22（ライブ操作の実機確認 LV1〜LV15: マイク〔Wails の WebView2〕・声の文字起こし〔OpenAI Realtime〕・ステアと停止の言葉・停止ボタン・キルスイッチ・`guide`・印の描画位置とクリック透過とキャプチャ除外・`confirm_with_owner`・tailnet のブラウザの `host_only`・理由コード・5 分の無音・通信先と CSP。未確認）を追加 | #313 |
