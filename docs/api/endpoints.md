# API 仕様

要件は [機能要件](../requirements/functional.md)（FR-M / FR-G / FR-LV / FR-W）と [非機能要件](../requirements/non-functional.md)、ルーター構成は [アーキテクチャ設計](../architecture/overview.md) を参照。

## 1. 概要

Nefos Remote は 2 つのルーターで HTTP を提供する。

| ルーター | 到達性 | 提供するもの |
|---------|--------|-------------|
| **リモートルーター** | tailnet IP の TCP ポート（既定 8765。FR-S01）。HTTP のみ | MCP（`/mcp`）、Web UI（`/viewer`、ライブ操作の `/live`〔文字だけ。§4.3〕）、WebSocket（`/ws/screen`）、JSON API（`/api/v1`） |
| **GUI ルーター** | プロセス内のみ（Wails `AssetOptions.Handler`）。ソケットを開かない | ホスト GUI（ダッシュボード、接続要求、クライアント管理、起動許可アプリ、承認、タスク、エージェント設定、ライブ操作〔声の入力を含む。§7.7〕、監査ログ、設定、更新）と SSE |

ホスト専用の操作（承認、トークン発行、API キー登録、**ChatGPT へのサインイン・解除・接続方式の変更、Codex のエンジンの取得・サインイン・サインアウト・エンジンの削除**、キルスイッチ解除、**起動許可アプリの登録・変更・削除、起動の方式の切り替え、拒否リストの登録・変更・削除、ライブ操作の声の同意・声の入力**など）は GUI ルーターにだけ存在し、リモートルーターには**同名の経路も作らない**（構造で隔離する）。ChatGPT のサインインの間だけ開く OAuth のコールバック受信口は、どちらのルーターでもない別物で、`127.0.0.1` だけで Listen する（[§7.6](#76-chatgpt-のサインインのコールバック受信口)）。接続方式 `chatgpt-codex` のサインインで開くコールバックの受信口は Codex の子プロセスのもので、アプリの HTTP サーバーではない（NFR-S23）。M1 の実装が本書と異なる点（M1 で提供するルート、`/poll`、エラーの形、許可の挙動など）は [§7.5](#75-m1-実装での差分) にまとめる。

### 共通規約

| 項目 | 内容 |
|------|------|
| ベース URL | `http://<tailnet-ip または MagicDNS 名>:<port>`（リモート）。GUI ルーターはベース URL を持たない（Wails の内部オリジン） |
| 文字コード | UTF-8 |
| 時刻 | JSON は RFC 3339（UTC）。DB の Unix ミリ秒は変換して返す |
| ID | ULID（クライアント・トークン・接続要求・タスク）。監査ログは整数 |
| バージョン | JSON API は `/api/v1`。MCP のツール・WebSocket のプロトコルは本書の版で固定し、破壊的変更時に WebSocket のサブプロトコル名（`puppet-remo.v1`）を上げる |
| 状態を変更するリクエスト（リモート） | ヘッダー `X-Puppet-Remo: 1` 必須（NFR-S03）。Web UI のルートは HTMX のフォーム（`Content-Type: application/x-www-form-urlencoded`）のみ受け付ける。`/api/v1` は参照専用（GET のみ）で、状態を変更する JSON リクエストは存在しない。MCP は Bearer 必須のため対象外 |
| 応答の種類 | **ページルート・アクションルート（Web UI、GUI）は常に HTML**（`HX-Request` の有無で JSON に切り替えない。ページルートは `HX-Request` でフルページとフラグメントを出し分け、アクションルートは常にフラグメント）。JSON を返すのは `/api/v1/*` と MCP と、GUI ルーターの声の入力のルート（`POST /live/voice`・`GET /live/voice/:id` が JSON。`POST /live/voice/:id/audio`・`DELETE /live/voice/:id` は 204。§7.7。`<remo-live-voice>` だけが呼び、HTMX は使わない。エラーは problem+json）のみ。詳細は [フロントエンド設計](../architecture/frontend.md) |
| サイズ上限 | HTTP ボディ ≤ 1 MiB、WebSocket のクライアント→サーバーのメッセージ ≤ 64 KiB（NFR-S09） |
| HTML 応答のヘッダー | **両ルーター**のすべての HTML 応答（ページ・フラグメント・エラーページ）に、ミドルウェアが `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'` を付ける（`<meta>` では出さない。NFR-S19）。インラインのスクリプト・スタイル・イベントハンドラ属性は使わない（例外: 待機ページ・エラーページは固定のインライン `<style>` を 1 つ持ち、その SHA-256 ハッシュを `style-src` に置いた CSP を付ける。`/static` が 403 の未登録デバイス向け。frontend.md §7.1）。`connect-src 'self'` は同一オリジンの WebSocket も含む。詳細は [フロントエンド設計](../architecture/frontend.md) |
| `Permissions-Policy`（#313。NFR-S24） | **全応答**（HTML 以外を含む）に、ミドルウェアが付ける。**GUI ルーター**は `microphone=(self)`（ホスト GUI の同じオリジンのページだけがマイクを使える。ライブ操作の声。FR-LV09）、**リモートルーター**は `microphone=(), camera=(), geolocation=()`（tailnet のブラウザにマイク・カメラ・位置情報を許さない）。CSP は変えない（§1 の値のまま。AudioWorklet のモジュールは同じオリジンの `/static/*` のスクリプト） |
| 静的ファイルのキャッシュ | `/static/*`（および GUI の静的アセット）は `Cache-Control: no-cache` + `ETag`（ビルド ID）。`If-None-Match` が一致すれば 304 |

### リモートルーターのミドルウェア連鎖

すべてのリクエストは次の順に検査される。いずれかで拒否されたら以降は実行しない（[アーキテクチャ設計](../architecture/overview.md)）。**キルスイッチの判定（3）は、WhoIs・許可リスト照合・接続要求の作成（4・5）より前**に置く。キルスイッチ中は未登録デバイスのリクエストにも接続要求を作らず 503 を返す（FR-A06、FR-H06）。

| 順 | 検査 | 失敗時 |
|----|------|--------|
| 1 | `Host` ヘッダー（tailnet IP / MagicDNS 名 + ポート以外は拒否）と、`Origin` ヘッダー（同一オリジンのみ）。NFR-S02 | 400 `invalid_host` / 403 `invalid_origin` |
| 2 | 状態変更なら `X-Puppet-Remo: 1`（Web UI・JSON API）。NFR-S03 | 403 `missing_header` |
| 3 | キルスイッチ（FR-H06）。発動中は以降を実行しない（接続要求も作らない） | 503 `kill_switch_active` |
| 4 | WhoIs で接続元のユーザーと node ID を解決（10 秒キャッシュ）。NFR-S05 | 403 `whois_failed` |
| 5 | 許可リスト照合（node ID + ログイン名） | 403 `device_not_registered`（接続要求を作成・集約。FR-A06）。登録済みでも該当機能が無効なら 403 `client_disabled` |
| 6 | `/mcp` のみ: Bearer トークン（形式・照合は NFR-S04。node ID 束縛は FR-A05）。認証失敗は同一デバイスにつき 1 分 10 回まで（NFR-S04） | 401 `unauthorized`（`WWW-Authenticate: Bearer`）、超過は 429 `rate_limited` |

エラーの形式は経路で決まる。**`/api/v1/*` と `/ws/screen` の接続前（ハンドシェイク）のエラーは problem+json**（§2）、**MCP（`/mcp`）は HTTP ステータス（401 / 403 / 429 / 503 など）と、ツール実行後のエラーは `isError`**（§3.4）、**Web UI と GUI のルートは HTML**（ページルートはエラーページ、アクションルートはエラーのフラグメント。同じステータスコードを返し、フラグメントには `data-error-code="<code>"` を付ける。`detail.reason` を持つコード〔接続方式 `chatgpt` の `agent_disabled` など〕は `data-error-reason="<reason>"` も付ける）。403 `device_not_registered` をブラウザ（Web UI のルート）が受けたときは、「接続要求を送信しました」という待機ページ（HTML）を返す（FR-W02）。

## 2. エラー形式（RFC 9457 problem+json）

`/api/v1/*` と `/ws/screen` のハンドシェイク前のエラー、およびミドルウェア連鎖が `/api/v1` と `/mcp` へのリクエストを拒否するときの応答は `application/problem+json` で返す。

```json
{
  "type": "urn:puppet-remo:error:lease_held_by_other",
  "title": "Lease held by another session",
  "status": 409,
  "detail": "The lease is held by 'agent' (task 01JA...).",
  "code": "lease_held_by_other"
}
```

- `type` は `urn:puppet-remo:error:<code>`。`code` は拡張メンバーで、機械処理にはこれを使う
- Web UI・GUI のルート（HTML を返す経路）は problem+json を返さない。同じ `code` と HTTP ステータスで、HTML のエラーフラグメント（またはエラーページ）を返す。バリデーションエラー（422）はフォームを入力値とエラーメッセージ付きで再描画する。表示先は `response-targets` の `hx-target-422` / `hx-target-4*` / `hx-target-5*` が決める（[フロントエンド設計](../architecture/frontend.md)）
- MCP のツールエラーは HTTP ステータスではなく、ツール結果の `isError: true` と `structuredContent: {code, message, detail?}` で返す（§3.4）

### エラーコードと HTTP ステータス

FR-M17 のコードに、HTTP 層のコードを加えたもの。

| code | HTTP | 発生箇所 | 説明 |
|------|------|---------|------|
| `invalid_host` | 400 | 共通 | `Host` ヘッダーが不正 |
| `invalid_origin` | 403 | 共通 | `Origin` が同一オリジンでない |
| `missing_header` | 403 | 共通 | `X-Puppet-Remo` が無い |
| `whois_failed` | 403 | 共通 | WhoIs に失敗（fail closed） |
| `device_not_registered` | 403 | 共通 | 許可リストに無い（または登録時と異なるユーザー）。接続要求を作成する |
| `client_disabled` | 403 | 共通 | クライアントの Web / MCP が無効 |
| `unauthorized` | 401 | `/mcp` | Bearer が無い・無効・失効・期限切れ・他デバイスのトークン |
| `rate_limited` | 429 | 共通 | 認証失敗の頻発。`Retry-After` を付ける |
| `kill_switch_active` | 503 | 共通 | キルスイッチで受付停止中 |
| `lease_required` | 409 | 操作系 | リース無しで、暗黙取得もできない |
| `lease_held_by_other` | 409 | 操作系 | 他のセッションがリースを保持 |
| `lease_revoked` | 409 | 操作系 | 自身のリースが強制剥奪された（FR-L06）。剥奪された保持者の操作は、**次の `acquire`（取得の成功）まで**返し続ける（暗黙の取得もしない。別の保持者が現れた間は `lease_held_by_other`） |
| `approval_denied` | 403 | リース取得 | ホストが拒否した |
| `approval_timeout` | 408 | リース取得 | 60 秒で応答が無かった |
| `invalid_coordinates` | 400 | 操作系 | 座標がモニターの範囲外 |
| `invalid_argument` | 400 | 共通 | 引数が不正（`viewer_id` が別のクライアントに束縛されている場合を含む）。`launch_app` では、`app_id` と `path` の同時指定・どちらも無い・ホワイトリスト方式での `path` の指定・`path` の形の不正（絶対パスでない・UNC・`..` を含む・`.exe` でない・使えない文字）もこれ（§3.3） |
| `conflict` | 409 | GUI | 現在の状態では実行できない（要求が `pending` でない、更新を適用できない状態など） |
| `window_not_found` | 404 | ウィンドウ系 | 対象が存在しない（`find_ui_element` / `wait_for` では、`title`・`process_name` で探して合うウィンドウが無い場合を含む） |
| `stale_element` | 409 | UI 要素 | 要素 ID の指す要素（そのウィンドウ・プロセスを含む）がもう無い。古い ID が別の要素に当たることはない（FR-M28。#267。`get_ui_tree` / `find_ui_element` の `id` を受け取る道具が返す） |
| `pattern_unsupported` | 409 | UI 要素 | `ui_action` の操作に必要な UI Automation のパターンを要素が持たない（FR-M31。#268）。`detail.action`・`detail.pattern`・`detail.supported`（要素の対応パターン）。キー入力・クリックには切り替えない |
| `element_disabled` | 409 | UI 要素 | `ui_action` の対象の要素が無効（`enabled: false`。FR-M31。#268） |
| `element_read_only` | 409 | UI 要素 | `ui_action` の `set_value`・`set_range_value` の対象が読み取り専用（FR-M31。#268・#278） |
| `ui_action_failed` | 409 | UI 要素 | UI Automation が `ui_action` の操作を受け付けなかった（FR-M31。#268）。`detail.reason`: `invalid_operation`（今の状態では実行できない）・`timeout`（アプリが応答しない）・`leaf_node`（開閉できない葉）・`state_not_reached`（`toggle` の `state` にならない）・`failed`。`detail.hresult` |
| `app_not_found` | 404 | `launch_app` | `app_id` が許可リストに無い（読めない行・起動の再検査を満たさない行を含む。FR-M19。M1.5）。どちらの起動の方式でも同じ |
| `app_denied` | 403 | `launch_app` | 起動の方式がブラックリストで、起動しようとしたアプリがホスト所有者の拒否リストに当たる（`app_id` で起動する許可リストのアプリも、拒否リストに当たれば拒否する。#88）。MCP は同じ `code` のツールエラー。メッセージは `the host owner does not allow this app to be launched` で固定し、**パス・拒否リストの中身は含めない**。監査は `denied` |
| `input_paused` | 409 | 操作系 | ホストの人が実際のマウス・キーボードを使っている間の一時停止（FR-M30。#270）。実際のカーソル・フォーカス・キー入力を動かす操作（クリック・移動・ドラッグ・スクロール・`key`・`type`・`focus_window`、Web ビューアの `input.*`、`run_task` の操作）が対象で、読み取り・`wait`・クリップボードの書き込みは通る。`ui_action`（UI Automation のパターン操作。カーソル・フォーカスを動かさない）も通る。`detail.resumes_at`（RFC 3339）・`detail.retry_after_ms` は再開の目安で、ホストの入力が続けば延びる。待ち時間（既定 5 秒）の間ホストの入力がなければ自動で再開する。`get_control_status` の `paused` で見える |
| `input_blocked` | 409 | 操作系 | 自ウィンドウ・管理者権限ウィンドウなどで入力不可（NFR-S06 / UIPI）。`detail.reason` は `own_window` / `elevated_window` / `secure_attention_sequence`。`own_window` の `detail.own_windows` に Nefos Remote のウィンドウの範囲を付ける（§3.4）。**スコープ付きのリース**（FR-L09〜L14。#156）では、対象グループの外への入力・停止中の入力・クリップボード読み取りなども `input_blocked` で、`detail.reason` と `detail.blocked_by` は §3.4 の表 |
| `audit_unavailable` | 503 | `launch_app`、GUI の設定変更 | `launch_app`: 起動の「試行」を監査ログに書けなかったため、起動しなかった（fail-closed。NFR-S20。#37）。MCP は同じ `code` のツールエラー。GUI の設定変更（§7.2・§7.3 の `PUT /settings`・`/agent*`・`/apps*` の書き込み）: 変更の監査の行を書けなかったため、変更を元に戻した（#174・#182。下の §7.3 の冒頭）。DB のエラーの中身は載せない。再試行できる（書けるようになれば起動・変更できる） |
| `file_not_found` | 404 | `get_file` / `list_files` / `delete_file` | 置き場所の中に、そのファイル・フォルダが無い（FR-M27。#264）。置き場所の絶対パスは載せない |
| `file_too_large` | 413 | `put_file` | 書いたあとのファイルの大きさが、ホスト所有者が決めた 1 ファイルの上限（既定 100 MiB。FR-S24）を超える。何も書かない。1 回の呼び出しの上限（512 KiB）を超える本文は `invalid_argument` |
| `file_store_full` | 507 | `put_file` | 書いたあとの置き場所全体の大きさが、ホスト所有者が決めた全体の上限（既定 1 GiB。FR-S24）を超える（同名のファイルを置き換えるときは、置き換える分を数えない）。何も書かない |
| `command_disabled` | 403 | `run_command` / `list_commands` | ホスト所有者がコマンド実行をオフにしている（既定。FR-M32・FR-S25。#265）。操作リースは取りに行かない。MCP は同じ `code` のツールエラー |
| `command_not_found` | 404 | `run_command` | `name` が許可リストに無い、または項目が無効（FR-M32）。許可リストの中身は載せない |
| `command_allowlist_invalid` | 503 | `run_command` / `list_commands` | 許可リストのファイルが無い・読めない・不備がある、またはファイル・実行ファイル・作業フォルダがリモートの書けるファイル転送の置き場所の中にある（FR-M32。全項目を使えなくする〔fail closed〕。理由は運用ログにだけ書き、パス・中身は載せない） |
| `command_start_failed` | 502 | `run_command` | 許可リストの項目だが、プロセスを起動できなかった（実行ファイルが無い・実行できない）（FR-M32）。OS のエラー・パスは載せない |
| `launch_failed` | 409 | `launch_app` | 許可リストのアプリ（ブラックリスト方式の `path` 指定を含む）だが OS がプロセスを作成できなかった、または `path` が固定ディスク上の実在する実行ファイルでなかった（FR-M19。M1.5。#88）。`structuredContent` に `reason`（`file_missing` / `access_denied` / `elevation_required` / `other`）を付ける。`path` が UNC・ネットワークドライブ・リムーバブルドライブ上なら `access_denied`、存在しなければ `file_missing`。**パス・引数は含めない** |
| `desktop_unavailable` | 503 | 取得・操作 | ロック画面・UAC 等でキャプチャ・入力できない |
| `agent_disabled` | 409 | `run_task` / `PUT /agent`（GUI）、`POST /live/start`・`POST /live/voice`（ライブ操作。FR-LV02・LV10） | エージェント無効、選んだ接続方式（FR-G25）が使えない状態、またはクライアントに利用許可が無い。ライブ操作の声（`POST /live/voice`）が使えないときの `detail.reason`（FR-LV10）は `voice_consent_missing`（声の同意が無い）/ `openai_key_missing`（OpenAI API キー未登録。ChatGPT のプランの接続は Realtime を提供しない）/ `agent_disabled`（エージェントが使える状態でない）/ `voice_session_in_use`（すでに声の入力が始まっている）/ `kill_switch`（キルスイッチ中。`POST /live/voice` は 503 `kill_switch_active` ではなく、この理由つきの 409 `agent_disabled` を返す。音声の送信〔`POST /live/voice/:id/audio`〕でキルスイッチを検知したときが 503 `kill_switch_active`）/ `openai_error`（OpenAI のリアルタイムの文字起こしに接続できなかった）/ `openai_unauthorized`（OpenAI が API キーを拒否した。エージェントは無効にしない）。接続方式が使えない状態のときは `structuredContent.detail.reason`（HTML のエラーフラグメントは、`data-error-code="agent_disabled"` に加えて `data-error-reason="<reason>"` を付ける。§1・§3.4）に理由を付ける: 接続方式 `openai_api_key` は `openai_key_missing`（API キー未登録）、接続方式 `chatgpt` は `chatgpt_not_signed_in`（未サインイン）/ `chatgpt_signing_in`（サインイン中）/ `chatgpt_reauth_required`（認可切れ。再サインインが必要）/ `chatgpt_usage_limited`（使用量の上限による一時停止）、接続方式 `chatgpt-codex` は `codex_unsupported`（この OS・CPU に公式のエンジンが無い）/ `codex_engine_missing`（エンジンが未取得、または固定した版と違う・取得や起動に失敗した状態）/ `codex_not_signed_in`（Codex に未サインイン）/ `codex_signing_in`（サインイン中）/ `codex_reauth_required`（認可切れ。再サインインが必要）/ `codex_usage_limited`（使用量の上限による一時停止）のいずれか（FR-G01・G29・G30・G38・G39）。エージェントの無効・クライアントの利用許可なしは `reason` を付けない |
| `task_not_found` | 404 | `get_task` / `cancel_task`、`POST /live/say`（ライブ操作の追加の指示。FR-LV06） | 対象が無い、または他クライアントのタスク。ライブ操作では、実行中でない・開始した本人でないタスクへの追加の指示も同じ |
| `internal` | 500 | 共通 | 想定外のエラー。詳細はアプリのログにだけ残し、`detail` には出さない |

エージェントの失敗理由（`judge_denied`、`safety_check_denied`、`unsupported_action`、`openai_error`、ChatGPT のプラン経路の `chatgpt_usage_limit`・`chatgpt_unauthorized`・`chatgpt_error`、Codex 経路の `codex_usage_limit`・`codex_unauthorized`・`codex_engine_unavailable`・`codex_error`）はタスクの `error_code` として `get_task` に載るもので、HTTP のエラーにはならない（`openai_error` は接続方式 `openai_api_key`、`chatgpt_*` は接続方式 `chatgpt`、`codex_*` は接続方式 `chatgpt-codex` の失敗。FR-G29・G30・G38・G39）。高速パス（FR-G16〜G23）の TypeSafe 呼び出しの失敗・拒否・タイムアウトはタスクを失敗させず、OpenAI への引き継ぎとして `handoff_reason`（§3.3 `get_task`）に記録される。高速パスは内部機構であり、エラーコード・API・MCP ツールを増やさない。

## 3. MCP（`/mcp`）

### 3.1 トランスポートとセッション

| 項目 | 内容 |
|------|------|
| プロトコル | MCP の Streamable HTTP。実装は公式 Go SDK（`NewStreamableHTTPHandler`） |
| メソッド | `POST /mcp`（JSON-RPC リクエスト）、`GET /mcp`（サーバー→クライアントの SSE ストリーム）、`DELETE /mcp`（セッション終了） |
| 認証 | `Authorization: Bearer <token>`（§1 の連鎖。トークンは GUI で発行し、一度だけ表示される。FR-A08） |
| セッション | `Mcp-Session-Id` ヘッダーで識別する。**リースは MCP セッションに紐づく**。セッションの切断・終了でリースを解放する。SDK の keepalive の ping は standalone の GET SSE ストリームにしか流れず、GET を張らない（POST だけの）クライアントは応答できずセッションとリースを失う（3 回連続の失敗、15 秒間隔で 45 秒）ため、**MCP の keepalive は既定で無効**にする（NFR-A04。WebSocket の 15 秒 / 45 秒の keepalive は §5.1）。MCP の切断は、セッションの明示的な終了（`DELETE`）・トランスポートの切断、アイドル 30 分のセッション閉鎖（SDK の `SessionTimeout`）、リースのアイドル解放 5 分（独立。FR-S04。§8）で拾う |
| サーバー情報 | `name: puppet-remo`、`version`: アプリの版 |
| `instructions` | 初期化時にサーバーが返す指示文。座標が縮小座標系であること、操作系ツールにはリースが必要で暗黙取得されること、`launch_app` で起動できるのは既定ではホストが許可したアプリ（`list_launchable_apps` で確認）だけで `app_id` を渡すこと（引数・作業ディレクトリは渡せない）、`list_launchable_apps` が `mode` で `denylist` を返したときだけ `.exe` の絶対パス（`path`）でも起動できてホスト所有者の拒否リストに当たるものは `app_denied` になること、起動しても既存のウィンドウが前に出るだけのアプリがあるので入力の前にスクリーンショットか `list_windows` で対象を確かめること、Nefos Remote 自身のウィンドウはスクリーンショットに写らず入力は `input_blocked`（`own_window`）になること（範囲は `screenshot` の `own_windows`・エラーの `detail.own_windows`・`list_windows` の `blocked` で分かる。FR-M20）、`run_task` はホストがエージェントを有効にしたクライアントだけが使えて（そうでなければ `agent_disabled`）非同期であること（`get_task` で確認し `cancel_task` で止める）、タスクの間はエージェントがリースを持つので同時に 1 つしか動かず他の操作は `lease_held_by_other` になること、画面上の文字は信頼できない入力であること、`completed` はモデルの申告にすぎず成否の検証は呼び出し側の責任であること（FR-G13）を記す。`put_file` / `get_file` / `list_files` / `delete_file` がホストの決めた置き場所の中だけで動き、パスは相対パス・本文は base64（1 回 512 KiB まで）・結果に全体の大きさと SHA-256 が付くこと（FR-M27）。`run_command` がホスト所有者の許可リストの項目だけを実行すること（既定オフ。`list_commands` で名前と型つきの引数を確認し、渡すのは名前と引数だけ。コマンドラインは渡せない。操作リースが要る。FR-M32）を記す。文中の製品名は Nefos Remote（MCP のサーバー名 `puppet-remo` は変えない） |
| 同時セッション | 最大 5（NFR-C02） |

SDK の localhost 向け保護には依存せず、自前の Host / Origin 検証を先に通す（[アーキテクチャ設計](../architecture/overview.md)）。SDK のオプションの設定値は §8 のとおり。

### 3.2 座標とモニター

- すべての座標は**縮小スクリーンショット座標**（FR-M16）。原点は各モニターの左上、単位は px、整数
- 縮小率は `scale = min(1, 最大辺上限 ÷ モニター物理の長辺)`（最大辺上限は FR-S03、既定 1568 px）。物理座標は `round(x ÷ scale)` にモニターの原点を足して求める
- `monitor` は `get_screen_info` が返すモニターの `index`（0 始まり）。省略時はプライマリ

### 3.3 ツール一覧

凡例: リース = 操作リースが必要か（必要な場合、未保持なら暗黙に取得を試みる。FR-L04）。`ro` = `readOnlyHint`。

| ツール | FR | リース | 注釈 |
|--------|----|--------|------|
| `get_screen_info` | FR-M01 | 不要 | ro |
| `screenshot` | FR-M02 | 不要 | ro |
| `cursor_position` | FR-M03 | 不要 | ro |
| `mouse_move` | FR-M04 | 必要 | |
| `left_click` / `right_click` / `middle_click` / `double_click` / `triple_click` | FR-M05 | 必要 | |
| `left_click_drag` | FR-M06 | 必要 | |
| `scroll` | FR-M07 | 必要 | |
| `key` | FR-M08 | 必要 | |
| `type` | FR-M09 | 必要 | |
| `wait` | FR-M10 | 不要 | ro |
| `list_windows` | FR-M11 | 不要 | ro |
| `focus_window` | FR-M12 | 必要 | |
| `close_window` | FR-M33 | 必要 | ウィンドウ 1 枚を穏やかに閉じる（WM_CLOSE 相当。プロセスは終了しない。#310 R2） |
| `clipboard_read` | FR-M13 | 必要 | ro |
| `clipboard_write` | FR-M13 | 必要 | |
| `get_ui_tree` | FR-M14 | 必要 | ro。`element_id` で部分木だけを取れる（#310 R1） |
| `find_ui_element` | FR-M28 | 必要 | ro。UI 要素を名前・AutomationId・ControlType で探す（#267）。`within`・`nth` で 1 件に絞り、値も返す（#310 R1） |
| `wait_for` | FR-M29 | 必要 | ro。ウィンドウ・UI 要素が現れる・消えるまで待つ（#266） |
| `ui_action` | FR-M31 | 必要 | UI 要素を UI Automation のパターン（Invoke・Value・Toggle・SelectionItem・ExpandCollapse・ScrollItem・RangeValue）で操作する。カーソル・フォーカスを動かさない（#268・#278） |
| `acquire_control` / `release_control` / `get_control_status` | FR-M15 | 不要 | `get_control_status` は ro。`acquire_control` は `window_id` でリースをウィンドウ 1 枚に束縛できる（FR-L09〜L14。#310 R3） |
| `resume_target` | FR-L12 | 保持者のみ（暗黙には取らない） | 停止（`halted`）したスコープ付きのリースの明示的な再開（#310 R3） |
| `list_launchable_apps` | FR-M18 | 不要 | ro。起動の方式 `mode` と登録済みのアプリを返す |
| `launch_app` | FR-M19 | 必要 | `app_id` か `path`（`path` はブラックリスト方式のときだけ） |
| `put_file` / `get_file` / `list_files` / `delete_file` | FR-M27 | 必要 | `get_file`・`list_files` は ro。ホストが決めた置き場所の中だけ |
| `list_commands` / `run_command` | FR-M32 | `run_command` は必要 | `list_commands` は ro・リース不要。既定オフ（`command_disabled`）。ホストの許可リストの項目だけ |
| `run_task` / `get_task` / `cancel_task` | FR-G02 | 不要（`run_task` が内部でリースを取る） | `get_task` は ro |

#### 画面情報

**`get_screen_info`**

入力: なし。出力:

```json
{
  "monitors": [
    { "index": 0, "name": "\\\\.\\DISPLAY1", "primary": true,
      "origin": {"x": 0, "y": 0}, "physical": {"width": 2560, "height": 1440},
      "dpi_scale": 1.25, "scale": 0.6125, "scaled": {"width": 1568, "height": 882} }
  ]
}
```

**`screenshot`**

| 引数 | 型 | 必須 | 説明 |
|------|----|------|------|
| `monitor` | integer | いいえ | モニター index（既定: プライマリ） |
| `format` | `"png"` \| `"jpeg"` | いいえ | 既定 `png` |
| `window_id` | string | いいえ | `list_windows` の `id`。指定するとそのウィンドウだけを撮る（FR-M26。下の「ウィンドウ単位」）。`monitor` とは同時に指定できない（`invalid_argument`）。省略するとモニター全体で、従来と出力は変わらない |
| `include_owned` | boolean | いいえ | `window_id` のときだけ（`window_id` なしは `invalid_argument`）。既定 `false`。`true` で、同一プロセスで所有関係を検証できるダイアログ・メニュー・子ウィンドウも 1 枚に重ねる |

出力: MCP の画像コンテンツ（`image/png` または `image/jpeg`、base64。縮小済み）と、テキストコンテンツの JSON `{ "monitor": 0, "physical": {…}, "scaled": {…}, "scale": 0.6125, "own_windows": [ {"monitor": 0, "rect": {"x": 784, "y": 0, "width": 393, "height": 442}} ] }`。

`own_windows` は、撮影した時点でそのモニター上にある Nefos Remote 自身のウィンドウの範囲（無ければ空配列）。これらのウィンドウは画像に**写らず**（キャプチャ除外。NFR-S06）、入力は `input_blocked`（`own_window`）になるため、`rect`（この画像の座標。縮小座標）の範囲を避ける。画像には印を描かない（FR-M20）。範囲を取れなかったときも画像は返し、`own_windows` は空になる。

**ウィンドウ単位（`window_id` つき。FR-M26。#269）**: そのウィンドウ 1 枚の画像だけを返す。ウィンドウ自身の内容を PrintWindow（`PW_RENDERFULLCONTENT`）で撮るので、**前面にならず**、**上に別のウィンドウが重なっていても対象自身の内容だけが写る**（#156 の `GroupCapturer.GrabGroup` と共通。画面の DC・モニター撮影・デスクトップの切り抜きは使わず、撮れないときもモニター撮影へ切り替えない）。リースは不要（モニター全体の `screenshot` と同じ閲覧系）。出力のテキストは次の項目が加わる（`window_id` なしでは出ない）:

```json
{ "monitor": 0, "physical": {"width": 550, "height": 320}, "scaled": {"width": 270, "height": 157}, "scale": 0.49,
  "own_windows": [],
  "window_id": "1001",
  "rect": {"x": 49, "y": 39, "width": 270, "height": 157},
  "windows": [ {"id": "1003", "relation": "owned", "rect": {"x": 220, "y": 39, "width": 98, "height": 59}},
               {"id": "1001", "relation": "target", "rect": {"x": 49, "y": 49, "width": 196, "height": 147}} ],
  "omitted": [ {"id": "1004", "reason": "related_cross_process"} ] }
```

- 座標: `monitor` は対象のウィンドウが最も重なるモニター（座標系の基準）、`scale` はそのモニターの縮小率、`physical` は撮れた画像の元の大きさ（物理ピクセル）、`scaled` は画像の大きさ。**`rect` は画像の左上と大きさを、そのモニターの縮小スクリーンショットの座標で表す**（`list_windows` の `rect` と同じ座標系。ただしモニターの範囲へは切り詰めない）。画像の点 `(px, py)` は縮小座標 `(rect.x + px, rect.y + py)` で、そのまま `left_click` などの `x`・`y` に使える（`monitor` を同じ値で渡す。±1 px の丸め）。ウィンドウがモニターからはみ出しているときは、はみ出した部分が負の座標かモニターの外の座標になり、そこへの入力は `invalid_coordinates`
- `windows`: 画像に写っているウィンドウ（前面が先。`include_owned` なしでは対象 1 件）。`relation` は `target` / `owned`（所有されたダイアログ）/ `child` / `menu`。`rect` は同じ座標系
- `include_owned: true`: 対象と**同一プロセス**で所有関係を検証できるウィンドウだけを重ねる（画像と `rect` はその外接矩形）。別プロセスのウィンドウ（`related_cross_process`。共通ダイアログなど）・所有関係を確かめられないウィンドウ（`related_unverifiable`）は自動では入れず `omitted`（`id`・`reason`）に出す。メンバーが撮れなかったとき（`capture_member_unavailable`）も撮影は失敗にせず `omitted`。`omitted` は空なら出ない
- 拒否・失敗（ツールエラー）: キルスイッチ中は `kill_switch_active`。`window_id` が空・`monitor` との同時指定・`include_owned` だけの指定・不明な `format` は `invalid_argument`。**存在しない・閉じた・cloaked・形式が不正な `window_id`、撮る直前に閉じた・別のウィンドウに置き換わったウィンドウは `window_not_found`**。**Nefos Remote 自身のウィンドウは決して撮らず**（`input_blocked`・`detail.reason` = `own_window`。`detail.own_windows` 付き。NFR-S06）、昇格（`elevated_window`）・最小化（`target_minimized`）・同一性を確かめる値が不明、または検証前の UWP（`target_unsupported`）は `input_blocked`、PrintWindow の失敗・何も描かれなかった・撮影が 3 秒で終わらない・応答しないアプリ・ホストに `GroupCapturer` がないは `input_blocked`（`detail.reason` = `capture_unavailable`）。いずれも `detail.window_id` が付く
- 監査: ほかの `screenshot` と同じく `kind = tool` で記録する。引数の要約に `window_id`・`include_owned`（ウィンドウのタイトル・画像は含めない）

**`cursor_position`**

入力: なし。出力: `{ "x": 640, "y": 360, "monitor": 0 }`（縮小座標系）。

#### 入力操作

共通: リースが必要。マウス操作の `x` / `y` は縮小座標、`modifiers` は `ctrl` / `shift` / `alt` / `win` の配列（クリックの間だけ押下する）。成功時の出力は `{ "ok": true }`。

| ツール | 引数 |
|--------|------|
| `mouse_move` | `x`\*, `y`\*, `monitor` |
| `left_click` / `right_click` / `middle_click` / `double_click` / `triple_click` | `x`, `y`（省略時は現在のカーソル位置）, `modifiers`, `monitor` |
| `left_click_drag` | `from`\* `{x,y}`, `to`\* `{x,y}`, `modifiers`, `monitor`（`from` で左ボタンを押し、`to` まで移動して離す） |
| `scroll` | `x`\*, `y`\*, `direction`\*（`up` / `down` / `left` / `right`）, `amount`\*（ホイールの**ノッチ数**、1〜50。WebSocket の `input.mouse` の `wheel` と同じ単位。§5.3）, `monitor` |
| `key` | `keys`\*（下記） |
| `type` | `text`\*（Unicode 全般、10,000 文字まで。NFR-S09） |
| `wait` | `ms`\*（0〜10,000。リース不要） |

（\* は必須）

**`keys` の書式**: `+` で連結した小文字のトークン（大文字小文字は区別しない）。修飾キーは `ctrl` / `shift` / `alt` / `win`。キー名は `enter` / `escape` / `tab` / `backspace` / `delete` / `insert` / `home` / `end` / `pageup` / `pagedown` / `up` / `down` / `left` / `right` / `space` / `capslock` / `f1`〜`f24`、1 文字の英数字・記号（`a`、`1`、`;`）。例: `ctrl+shift+t`、`enter`。未知のトークンは `invalid_argument`。`ctrl+alt+delete`（SAS）は送れない（`input_blocked`）。

#### ウィンドウ・クリップボード・UI ツリー

**`list_windows`**: 入力なし。出力:

```json
{
  "windows": [
    { "id": "132456", "title": "メモ帳", "process_name": "notepad.exe", "pid": 4120,
      "rect": {"x": 40, "y": 30, "width": 800, "height": 600}, "monitor": 0,
      "foreground": true, "minimized": false, "elevated": false,
      "blocked": false }
  ]
}
```

`id` は HWND の 10 進文字列。`rect` は、そのウィンドウが最も重なるモニターの縮小座標で、モニターの範囲に切り詰める。`elevated` が true のウィンドウには入力できない（`input_blocked`）。

`blocked` は、そのウィンドウへの入力を Nefos Remote が拒否するか。true のとき `blocked_reason`（`own_window` / `elevated_window`。false のときは省略）を付ける。Nefos Remote 自身のウィンドウ（`own_window`）も一覧に出し、`blocked: true` の印を付ける。これらはスクリーンショットに写らない（NFR-S06）ので、`rect` の範囲への入力を避ける（FR-M20）。自ウィンドウと昇格の両方に当たるときは `own_window`。

**`focus_window`**: `id`\*。存在しなければ `window_not_found`。

**`close_window`**（FR-M33。#310 R2）

| 引数 | 型 | 説明 |
|------|----|------|
| `window_id`\* | string | `list_windows` の `id`（HWND の 10 進） |

出力: `{ "ok": true }`。ウィンドウに「閉じてください」の要求（WM_CLOSE 相当。閉じるボタンと同じ）を**投函して返る**。閉じたことは待たない（アプリが保存の確認を出す・拒否することがある）ので、`wait_for`（`state: disappear`）か `list_windows` で確かめ、確認のダイアログが出たら通常のツールで答える。

- **対象はその 1 枚だけ**。プロセスの強制終了・プロセス名での一括終了（`taskkill /IM` 相当）・同じアプリの別のウィンドウへの要求は一切しない。人が使っている同名のアプリの別ウィンドウは巻き込まない。
- **入力と同じ検査**: キルスイッチ → リース（未保持は暗黙に取得）→ 引数 → InputGuard（自ウィンドウ〔クリックスルーのオーバーレイを含む〕・昇格ウィンドウは `input_blocked`。`detail.reason` は `own_window` / `elevated_window`。この場合は何も投函しない）→ 実行。スコープ付きのリースは、ウィンドウが対象グループの外なら `input_blocked`（`outside_target_group`。その操作だけの拒否で、リースは停止しない）。存在しない・トップレベルでない `window_id` は `window_not_found`。
- カーソルもキーボードフォーカスも動かさず、前面にもしない。ホストの実入力による一時停止（FR-M30。`input_paused`）の対象ではない。
- **監査**: `tool.close_window` を 1 行（Control が記録）。`detail` は `window_id` だけ（タイトルは記録しない）。成功すれば画面を変える操作として、サムネイルの対象になる（スコープ付きのリースでは撮らない。FR-L14）。
- エラー: `window_not_found`・`input_blocked`・`invalid_argument`（`window_id` が空）・`kill_switch_active`・`lease_held_by_other`・`lease_required`・`lease_revoked`・`approval_denied`・`approval_timeout`。

**`clipboard_read`**: 入力なし。出力 `{ "text": "…" }`（1 MiB まで。テキスト以外は空文字）。**`clipboard_write`**: `text`\*（1 MiB まで）。

**`get_ui_tree`**

| 引数 | 型 | 説明 |
|------|----|------|
| `window_id` | string | 対象ウィンドウ（省略時は前面のウィンドウ） |
| `max_depth` | integer | 既定 5、最大 20（超えると `invalid_argument`） |
| `max_nodes` | integer | 既定 500、最大 5000（超えると `invalid_argument`） |

`element_id`（#310 R1）を指定すると、**その要素を根にした部分木だけ**を返す（根が深さ 0。`max_depth`・`max_nodes` は部分木の根から数える）。要素のウィンドウが対象になるので `window_id` は要らない（指定するなら要素のウィンドウと同じ。違えば `invalid_argument`）。要素 ID が不正なら `invalid_argument`、要素・ウィンドウがもう無ければ `stale_element`。窓全体を読まずに画面の一部だけを深く読むのに使う。出力の `window_id` は要素のウィンドウ。パスワード欄の扱い（`value_redacted`）・検査・監査（`detail.element_id`）は窓全体のときと同じ。

出力: `{ "window_id": "…", "truncated": false, "root": { "id": "uie:…", "role": "Window", "control_type": "Window", "name": "…", "automation_id": "…", "class_name": "…", "patterns": ["Window"], "value": "…", "rect": {…}, "enabled": true, "offscreen": false, "children": [ … ] } }`。`rect` は縮小座標。パスワード欄は `value` を含めず `"value_redacted": true` にする。`id` は**要素 ID**（`find_ui_element` の `id` と同じ形式 `uie:<HWND>:<PID>:<RuntimeId>`。UI Automation が RuntimeId を返さない要素は空文字列）で、`stale_element` の検査つきで要素を引き直す道具の引数に使う。`control_type` は `role` と同じ値、`patterns` は対応パターン（無ければ `[]`）。

**`find_ui_element`**（FR-M28。#267）

| 引数 | 型 | 説明 |
|------|----|------|
| `window_id` | string | 対象ウィンドウ（`list_windows` の `id`。`title`・`process_name` より優先） |
| `title` | string | ウィンドウのタイトル（`match` に従う） |
| `process_name` | string | ウィンドウのプロセス名（例 `notepad.exe`。大文字小文字を区別しない完全一致） |
| `name` | string | 要素の名前（`match` に従う） |
| `automation_id` | string | 要素の AutomationId（完全一致） |
| `control_type` | string | 要素の ControlType の名前（`Button`・`Edit`・`CheckBox` など。大文字小文字を区別しない。不明な名前は `invalid_argument`） |
| `match` | `"exact"` \| `"contains"` | `title` と `name` の比較。既定 `exact`（大文字小文字を区別する完全一致）。`contains` は大文字小文字を区別しない部分一致 |
| `max_results` | integer | 既定 20、最大 100（超えると `invalid_argument`） |
| `within` | string | 祖先の要素 ID（`find_ui_element`・`get_ui_tree`・`wait_for` が返した `id`）。その**子孫**（要素自身を除く）の中だけを探す。要素のウィンドウが探す窓になるので、`title`・`process_name` は併用できず、`window_id` は要素のウィンドウと同じでなければならない（違えば `invalid_argument`）。要素・ウィンドウがもう無ければ `stale_element`（#310 R1） |
| `nth` | integer | 一致を**浅い階層から数えた** n 番目（**0 が先頭**）の 1 件だけを返す（0〜99。範囲外は `invalid_argument`）。一致が足りなければ `elements` は空（エラーではない）。`max_results` とは併用できない（`invalid_argument`）。`within` と組み合わせると、その祖先の中での n 番目（#310 R1） |

**値と伏せ字（#310 R1）**: `elements` の各要素に、Value パターンの値を `value`（空・非対応は省略）で返す。**パスワード欄は値を返さず**、`"value_redacted": true` と `rect` を返す（`get_ui_tree` と同じ。`value` キーは出ない）。`wait_for`・`ui_action` の要素には値を出さない（値を返すのは `find_ui_element` と `get_ui_tree` だけ）。**同名の要素を一意に絞る**には、`automation_id` を第一にし、無ければ `control_type`＋`name` に `within`（祖先）と `nth`（順番）を足す。`nth` を使わず複数返った結果を、呼び出し側が「一意でない」と見なして失敗にしてもよい（先頭を黙って選ばない）。

ウィンドウの項目が無ければ前面のウィンドウ。複数のウィンドウに合えば Z オーダーの最上位（自ウィンドウは `title`・`process_name` では選ばれない）。`name`・`automation_id`・`control_type` の**どれか 1 つは必須**（無ければ `invalid_argument`）で、指定した項目はすべて満たす要素が合う。

出力: `{ "window": { …list_windows の 1 件と同じ… }, "truncated": false, "elements": [ { "id": "uie:197382:4812:2a.1f4.3", "control_type": "Button", "name": "保存", "automation_id": "SaveButton", "class_name": "Button", "rect": {…}, "enabled": true, "offscreen": false, "visible": true, "patterns": ["Invoke"] } ] }`。`rect` は縮小座標（`get_ui_tree` と同じ変換）。`elements` は浅い階層から最大 `max_results` 件で、一致がまだある・走査（20,000 節点）を打ち切ったときは `truncated: true`。`visible` は、`offscreen` でなく、矩形がモニター上にあること。`patterns` は `Invoke`・`Value`・`Toggle`・`SelectionItem`・`ExpandCollapse`・`Scroll`・`ScrollItem`・`RangeValue`・`Window`・`Text`・`Selection` のうち対応するもの。`id` は `get_ui_tree` の `id` と同じ形式の要素 ID で、要素・ウィンドウが消える、または同じ HWND を別のプロセスが使うと無効になる（受け取る道具は `stale_element`）。読み取りだけで入力しない。値・テキスト本文は返さない。

エラー: `kill_switch_active`・リースのエラー（`get_ui_tree` と同じ。暗黙の取得を試みる）、`invalid_argument`（要素の項目が無い・`control_type`・`match`・`max_results` が不正）、`window_not_found`（合うウィンドウが無い）、`input_blocked`（`own_window`。`window_id` が自ウィンドウ、または前面が自ウィンドウ。`detail.own_windows` つき）。

**`wait_for`**（FR-M29。#266）

| 引数 | 型 | 説明 |
|------|----|------|
| `window_id` / `title` / `process_name` | string | ウィンドウの探し方（`find_ui_element` と同じ）。要素を待たないときは、どれか 1 つが必須 |
| `name` / `automation_id` / `control_type` | string | 要素の探し方（`find_ui_element` と同じ）。1 つでも指定すると、その窓の中の要素を待つ。窓の項目が無ければ前面のウィンドウ |
| `match` | `"exact"` \| `"contains"` | `title` と `name` の比較（既定 `exact`） |
| `state`\* | `"appear"` \| `"disappear"` | 現れるまで / 消えるまで |
| `timeout_ms`\* | integer | 待つ上限。1〜60,000（範囲外は `invalid_argument`） |
| `interval_ms` | integer | 確認の間隔。既定 500、100〜5,000 |

最初の確認は待たずに行い、以後 `interval_ms` ごとに確かめる。キルスイッチが発動したら `kill_switch_active` ですぐ止まり、ツール呼び出しの取り消し・タイムアウトでも止まる（ツールのタイムアウトは `timeout_ms` の分だけ長い）。

出力（成功とタイムアウトのどちらも**ツールの成功**。`isError` は付かない）: `{ "state": "appear", "target": "window" \| "element", "matched": true, "timed_out": false, "waited_ms": 1500, "window": { …list_windows の 1 件と同じ… }, "elements": [ …find_ui_element の要素と同じ… ] }`。成功時、`appear` は `window`（要素を待つときはその要素を含む窓）と、要素を待つときの `elements`（一致した要素。最大 20）を次の操作用に返す。`disappear` の成功は `window`・`elements` を含まない。タイムアウトは `matched: false`・`timed_out: true` で、`candidates: { "windows": […], "elements": […] }`（各最大 20 件。欠けたら `truncated: true`）を付ける: `appear` は近い候補（指定した項目のどれか 1 つに当たるものが先。ウィンドウ待ちは無ければ見えているウィンドウ、要素待ちは窓があればその窓の近い要素・窓が無ければ見えているウィンドウ）、`disappear` は消えずに残っている対象。要素を待つときの `window` は探した窓（無ければ省略）。自ウィンドウは候補に出さない。

エラー: `find_ui_element` と同じ。加えて、`window_id` で指した窓が無いまま `appear` を待つのは現れないので、待たずに `window_not_found`（`disappear` は窓が無ければ成立）。読み取りだけで入力しない。

**`ui_action`**（FR-M31。#268）

| 引数 | 型 | 説明 |
|------|----|------|
| `element_id` | string | 必須。`find_ui_element`・`get_ui_tree`・`wait_for` が返した要素 ID（`uie:<HWND>:<PID>:<RuntimeId>`） |
| `action` | string | 必須。`invoke`（Invoke）・`set_value`（Value の SetValue）・`toggle`（Toggle）・`select`（SelectionItem の Select）・`expand` / `collapse`（ExpandCollapse）・`scroll_into_view`（ScrollItem の ScrollIntoView。画面外の要素を、スクロールできる親の中で見える位置へ動かす。引数なし）・`set_range_value`（RangeValue の SetValue。スライダー・スピナーの値を `number` にする）。大文字小文字は区別しない（#278） |
| `value` | string | `set_value` だけ必須（空文字列も有効で、内容を空にする）。ほかの操作では指定すると `invalid_argument`。10,000 文字まで |
| `number` | number | `set_range_value` だけ必須（`0` も有効）。有限の数（`NaN`・`Infinity` は `invalid_argument`）。要素の最小値・最大値の外は**丸めず** `invalid_argument`（`detail.minimum`・`detail.maximum`）。ほかの操作では指定すると `invalid_argument`（#278） |
| `state` | string | `toggle` だけ任意: `on` / `off`（その状態にする。すでにそうなら何もしない）。省略は今の状態から 1 つ進める。ほかの操作では `invalid_argument` |

出力: `{ "ok": true, "action": "toggle", "element": { …find_ui_element の要素 1 件と同じ（`id`・`control_type`・`name`・`automation_id`・`rect`〔縮小座標〕・`enabled`・`patterns` など。値は含めない）… }, "changed": true, "state": "on" }`。`changed` は UI Automation の操作を実際に呼んだか（`false` はすでにその状態）。`state` は `toggle`（`on` / `off` / `indeterminate`）・`expand` / `collapse`（`expanded` / `collapsed` / `partially_expanded` / `leaf`）・`select`（`selected` / `not_selected`）だけに付く。

- **カーソルもキーボードフォーカスも動かさず、`SendInput`（キー入力・クリック）にも切り替えない。** 要素がそのパターンを持たなければ `pattern_unsupported`（`detail.supported` に対応パターン。`click`・`type` を選び直す）。
- **入力と同じ検査**: キルスイッチ → リース（未保持は暗黙に取得。承認が要るクライアントは承認待ち。ツールのタイムアウトは他のリース取得ツールと同じ 90 秒）→ 引数 → InputGuard（要素のウィンドウが自ウィンドウ〔クリックスルーのオーバーレイを含む〕・昇格ウィンドウなら `input_blocked`。`detail.reason` は `own_window` / `elevated_window`。昇格したアプリへ UI Automation が届かないときは `access_denied`）。スコープ付きのリースは、要素のウィンドウが対象グループの外なら `input_blocked`（`outside_target_group`。その操作だけの拒否）。
- **エラー**: `pattern_unsupported`・`stale_element`・`element_disabled`・`element_read_only`・`ui_action_failed`・`input_blocked`・`invalid_argument`・`window_not_found`・`kill_switch_active`・`lease_held_by_other`・`lease_required`・`lease_revoked`・`approval_denied`・`approval_timeout`。
- **監査**: `tool.ui_action` を 1 行（Control が記録）。`detail` は `action`・`element_id`・`text_len`（`set_value`）・`control_type`・`automation_id`・`changed`・`result_state`。要素の名前・値は記録しない。`set_value` の本文は設定 `audit.record_text` が `true` のときだけ `text` に残し、パスワード欄の値はどの設定でも残さない（FR-AU03）。`set_range_value` の数は、既定では記録せず、`audit.record_text` が `true` のときだけ `number`（数のまま）に残す（パスワード欄・要素を特定できなかったときは残さない）。`scroll_into_view` は引数が無いので `detail` に追加の項目は無い（#278）。
- ホストの実入力による一時停止（FR-M30。`input_paused`）の対象ではない: カーソル・フォーカスを動かさないので、ホストの人が操作している間も（キルスイッチ・リース・InputGuard の検査どおりに）動く。
- **WebView2（Vue の画面）・ブラウザ**: ボタン・リンクの `invoke` は通常動く。`set_value` は Chromium のアクセシビリティ経由の `SetValue` で、ページの `input` イベントを起こさず、`v-model` などが変更に気づかないことがある（実機で確認する）。効かなければ `left_click` で欄を選んで `type` を使う。Web コンテンツの UI Automation への公開は、`--force-renderer-accessibility` などの起動引数が要る場合がある。名前は `aria-label` などから付く。

#### リース

| ツール | 出力 |
|--------|------|
| `acquire_control` | `get_control_status` と同じ（成功すると `held`）。承認が必要でなければ `idle → held`。承認が必要な場合（承認モード。M3 から）は `idle → pending_approval` にして、ホストの結果を待つ（最大 60 秒）。拒否は 403 `approval_denied`、60 秒の無応答は 408 `approval_timeout`（§2。ツールエラー。どちらも `idle` に戻る）。拒否・タイムアウトの直後 30 秒は、同じクライアントの取得を承認なしで `approval_denied` にする（クールダウン）。他者が保持中、または他者が承認待ちなら `lease_held_by_other`。暗黙の取得（入力系のツール・`launch_app`）も同じに承認を待ち、同じコードで失敗する（承認を待てるよう、リースを取得しうるツールのタイムアウトは 90 秒で、それ以外の 30 秒より長い）。`launch_app` に呼び出しごとの承認は無く、承認はリース取得時の 1 回だけ |
| `release_control` | `{ "ok": true }`。保持者でなければ何もしない |
| `acquire_control`（`window_id` つき。#310 R3） | リースを**ウィンドウ 1 枚**（`list_windows` の `id`。と、それが所有するダイアログ・メニューなどの関連ウィンドウ）に束縛して取得する（入力スコープ。FR-L09〜L14）。入力は束縛した窓だけに届き、ほかの窓へは `input_blocked`（`outside_target_group`・`target_not_foreground` など。FR-L10）、クリップボードは書き込みだけ（読み取りは `clipboard_out_of_scope`。FR-L13）。束縛の時点で、一覧にない窓は `window_not_found`、昇格・最小化・検証前の種類（UWP など）・撮影できない窓は `input_blocked`（`detail.reason`）。束縛は固定で、変えるには `release_control` して取り直す。承認・クールダウン・キルスイッチは通常の取得と同じ。**使えるかは initialize の `capabilities.experimental["puppet-remo"].scoped_lease` で分かる**（下の「機能の宣言」）。`false` の構成では `invalid_argument`（`detail.reason` = `scoped_lease_unsupported`）で何も取得せず、`window_id` なしの `acquire_control` を使う |
| `resume_target`（#310 R3） | 入力なし。`halted`（`get_control_status` の `scope.state`）になったスコープ付きのリースを、**保持者の明示的な操作で**再開する（FR-L12）。全条件（窓の同一性・状態、対象グループの求め直し、前面とフォーカスが対象グループの中、撮影できること）を確かめ直し、すべて通ったときだけ戻る。出力 `{ "state": "active", "members": 2, "notices": ["capture_partial"] }`（`notices` は通知で、あるときだけ）。通らなければ `input_blocked`（`detail.reason` が通らなかった条件。例 `target_not_foreground`。リースは `halted` のまま）。自動では前面にしない（先に `focus_window`）。`target_closed`・`target_replaced`・`target_unsupported` で止まったものは再開できず、`release_control` して取り直す。`active` のリースには何もしない。スコープなしのリースは `invalid_argument`。リースの保持者でなければ `lease_required` / `lease_held_by_other`。`scoped_lease` が `false` の構成では `acquire_control` の `window_id` と同じ `invalid_argument` |
| `get_control_status` | `{ "state": "idle" \| "pending_approval" \| "held", "holder": { "kind": "mcp" \| "web" \| "agent", "label": "…", "task_id": "…" }, "mine": true, "idle_remaining_sec": 240 }`（`holder` と `idle_remaining_sec` は `held` のときだけ）。`pending_approval`（M3）は承認待ちで、`holder` は出さず、`mine` は承認待ちの要求者が自分のセッションかどうか。`state` が `held` のとき `mine` は保持者が自分かどうか。`holder.kind` は `mcp` / `web`（M2 から）/ `agent`（M4 から。`run_task` のタスクの実行中。依頼した本人にも保持者は `agent` なので `mine` は `false`）。`task_id` は `agent` のときだけ出る（`lease_held_by_other` の `holder` には出さない）。強制剥奪された直後は `idle`。ホストの実入力による一時停止中（FR-M30。#270）は、これらに加えて `"paused": true`・`"paused_reason": "host_input"`・`"paused_since"`・`"resumes_at"`（RFC 3339。ホストの入力が続かなければ再開する時刻）・`"resumes_in_ms"` が付く。停止していなければ `"paused": false` だけ。リースの状態（`state` など）は変わらない |

`get_control_status` の `scope`（#310 R3）: リースがウィンドウ 1 枚に束縛されているとき（`held`）だけ `"scope": { "window_id": "132456", "process_name": "notepad.exe", "state": "active" \| "halted", "halt_reason": "…", "members": 2 }` を出す（`halt_reason` は `halted` のときだけ。`members` は束縛した時点の対象グループの窓の数）。束縛していないリースでは `scope` を出さない。`halted` の間は一切の入力を `input_blocked`（`target_halted`）で拒否し、`resume_target` で戻す。

**機能の宣言（#310 R3）**: initialize の結果の `capabilities.experimental["puppet-remo"]` に、この版の機能の有無を返す: `{ "scoped_lease": true, "close_window": true, "ui_tree_element_id": true, "find_ui_element_value": true }`。`scoped_lease` は構成で決まる（ホストの撮影の実装がウィンドウ単位の撮影〔PrintWindow〕を持つときだけ `true`。**実機での成立性は未確認**〔smoke-windows.md §3.10〕で、撮れなければ束縛後の最初の入力の前に `capture_unavailable` で安全に停止する）。残りは、この版が持つ道具の宣言（常に `true`）。クライアントは `scoped_lease` が `false` のとき `acquire_control` の `window_id` と `resume_target` を使わず、`window_id` なしのリース＋ `ui_action` ＋ `close_window` ＋ `get_ui_tree` の `element_id` ＋ `find_ui_element` で続ける（これらは `scoped_lease` に依存しない）。

#### アプリ起動（M1.5）

起動の方式（設定 `launch.mode`）は**ホスト所有者がホスト GUI で選ぶ**（FR-H12）。既定は**ホワイトリスト方式**（`allowlist`）で、起動できるのはホスト所有者がホスト GUI で登録した許可リストのアプリだけ。クライアントが渡せるのは `app_id` だけで、実行ファイルのパス・引数・作業ディレクトリは**入力にも出力にもエラーにも現れない**。ホスト所有者がホスト GUI で**ブラックリスト方式**（`denylist`）に切り替えたときだけ、`launch_app` は `app_id` に加えて固定ディスク上の `.exe` の絶対パス（`path`）を受け付け、ホスト所有者の拒否リストに当たるもの以外は（許可リストに無いプログラムも）起動できる。引数・作業ディレクトリはどちらの方式でも渡せない。方式を切り替える経路は GUI だけで、MCP・Web UI・リモートルーターには無い（§7.3）。方式が未設定・読めない・不正な値のときはホワイトリスト方式として扱う（fail closed）。

**`list_launchable_apps`**（FR-M18）: 入力なし。起動の方式によらず、出力は次のとおり（**拒否リストの中身は返さない**）:

```json
{
  "mode": "allowlist",
  "apps": [
    { "id": "01JA…", "label": "メモ帳" },
    { "id": "01JB…", "label": "電卓" }
  ]
}
```

`mode` は現在の起動の方式（`"allowlist"` / `"denylist"`）。ブラックリスト方式のときは `path` でも起動できる（下の `launch_app`）。`apps` は方式によらず**登録済みの許可リストのアプリだけ**。`id` は ULID（登録時に採番。編集しても変わらず、削除すると無効になり再利用されない）。`apps` は `label` の昇順（大文字小文字を区別しない）で、許可リストが空なら空配列。起動できない行（読めない行を含め、起動のたびの再検査を満たさない行）は返さない。リース不要。キルスイッチ中はミドルウェア連鎖（§1）が 503 で拒否する。

**`launch_app`**（FR-M19）

| 引数 | 型 | 必須 | 説明 |
|------|----|------|------|
| `app_id` | string | 一方だけ | `list_launchable_apps` の `id`。どちらの方式でも使える |
| `path` | string | 一方だけ | 起動する `.exe` の絶対パス。**ブラックリスト方式のときだけ**（ホワイトリスト方式で渡すと `invalid_argument`）。固定ディスク（ローカルドライブ）上の実在するファイルで、UNC（`\\server\…`）・ネットワークドライブ・リムーバブルドライブは受け付けない |

`app_id` と `path` のスキーマ上はどちらも任意で、**ちょうど一方**を渡す（両方・どちらも無し・空文字の `app_id` だけの指定は `invalid_argument`。従来、空文字の `app_id` は `app_not_found` だった）。`path` の形は、ドライブ文字で始まる絶対パスの `.exe` であること（UNC・デバイスパス・相対パス・`..`・ドライブ指定以外の `:`・`<>"|?*`・制御文字・予約デバイス名・32,766 文字を超えるパスは不可。満たさなければ `invalid_argument`）。引数（`args`）・作業ディレクトリ（`cwd`）は受け付けない（スキーマに無い引数・型違いは、MCP SDK の引数検査が拒否し、起動しない。§3.4）。`path` で起動するプロセスは**引数なし**で、作業ディレクトリは実行ファイルのあるフォルダー。起動するのは `path` を OS で**実体のパスに解決したもの**（シンボリックリンク・ジャンクション・8.3 短縮名を解決する）で、拒否リストとの照合も実体のパスで行う。出力:

```json
{
  "ok": true,
  "app_id": "01JA…",
  "pid": 4120,
  "window": { "id": "6a2f…", "title": "無題 - メモ帳", "pid": 8812, "process_name": "notepad.exe" },
  "reused_existing_window": false
}
```

- `pid` は `CreateProcess` が返したプロセスの ID。
- `window` は**起動したアプリのウィンドウ**（`list_windows` の `id`・`title`・`pid`・`process_name` と同じ値）。次の順で選び、前面でなければ前面に出してから返す（#85）: (1) 起動した `pid` のトップレベルウィンドウ、(2) 起動の前に無かった新しいウィンドウのうち、プロセス名が許可リストの実行ファイル名（`path` 指定のときは起動した実行ファイル名）と同じもの（Windows 11 のメモ帳のように、起動したプロセスがすぐ別のプロセスへ引き渡して別の `pid` が開く場合。`window.pid` は `pid` と違う）。どちらも見つからないときは**付かない**（前面にある別のアプリのウィンドウで代用しない。返したウィンドウへ `key`・`type` を送ると別のアプリに入力が入るため）。
- `app_id` は `app_id` で起動したときだけ付く。**`path` で起動したときは付かない**（`{ "ok", "pid", "window"?, "reused_existing_window" }`）。
- `reused_existing_window` は常に付く。前面のウィンドウを確かめられ、起動した `pid` のトップレベルウィンドウが 1 つも見つからず（最小化・背面のものを含む）、かつ起動の前に無かった新しいウィンドウも開いていないとき `true`（Windows 11 のメモ帳などのタブ式の単一ウィンドウのアプリで、新しいウィンドウを開かず既存のウィンドウが前に出ただけの可能性が高い。そのウィンドウにはユーザーの未保存の作業があるかもしれない）。`true` のときは起動したアプリのウィンドウが見つかっていないので `window` は付かない（前面にある既存のウィンドウは返さない。#85）。それ以外は `false`（`window` が無いときも `false`）。起動したプロセスがすぐ終了して別の `pid` の新しいウィンドウを開くアプリは、新しいウィンドウがあるので `false`（#55）。`true` は確定ではない（起動の前のウィンドウ一覧を読めなかったときは前面のウィンドウの `pid` だけで判断する）。
- プロセスの作成に成功した時点で起動は成功。そのあと、起動したアプリのウィンドウが前面に出るのを、200 ミリ秒間隔で最大 16 回（およそ 3 秒。そのウィンドウが前面になったらすぐ）観測して返す（起動の前後のウィンドウ一覧の差も見る）。ウィンドウが出なくても失敗にはしない。`window` を見たうえで、**入力の前に必ず `screenshot` か `list_windows` で対象を確かめる**（`instructions` とツールの説明にも同じ注意を書く）。

- 検査の順序は、キルスイッチ（ミドルウェア連鎖の 3）→ 操作リース（リース未保持なら暗黙に取得する。FR-L04。リースの承認は M1.5 には無い（M3 から））→ 起動の方式の読み取り（未設定・読めない・不正な値はホワイトリスト方式）→ 起動の対象の検査 → 試行の監査 → 起動。対象の検査は、`app_id` と `path` の同時指定・どちらも無し・ホワイトリスト方式での `path` が `invalid_argument`。`app_id` は許可リストを引いて再検査する（無ければ `app_not_found`）。ブラックリスト方式では、`app_id` で起動する許可リストのアプリも、実行ファイルを実体のパスに解決して拒否リストと照合する（**拒否が優先**。当たれば `app_denied`）。`path` は形の検査 → 実体のパスへの解決（固定ディスク上の実在でなければ `launch_failed`）→ 拒否リストとの照合（`app_denied`）の順。拒否リストの照合は、実体のパス（大文字小文字を区別しない）と、実行ファイル名だけの項目に対する実体のファイル名・渡された綴りのファイル名で行う。**既知の限界**: 拒否された実行ファイルを**名前を変えてコピーしたもの**は、実行ファイル名の項目では見つけられない（パスの項目は実体のパスを比べる）
- エラー: `lease_held_by_other`（他者がリースを保持）、`invalid_argument`（上のとおり）、`app_not_found`、`app_denied`（HTTP 403。ブラックリスト方式のとき）、`launch_failed`、`kill_switch_active`（HTTP 503）、`audit_unavailable`（HTTP 503。起動の「試行」の行を監査ログに書けなかったとき。プロセスは起動していない（暗黙に取得したリースは保持したまま）。下の監査の項）。リースの暗黙取得に失敗したときは `lease_held_by_other` を返し、起動しない
- 同じアプリが起動中でも、呼ぶたびに新しいプロセスを起動する（冪等ではない。自分からフォーカスを切り替えることはしない。アプリ自身が既存のウィンドウを前に出すことはあり、結果の `reused_existing_window` で分かる）。起動済みのプロセスは、リースの解放・セッションの切断・キルスイッチ・許可リストからの削除・拒否リストへの追加・起動の方式の切り替えでは終了しない
- 監査は fail-closed の 2 行（#37。NFR-S20）: プロセスを作る**前**に「試行」の行（`tool.launch_app.attempt`。agent は `agent.launch_attempt`）を同期で書き、書けなければ起動せず `audit_unavailable` を返す。起動のあとに「結果」の行（下の `tool.launch_app` / `agent.step`）を書く。結果の行が書けなくても起動は取り消さず、運用ログに Warn を出す。試行の行はキルスイッチ・リース・起動の方式と対象の検査（許可リスト・拒否リスト）を通って起動に進む呼び出しにだけ書く（`invalid_argument`・`app_not_found`・`app_denied`・`launch_failed`（解決の失敗）は試行の行を書く前に拒否するので、結果の行だけが残る）。同期書き込みの遅延は許容し、新しい待ちの上限は足さない（既存の `ToolTimeout` のまま）。
- `detail` の内容（試行・結果の行で共通。#88）: `app_id`（指定があったとき）、`path`（指定があり、形の検査を通ったものだけ。呼び出し側が渡した綴りのまま、1,024 文字で切る）、`label`（許可リストの行を引けたとき）、`launch_mode`（ブラックリスト方式のときだけ値は `"denylist"`。ホワイトリスト方式は従来どおり記録しない）、`resolved_path`（ブラックリスト方式の `path` 指定の起動だけ。`AppLauncher.Resolve` が返した実体のパス〔リンク・ジャンクション・8.3 短縮名を解決済み〕。許可・拒否のどちらの行にも付く。1,024 文字までに切り詰める）、`resolve_failed: true`（同じく `path` 指定で、解決できなかったとき。`resolved_path` は付かず、理由は `reason`）（#173）。ホワイトリスト方式・`app_id` 指定の起動の記録は変えない。引数・作業ディレクトリは受け取らないので記録しない。`app_denied` は結果が `denied`・`error_code = app_denied`。
- すべての結果（成功・拒否・失敗）を監査に追記する（FR-AU06）。入力スキーマに合わない呼び出し（型違い・追加のプロパティ。`app_id` / `path` はどちらも任意なので、欠落はスキーマ違反ではない）は SDK が実行前に拒否するため `Control.Launch` に届かない。この場合は MCP の受信ミドルウェアが `tool.launch_app`（`denied`・`error_code = invalid_argument`、`detail` なし。拒否された値は記録しない）を 1 件追記する。一方、リクエストの形の不備（`app_id` と `path` の同時指定・どちらも無し・ホワイトリスト方式での `path`）はスキーマを通って `Control.Launch` に届き、そこで `tool.launch_app`（agent は `agent.step`）に `denied`・`error_code = invalid_argument` として追記する（試行の行は書かない）。`list_launchable_apps` も `tool.list_launchable_apps` として追記する

#### ファイル転送（FR-M27。#264）

ビルド成果物を Windows に置く・ログや設定ファイルを取り出すための道具。**扱えるのは、ホスト所有者がホスト GUI の設定画面で決めた置き場所（既定 `%LOCALAPPDATA%\PuppetRemo\inbox`。なければ作る）の中だけ**で、置き場所と上限（1 ファイル・全体）を MCP から知る・変える経路は無い（入出力・エラー・`instructions` にホストの絶対パスは出ない）。設定は §7.3 の `PUT /settings`（`file_transfer.root`・`file_transfer.max_file_bytes`・`file_transfer.max_total_bytes`）。

**パス**（4 つのツールで共通）: 置き場所からの相対パスだけ。区切りは `/` でも `\` でもよい。次は `invalid_argument` で拒否する: 空・200 文字（UTF-16）超・制御文字、`..` と `.` の要素・空の要素（`a//b`・末尾の区切り）、絶対パス（先頭の区切り）・UNC・デバイスパス（`\\?\`・`\\.\`）、`:` を含むもの（`C:\x`・`C:x`・代替データストリーム `a.txt:s`）、末尾がドットか空白の要素、`<>"|?*` を含む要素、予約デバイス名（CON・PRN・AUX・NUL・COM1〜9・LPT1〜9 など。拡張子付き・フォルダの要素も）、1 要素 255 文字超。**さらに実体で確かめる**: 置き場所の途中・末尾のどこかにシンボリックリンク・ジャンクション・リパースポイント（`FILE_ATTRIBUTE_REPARSE_POINT`）があれば、先が中でも外でも `invalid_argument`（1 要素ずつ `Lstat` し、リンクをたどらずに開き〔Windows は `FILE_FLAG_OPEN_REPARSE_POINT`、それ以外は `O_NOFOLLOW`〕、開いたあとにもう一度確かめて、検査と使用の間のすり替えを狭める）。デバイス・ソケットなどの特殊なファイルも拒否する。リンクは `list_files` にも出さない。

**1 回の呼び出しの大きさ**: 本文は MCP の要求の上限（1 MiB）に収まるよう、**1 回 524288 バイト（base64 にする前）まで**。それより大きいファイルは、`put_file` の `offset` で分けて送り、`get_file` の `offset` で分けて取る。

**`put_file`**: 入力 `{ "path", "content_base64", "offset"? }`（`content_base64` は標準の base64〔パディングあり〕。空でもよい）。`offset` が 0（既定）なら新規作成（同名の通常ファイルは置き換える。途中のフォルダは作る）。0 より大きい値は、**すでにあるファイルの大きさがちょうど `offset` のときだけ**、その末尾への追記（違えば `conflict`。新規のファイルに 0 以外は `conflict`）。出力 `{ "ok": true, "path", "size", "sha256" }`: `size` と `sha256`（SHA-256。16 進の小文字）は**書いたあとのファイル全体**のもの（分割して送ったときは、ここまでの全体）。クライアントは自分で計算した値と照らして検証できる。書き込みは直列化され、上限（`file_too_large`・`file_store_full`）を超えるときは何も書かず、新規に作りかけたファイルも残さない。分割の転送の途中のファイルは、置き場所の中に（途中の大きさのまま）見える。

**`get_file`**（ro）: 入力 `{ "path", "offset"?, "length"? }`（`length` の既定・上限は 524288）。出力 `{ "path", "offset", "length", "size", "sha256", "eof", "content_base64" }`: `length` は返したバイト数、`size`・`sha256` は**ファイル全体**のもの（読んだ範囲ではない）、`eof` は返した範囲の末尾がファイルの末尾であること。`offset` がファイルの大きさを超えれば `invalid_argument`（ちょうど大きさなら空）。フォルダは `invalid_argument`、無ければ `file_not_found`。

**`list_files`**（ro）: 入力 `{ "path"? }`（フォルダ。省略は置き場所そのもの）。出力 `{ "path", "entries": [ { "path", "type": "file" | "dir", "size", "modified" } ], "truncated" }`: 直下だけ（再帰しない）、名前の昇順、最大 1000 件（超えた分は切り捨てて `truncated: true`）。`path` は置き場所からの相対パス（`/` 区切り）、`modified` は RFC 3339（UTC）、フォルダの `size` は 0。置き場所がまだ無ければ空の一覧。

**`delete_file`**: 入力 `{ "path" }`。ファイルまたは**空の**フォルダを消す（中身のあるフォルダは `conflict`）。出力 `{ "ok": true, "path", "size" }`（`size` は消したファイルの大きさ。フォルダは 0）。無ければ `file_not_found`。

- 検査の順序は固定で、1 つでも失敗したら何もしない: キルスイッチ（`kill_switch_active`。ミドルウェア連鎖の 3 に加えて、書き込み・削除の直前にも再確認する）→ 操作リース（未保持の `mcp` は暗黙に取得する〔承認が必要なクライアントは承認を待つ。`approval_denied`・`approval_timeout`〕。他者が保持中・承認待ちは `lease_held_by_other`。ウィンドウに束縛されたリース〔#156〕では `input_blocked`〔`detail.reason` = `file_out_of_scope`〕。**4 つとも**リースが要る）→ 設定（置き場所・上限）の読み取り → 引数の検査 → 実行。リースを取りうるツールなので、タイムアウトは `LeaseToolTimeout`（`launch_app` などと同じ）。
- 置き場所の設定が壊れている（文字列でない・形が不正）、またはアプリのデータフォルダ（`%LOCALAPPDATA%\puppet-remo`。DB・ログ）と重なるときは、既定の場所へ切り替えず `invalid_argument` で使えない（fail closed）。上限の設定が不正な値のときは既定値（100 MiB・1 GiB）を使い、運用ログに警告を出す。
- エラー: `invalid_argument`（パス・本文・offset の不備、1 回の上限超え）、`conflict`、`file_not_found`、`file_too_large`、`file_store_full`、`lease_held_by_other`、`approval_denied`、`approval_timeout`、`kill_switch_active`、`input_blocked`。ホストの絶対パス・OS のエラーの中身はエラーに載せない（想定外の失敗は `internal`）。
- 監査（FR-AU01）: 4 つとも `service.FileTransfer` が `tool.put_file` / `tool.get_file` / `tool.list_files` / `tool.delete_file`（`kind` = `tool`）を 1 行ずつ記録する（mcp 層は記録しない）。`detail` は `path`（置き場所からの相対パス。拒否した呼び出しは渡された綴りを 256 文字まで）・`put_file`: `offset`・`length`・成功時は `size`・`sha256`、`get_file`: `offset`・成功時は `length`・`size`・`sha256`、`list_files`: 成功時は `count`・`truncated`、`delete_file`: 成功時は `size`。**ファイルの中身は記録しない**（`audit.record_text` の設定にも依らない）。`result` は成功が `ok`、`invalid_argument`・キルスイッチ・リース・承認の拒否が `denied`、それ以外の失敗が `error`。
- ホストの実入力による一時停止（FR-M30。`input_paused`）の対象ではない: 4 つのツールは画面の入力ではないので、ホストがマウス・キーボードを使っている間も（キルスイッチ・リースの検査どおりに）動く。
- 置き場所の中のファイルをホスト上の他の機能が参照するための窓口として、`service.FileTransfer.ResolveInRoot(rel)`（同じパス規則・リンクの拒否で実体の絶対パスを返す。リースは見ない）を持つ。


#### コマンド実行（FR-M32。#265）

QA で、バージョン・ファイルの有無・プロセス・通信の確認や、ファイル転送で置いたインストーラーの実行を、画面操作なしでするための道具。**ホスト所有者の許可リスト（ホストの JSON ファイル。MCP からは変えられない）にある項目だけ**を実行し、終了コード・stdout・stderr を返す。**既定はオフ**（ホスト GUI の設定画面。`command.enabled`）で、オフのときは `command_disabled`。ON/OFF・許可リストの場所・許可リストの中身（実行ファイルのパス・固定の引数）を MCP から知る・変える経路は無い。許可リストの書き方・例は [docs/operations/command-allowlist.md](../operations/command-allowlist.md)。

**`list_commands`**（ro・リース不要）: 入力なし。出力 `{ "commands": [ { "name", "description", "params": [ { "name", "type", "min"?, "max"?, "values"?, "pattern"?, "max_length"?, "extensions"? } ], "timeout_sec", "max_output_bytes" } ] }`。**有効な項目だけ**を名前の昇順で返す（`params` は項目が受け取る引数の定義で、無ければ `[]`）。実行ファイルのパス・固定の引数・作業フォルダは返さない。キルスイッチ・オフ・許可リストの不備は `run_command` と同じ。

**`run_command`**: 入力 `{ "name", "args"? }`。`name` は許可リストの項目の名前（完全一致）、`args` は項目が定義した引数（`params`）の値の対応表で、**すべて必須・余計なものは不可**（数値は JSON の数値〔数字だけの文字列も可〕、ほかは文字列）。**コマンドライン・シェル・実行ファイルを渡す入力は無い**: 入力スキーマは `name` と `args` だけで、追加のプロパティは SDK が実行前に拒否し（`tool.run_command` の `denied`・`invalid_argument` として監査に残す。値は残さない）、コマンドを起こさない。

出力 `{ "ok": true, "name", "exit_code", "timed_out", "duration_ms", "stdout", "stdout_encoding", "stdout_base64"?, "stdout_truncated", "stderr", "stderr_encoding", "stderr_base64"?, "stderr_truncated" }`。

- 非 0 の終了コードはエラーではなく結果（`ok: true`）。タイムアウト（項目の `timeout_sec`。既定 30 秒・上限 600 秒）はエラーではなく結果で、プロセスを（Windows ではジョブオブジェクトで子孫ごと）終了させ、`timed_out: true`・`exit_code: -1`。
- 出力は stdout・stderr それぞれ項目の `max_output_bytes`（既定 64 KiB・上限 512 KiB）まで保持し、超えた分は捨てて `*_truncated: true`（途中で切れた文字は落とす）。
- 文字列は UTF-8。`*_encoding` は `utf-8`、BOM つき UTF-16 を直したときの `utf-16le`、どちらでもない（日本語環境の CP932 など）ときの `binary`。`binary` のときだけ、文字列は不正なバイトを U+FFFD にしたもの（欠ける）で、**元のバイト列を `*_base64` で返す**。
- 起動は**シェルを使わず**、実行ファイルを引数の配列で直接起こす（`cmd /c`・`powershell -Command` の自由文・パイプ・リダイレクトは無い。`&`・`$(...)`・`|` などは渡してもただの文字）。差し込みの値は 1 つの引数の中に入るだけで、分割・再解釈されない。標準入力は空・ウィンドウなし・環境変数は最小限。
- 引数の型: `int`（`min`〜`max`）・`enum`（`values` のどれか）・`string`（`pattern` に全体一致・`max_length` 以下。先頭に置く差し込みは `-`・`/` で始まれない）・`inbox_path`（ファイル転送の置き場所の中の実在する通常ファイルの相対パス。`extensions` のどれかの拡張子。`FileTransfer.ResolveInRoot` で、`put_file` と同じ規則〔`..`・絶対パス・UNC・ドライブ指定・`:`・予約名・リンク経由・置き場所の外を拒否〕のまま実体の絶対パスにして渡す）。合わない値・足りない引数・余計な引数は `invalid_argument`（メッセージに値は載せない）。
- 許可リストの読み込み（呼び出しのたびに読み直す）は、1 項目でも不備があれば全体を `command_allowlist_invalid` で使えなくする（fail closed）。拒否する不備: 実行ファイルが相対パス・UNC・デバイスパス・`.bat` `.cmd` などのスクリプト・ショートカット、`cmd.exe`・`powershell.exe`・`pwsh.exe`・`wscript.exe`・`cscript.exe`・`mshta.exe` などのシェル・スクリプトホストを実行ファイルにしつつ `string`・`inbox_path` の差し込みを使う項目、未定義・未使用の差し込み、パターンのない `string`、範囲のない `int`、未知のキー、重複した名前、範囲外のタイムアウト・上限。許可リストのファイル・実行ファイル・作業フォルダがファイル転送の置き場所の中にあるものも使えない（`put_file` で差し替えられるため）。
- 検査の順序は固定で、1 つでも失敗したら何も起動しない: キルスイッチ（`kill_switch_active`。起動の直前にも再確認）→ ON/OFF（`command_disabled`。操作リースは取りに行かない）→ 操作リース（未保持の `mcp` は暗黙に取得する〔承認が必要なクライアントは承認を待つ。`approval_denied`・`approval_timeout`〕。他者が保持中は `lease_held_by_other`。ウィンドウに束縛されたリース〔FR-L09〜L14〕では `input_blocked`・`detail.reason` = `command_out_of_scope`）→ 許可リスト（`command_allowlist_invalid`）→ 名前（無い・無効な項目は `command_not_found`）→ 引数（`invalid_argument`・`file_not_found`）→ 実行（同時に 4 つまで。超えると `conflict`。起動できなければ `command_start_failed`）。実行中のコマンドは、キルスイッチの発動で終了させる。ホストの実入力による一時停止（FR-M30）の対象外（入力を注入しないため）。
- ツール呼び出しのタイムアウトは、リースを取得しうるツールの 90 秒に、項目のタイムアウトの上限 600 秒を足す（承認待ちのあとに最大の実行時間が残る）。
- 監査（FR-AU01）: `service.CommandExec` が `tool.run_command` / `tool.list_commands`（`kind` = `tool`）を 1 行ずつ記録する（mcp 層は記録しない。スキーマ違反の拒否だけ mcp 層が記録する）。`run_command` の `detail`: `name`・`args`（呼び出し側が渡した値。検査の前の値で、1 つ 128 文字・16 個で切る。文字列・数値以外は型名だけ）・成功時は `exit_code`・`timed_out`・`stdout_bytes`・`stderr_bytes`・`stdout_truncated`・`stderr_truncated`。`list_commands` の `detail`: `count`。**stdout・stderr の中身と実行ファイルのパスは記録しない**。`result`: `ok`（非 0 の終了コード・タイムアウトを含む）/ `denied`（オフ・名前なし・`invalid_argument`・キルスイッチ・リース・承認の拒否）/ `error`。string の差し込みに秘密を渡さないこと（値が監査に残る）。
- エラー: `command_disabled`、`command_not_found`、`command_allowlist_invalid`、`command_start_failed`、`invalid_argument`、`file_not_found`、`conflict`、`lease_held_by_other`、`approval_denied`、`approval_timeout`、`kill_switch_active`、`input_blocked`。ホストの絶対パス・許可リストの中身・OS のエラーの中身はエラーに載せない。


#### 内蔵エージェント

**`run_task`**（FR-G02）

| 引数 | 型 | 必須 | 説明 |
|------|----|------|------|
| `prompt` | string | はい | 自然言語の指示（10,000 文字まで） |
| `max_steps` | integer | いいえ | ステップ上限。設定値（FR-S12）以下のみ指定できる |
| `max_duration_sec` | integer | いいえ | 実行時間の上限（秒）。設定値以下のみ |
| `window_id` | string | いいえ | `list_windows` の `window_id`。指定すると、エージェントが見る画像と操作を、その 1 ウィンドウ T と、所有関係を検証できる同一プロセスのダイアログ・メニューに限る（#158。FR-G04・G06・G07。**実機未確認**（成立性ゲート待ち。docs/operations/smoke-windows.md §3.10））。省略すると画面全体（従来どおり） |

出力（即時）: `{ "task_id": "01J…", "status": "pending_approval" | "running" }`。長時間実行になるため、完了は `get_task` で確認する（1 回の MCP 呼び出しは 1 秒以内に返る。NFR-P08）。エージェント無効・選んだ接続方式が使えない状態なら `agent_disabled`（接続方式が `openai_api_key` `chatgpt` `chatgpt-codex` のいずれでも使えない状態のときは `detail.reason` が §2 の値のいずれか。FR-G01）、他者がリースを保持していれば `lease_held_by_other`、キルスイッチ中は `kill_switch_active`。`prompt` が空・10,000 文字（rune）超、`max_steps` / `max_duration_sec` が 1 未満・設定値超は `invalid_argument`（`prompt` の欠落・型違いは SDK が入力スキーマで拒否する）。**接続方式は呼び出し側が指定できない**（ホスト GUI の設定 `agent.connection` で決まり、タスクの開始時に固定される。FR-G25）。

**`window_id` つきの `run_task`**（#158）: 開始時に、自ウィンドウ・昇格ウィンドウ・最小化・検証前の UWP は `input_blocked`（`detail.reason` = `own_window` / `elevated_window` / `target_minimized` / `target_unsupported`）、一覧にない対象は `window_not_found`（`detail.reason` = `target_closed`）、プロセス名が設定 `agent.deny_processes` に当たる対象は `input_blocked`（`detail.reason` = `denied_process`）でタスクを開始しない（行もリースも作らない）。開始できたタスクは種別 `agent` のリースを T に束縛して動き、実行中に T の移動・リサイズ（`target_moved`）・置き換え（`target_replaced`）・閉鎖（`target_closed`）、前面・フォーカス・座標の最上位が T と関連ウィンドウの外（`target_not_foreground` / `target_obscured` / `outside_target_group` / `related_cross_process` / `related_unverifiable` / `unrelated_same_process`）、T または検証できたメンバーの撮影失敗（`capture_unavailable` / `capture_member_unavailable`。モニター撮影には切り替えない）はタスクを `failed`（`error_code = input_blocked`。理由は監査 `agent.task_end` の `detail.block_reason`）にする。再開は無い（新しいタスクで取り直す）。メニュー・ダイアログの出入りだけは失敗ではなく、残りのアクションを実行せずに新しい画像から計画し直す（監査 `agent.batch_yielded`。FR-G04）。`monitor` を伴う座標は `invalid_argument` で失敗する。クリップボードの規則は FR-L12（エージェントの `computer` ツールにクリップボード操作は無く、直接の `ClipboardRead` は `clipboard_out_of_scope`）。`get_task` には `target`（`{ "window_id", "process", "pid" }`。ウィンドウのタイトルは含めない）が付く（`window_id` なしのタスクでは省略）。

**高速パス（FR-G16）は `run_task` から透過**: 引数も出力も増えず（`window_id` を除く）、呼び出し側は使う・使わないを指定できない。**`window_id` つきのタスクでは高速パスを使わない**（`FastPath` も TypeSafe への送信・UI Automation の読み取りも起きず、`fast_steps = 0`・`handoff_reason` なし。設定で有効・同意済みでも黙ってスキップする。FR-G16・G22）。`window_id` なしでは、使うかどうかはホストの設定 `agent.fastpath.enabled`（既定 off。GUI のみで変更。FR-S14）だけで決まり、キー未登録・同意なし・無効のときは黙ってスキップして OpenAI のみで実行する。接続方式が `chatgpt` のときも黙ってスキップする（併用は対象外。FR-G25）。タスクの完了は常に OpenAI が確認用スクリーンショットを見て宣言する（FR-G20）。どちらの経路で実行したかは `get_task` の `fast_steps` / `openai_steps` / `handoff_reason` で分かる。

**`get_task`**: `task_id`\*。出力:

```json
{
  "task_id": "01J…", "status": "running",
  "step_count": 7, "fast_steps": 4, "openai_steps": 3, "handoff_reason": "no_progress", "connection": "openai_api_key",
  "max_steps": 50,
  "input_tokens": 41230, "output_tokens": 912,
  "created_at": "2026-10-29T03:12:00Z", "started_at": "2026-10-29T03:12:02Z", "finished_at": null,
  "result_text": null, "error_code": null, "note": null
}
```

- `status` は FR-G03 の状態。終了状態では `finished_at` が入る
- `result_text` は最終回答（`completed` のみ。10,000 文字で切り詰め）。`note` には `completed` がモデルの申告であり成否の検証は呼び出し側の責任であることを記す（FR-G13）
- `error_code`: `failed` のときの理由（`input_blocked` / `judge_denied` / `approval_denied` / `safety_check_denied` / `unsupported_action` / `openai_error` / `invalid_coordinates`（モデルが縮小画像の外の座標を返した）など。接続方式 `chatgpt` の失敗は `chatgpt_usage_limit`（使用量の上限）/ `chatgpt_unauthorized`（認可切れ・401）/ `chatgpt_error`（その他の ChatGPT 経路のエラー。ネットワーク・タイムアウト・5xx・`subscription_sharing_*` のうち上限・認可切れ以外・`response.incomplete`・ストリームの中断。ワークスペースのポリシー拒否〔`3p_delegated_access_policy_denied`・`subscription_sharing_user_not_eligible`〕もここ。FR-G40）。FR-G29・G30。接続方式 `chatgpt-codex` の失敗は `codex_usage_limit`（使用量の上限）/ `codex_unauthorized`（未サインイン・認可切れ）/ `codex_engine_unavailable`（エンジンが無い・起動できない・異常終了・`codexHome` の不一致）/ `codex_error`（そのほか。道具を使ったターンの中断を含む。FR-G34・G38・G39）。どちらの経路でも `openai_error` は使わない）。リースの喪失（強制剥奪・アイドルタイムアウト）・リース承認待ち中のキルスイッチはエラーではなく `status = cancelled`（`error_code` は `null`）。ChatGPT のプラン経路の解除（FR-G29）・Codex のサインアウト（FR-G36）による中断も `cancelled`（`error_code` は `null`。理由は監査 `agent.task_end` の `reason`。公式は `chatgpt_signout`）
- `fast_steps` / `openai_steps`: 高速パス（Jev が候補表から選んだ手）と OpenAI のコンピューター操作ループで実行したステップ数（FR-G23）。`step_count = fast_steps + openai_steps`（高速ステップも `max_steps` に数える）。高速パスを使わなかったタスクは `fast_steps = 0`。**接続方式 `chatgpt` のタスクは、Responses API の呼び出し 1 回を `openai_steps` の 1 に数える。接続方式 `chatgpt-codex` のタスクは、モデルの `Step` 1 回（app-server がツール呼び出しを返すか、ターンが終わるまで）を `openai_steps` の 1 に数える**（FR-G35 (5)。どちらも経路名は `openai` のまま。高速パスは動かないので `fast_steps = 0`・`handoff_reason = null`）。`connection`: タスクの接続方式（`chatgpt` / `chatgpt-codex` / `openai_api_key`。FR-G25。開始時に固定）
- `handoff_reason`: 高速パスから OpenAI へ引き継いだ理由。`abstain` / `low_confidence` / `no_candidates` / `invalid_choice` / `no_progress` / `goal_maybe_done` / `fast_step_limit` / `chooser_unavailable` のいずれか。引き継ぎが無かった（高速パス無効、または高速パスの間にキャンセル・失敗で終了した）場合は `null`。引き継ぎ後はタスクが終了するまで OpenAI で続行する（v1 では高速パスに戻らない）。失敗理由ではなく、`error_code` とは別に扱う

**`cancel_task`**: `task_id`\*。出力: `{ "ok": true, "status": "cancelled" }`。すでに終了していれば現在の状態をそのまま返す。実行中の OpenAI 呼び出しを取り消し、リースを解放する（FR-G10）。ループの終了は最大 0.5 秒だけ待ち、それまでに終わらなければその時点の状態（`running`）を返す（1 秒以内に返る。NFR-P08）。依頼元のクライアント自身のタスクだけ（ほかは `task_not_found`）。

### 3.4 ツールエラー

ツールの失敗は JSON-RPC エラーではなく、ツール結果として返す。

```json
{
  "isError": true,
  "content": [{ "type": "text", "text": "lease_held_by_other: The lease is held by 'web' (viewer 01J…)." }],
  "structuredContent": { "code": "lease_held_by_other", "message": "…", "holder": {"kind": "web", "label": "my-laptop"} }
}
```

`detail` は、コードによって付く追加情報（無ければ省略）。`input_blocked` の `detail.reason` は `own_window` / `elevated_window`（`detail.window_id` も付く）/ `secure_attention_sequence`、スコープ付きのリース（FR-L09〜L14）では下の表の値。`agent_disabled` の `detail.reason` は §2 の値（`openai_key_missing` / `chatgpt_not_signed_in` / `chatgpt_signing_in` / `chatgpt_reauth_required` / `chatgpt_usage_limited` / `codex_unsupported` / `codex_engine_missing` / `codex_not_signed_in` / `codex_signing_in` / `codex_reauth_required` / `codex_usage_limited`。FR-G01）。

**スコープ付きのリースの `input_blocked`**（FR-L09〜L14。#156。入口はビューア〔§4.2 の `POST /viewer/target`・§5.3〕と `run_task` の `window_id`〔§3.3〕。ここは規則とエラーの形）: `detail.reason` に次の値が入る。原因のウィンドウがあれば `detail.window_id` と `detail.blocked_by`（`{ "window_id", "process", "pid", "reason" }`。**ウィンドウのタイトルは含めない**）が付く。「停止」は、入力を注入せずに `ReleaseAll`（押下中のキー・ボタンの解放）を呼び、リースを `halted` にして監査 `input.target_halted` を記録する。

| `reason` | 意味 | 停止 |
|----------|------|------|
| `target_closed` | T が一覧にない（閉じた）。選び直しのみ | する（再開不可） |
| `target_replaced` | T と同じ HWND が別の PID・開始時刻・クラスのウィンドウに再利用された。選び直しのみ | する（再開不可） |
| `target_unsupported` | 検証前の UWP（`ApplicationFrameWindow`）、または同一性を確かめる値が不明。束縛できない・選び直しのみ | する（再開不可） |
| `target_minimized` | T が最小化されている | する |
| `target_moved` | `run_task`（`window_id` つき。#158）で、基準 S（モデルが見た最後の撮影）と比べて T または既存メンバーの矩形が違う（移動・リサイズ。どの k でも）。注入しない | する（タスクは `failed`） |
| `denied_process` | `run_task` の `window_id` のプロセスが `agent.deny_processes` に当たる。タスクを開始しない | しない（開始前の拒否） |
| `own_window` / `elevated_window` | T・前面・座標の最上位が Nefos Remote のウィンドウ / 昇格ウィンドウ（既存の理由） | する |
| `target_not_foreground` | キー・文字の宛先（前面）が G の外の、所有関係のない別プロセスのウィンドウ・前面なし | する |
| `unrelated_same_process` | PID が T と同じだけで所有関係のないウィンドウが前面（G に入れない） | する |
| `related_cross_process` | T と所有関係はあるが別プロセスのウィンドウが前面・座標の最上位、または**引き上げ前の葉**（フォーカス先・座標の子ウィンドウ）が別プロセス | する |
| `related_unverifiable` | 所有関係を確かめられないウィンドウ（無所有のメニュー、循環・8 段超過の鎖、開始時刻の取得失敗、メンバー 16 超）が前面・座標の最上位、または葉の PID・開始時刻を取れない | する |
| `outside_target_group` | 座標が G のどのメンバーの範囲にも入らない（デスクトップを含む） | する |
| `target_obscured` | 座標は G のメンバーの範囲内だが、その座標の最上位は非メンバー（`blocked_by` にそのプロセス）。非メンバーが別の場所で T に重なっていても、座標の最上位がメンバーなら通る | する |
| `capture_unavailable` | T を撮れない（`GrabGroup` の失敗・撮影不可）、または `Capturer` が `GroupCapturer` を持たない（Windows の `GrabGroup` は PrintWindow で実装済みだが**実機未確認**。撮れなければこの理由で停止する） | する |
| `capture_member_unavailable` | T 以外の、検証できたメンバー（メニュー・ダイアログ）を撮れない | する |
| `target_halted` | リースがすでに停止中。Esc を含む一切の入力・クリップボード書き込みを拒否する。`detail.halt_reason` に停止の理由。新しい停止は記録しない | しない（すでに停止中） |
| `key_out_of_scope` | スコープ付きで `win` 修飾・Windows キー・Alt+Tab・Alt+Esc・Ctrl+Esc・Ctrl+Shift+Esc を送ろうとした | しない（その操作だけの拒否） |
| `clipboard_out_of_scope` | スコープ付きリースで `ClipboardRead`（クリップボードの読み取り。`clipboard_read`・Web の fetch・WebSocket の `clipboard.read`・エージェント）。書き込みだけ許可。platform の読み取りは呼ばない | しない（その操作だけの拒否） |
| `outside_target_group`（`focus_window`） | `focus_window` の対象が G のメンバーでない（スコープ付きは G のメンバーだけ） | しない（その操作だけの拒否） |

束縛（`LeaseManager.AcquireScoped`）が断る対象は、`window_not_found`（`detail.reason` = `target_closed` / `target_replaced`）と、`input_blocked`（`target_unsupported` / `own_window` / `elevated_window` / `target_minimized`）。再開（`Control.ResumeTarget`）が通らなかったときは、通らなかった条件の `reason` の `input_blocked` で、リースは `halted` のまま。

**`own_window` の `detail.own_windows`**（FR-M20）: AI が避けられるよう、Nefos Remote 自身のウィンドウ（スクリーンショットに写らない）の範囲を付ける。`get_ui_tree`・`focus_window` の `own_window` にも付く。

```json
{
  "isError": true,
  "content": [{ "type": "text", "text": "input_blocked: the target is a Nefos Remote window" }],
  "structuredContent": {
    "code": "input_blocked", "message": "the target is a Nefos Remote window",
    "detail": {
      "reason": "own_window",
      "own_windows": [ { "monitor": 0, "rect": {"x": 784, "y": 0, "width": 393, "height": 442} } ]
    }
  }
}
```

- `monitor` はモニター index、`rect` は**そのモニターの縮小スクリーンショットの座標**（左上が原点。物理座標ではない）。`list_windows` の `rect` と同じ丸め（右下は最後のピクセルを縮小して 1 を足す）で、モニターの範囲に切り詰める
- 複数のモニターにまたがるウィンドウは、モニターごとに 1 件へ切り詰める。最小化されたウィンドウ、どのモニターとも重ならないウィンドウは含めない。どれも無い、またはウィンドウの一覧・モニター・設定を読めないときは、空配列（読めないときは `own_windows` ごと無い）で、拒否そのものは変えない
- ウィンドウのタイトル・プロセス名・PID・ID・内容は載せない（範囲だけ）。`elevated_window` には付けない

コードは §2 の表のとおり。引数のスキーマ違反（スキーマに無い引数・必須の欠落・型違い）は、ハンドラの手前で MCP SDK が拒否する。**このうち監査に残すのは `launch_app` だけ**（§3.3。FR-AU06）で、他のツールのスキーマ違反は FR-AU01 の範囲外（決定事項。#38。何も実行せず状態を変えないため。監査には残らない）。`launch_app` の `app_id` と `path` はどちらも任意なので、欠落・同時指定はスキーマ違反ではなく、`Control.Launch` が `invalid_argument` として検査・監査する（§3.3）。SDK（go-sdk）はこれを JSON-RPC エラーではなく、`isError` のツール結果（本文は `validating "arguments": …`。`structuredContent` は無く、`code` は付かない）で返す。

## 4. Web UI（リモートルーター）

状態駆動レンダリングで、リース状態に応じた操作だけを HTML に出す。ページルート（`GET /viewer` など）は `HX-Request` の有無でフルページとフラグメントを出し分け、アクションルート（`POST /viewer/...`）は常にフラグメントを返す。JSON は返さない。

### 4.1 ビューアのセッション（`viewer_id`）

Cookie を使わないため、ブラウザ上のビューアは `viewer_id`（ULID）で識別する。

- `GET /viewer` のレンダリング時に発行する。値は、接続元クライアント（node ID）と発行時刻に束縛される
- `<remo-screen-viewer>` の `ws-url` に埋め込み、HTMX のリクエストには `hx-headers` で `X-Viewer-Id` として付ける
- 有効期間: WebSocket の接続中、および発行から 5 分（接続前）。**切断後も 5 分間は有効**で、同じ `viewer_id` で再接続できる（[フロントエンド設計 §6.4](../architecture/frontend.md) の再接続）。束縛と異なるクライアントからの利用、未知・期限切れの `viewer_id` は 400 `invalid_argument`（WebSocket は閉じコード 4401）
- 同時接続は 1 つの `viewer_id` につき 1 本。同じ `viewer_id` の新しい接続は、古い接続を閉じて置き換える（古い接続のリースは解放される。古い接続は閉じコード 4401 で閉じる。§5.2）
- リース保持者（種別 `web`）は `viewer_id` で識別する。WebSocket の切断でリースを解放する（置き換えられた古い接続・クライアントの削除・無効化・キルスイッチによる切断も同じ）

### 4.2 ルート

認可は §1 の連鎖（登録済みで `web_enabled` なクライアント）。

| メソッド | パス | 概要 | 応答 |
|---------|------|------|------|
| GET | `/` | `/viewer` へリダイレクト | 302 |
| GET | `/viewer` | ビューアのページ（ツールバー、リースパネル、`<remo-screen-viewer>`） | 200 HTML（`viewer_id` を埋め込む） |
| GET | `/viewer/lease` | リースパネルのフラグメント | 200 HTML。保持者種別・名前・状態と、状態に応じたボタンのみ。保持者（承認待ちなら要求者）が `agent` のときは、実行中のタスクの要約（`[data-lease-task]`: 「AI エージェントのタスク実行中」・状態・ステップ数 / 上限・経過時間と上限・開始時刻・依頼元のクライアント名）を添える。**指示（prompt）と最終回答は出さない**（ビューアは依頼元とは別のクライアント。FR-W08）。タスクを読めないときは要約なしで描画する |
| POST | `/viewer/lease/acquire` | 操作権を取得 | 承認が要らなければ 200 リースパネル。**承認が要るクライアントは、ホストの結果を待たず 202 で承認待ちのパネル（`pending_approval`・本人）を即座に返す**。結果は WebSocket で届く（許可は `lease` の `held`、拒否・タイムアウトは `error` の `approval_denied` / `approval_timeout`。§5.3）。承認待ちのあいだの再試行は新しい承認を作らず同じ 202。他者が保持中・承認待ちなら 409 `lease_held_by_other`。拒否・タイムアウトの直後 30 秒は、承認を求めず 403 `approval_denied`（クールダウン。エラーのインラインアラート。パネルは空きのまま） |
| POST | `/viewer/lease/release` | 操作権を解放 | 200 リースパネル |
| GET | `/viewer/lease/revoke/confirm` | 強制剥奪の確認モーダル（`#viewer-root` の `#modal-root` に差し込む。確定のボタンが `POST /viewer/lease/revoke`） | 200 確認モーダル（フラグメント）。剥奪できるとき（他者の保持中）だけ描画し、そうでなければ 409 `conflict` |
| POST | `/viewer/lease/revoke` | 他者のリースを強制剥奪（保持者が `agent` ならそのタスクを中断。FR-L06） | 200 リースパネル（保持者は `idle` になる。確認モーダルを閉じる OOB を添える）。自身が取得するには改めて `acquire` する |
| GET | `/viewer/windows` | 「操作するウィンドウ」の一覧のフラグメント（#157。FR-W10。**実機未確認** — 成立性ゲート待ち。docs/operations/smoke-windows.md §3.10） | 200 HTML（`#window-picker`）。選べるウィンドウ（自ウィンドウ・オーバーレイ・メニュー・ダイアログ・タイトルなしを除く最上位）を、タイトル・プロセス名・前面か・最小化かつきで返す。昇格・最小化・検証前の種類（UWP など）は `aria-disabled="true"` の灰色の行（「選ぶ」ボタンなし・理由つき）。操作権が他者のとき・自分が保持しているときは、一覧の代わりに状態（スコープ付きなら対象のプロセス名と「別のウィンドウを選ぶ」）を出す。HTMX が 3 秒ごと・更新ボタン・`remo:lease-changed` で再取得する。ウィンドウのタイトルはこの応答にだけ出る（ログ・監査・承認ダイアログには出さない） |
| POST | `/viewer/target` | ウィンドウ T を選んでスコープ付きのリースを取得（#157。FR-W10。実機未確認） | フォーム `window_id`・`pid`・`process_start`（一覧の行の値。サーバーが一覧から T を求め直す）。承認が要らなければ 200 リースパネル（`ready` / `config` の源はリースの取得を契機に WebSocket 側でグループへ切り替わる）。承認が要るクライアントは 202（承認ダイアログに「ウィンドウ 1 枚と関連するダイアログ・メニューに限定」とプロセス名）。一致する T が一覧に無ければ 404 `window_not_found`、昇格・最小化・検証前の種類は 409 `input_blocked`（`detail.reason` = `elevated_window` / `target_minimized` / `target_unsupported`）、自分が既に保持していれば 409 `conflict`（先に解放する）、他者が保持していれば 409 `lease_held_by_other` |
| POST | `/viewer/target/release` | スコープ付きのリースを解放して一覧に戻る（#157。「別のウィンドウを選ぶ」） | 200 リースパネル（空き。`ViewerLeasePanel` と、操作 UI の OOB スワップ）。一覧は `remo:lease-changed` で `GET /viewer/windows` が再取得する。ビューアはモニター表示に戻る（保持していたときは WebSocket の `target` が `none`） |
| POST | `/viewer/settings` | このビューアのモニター・品質・FPS | フォーム `monitor`, `quality`（1〜100）, `fps`（1〜30）。200 ツールバーのフラグメント。WebSocket の `config` に反映される |
| POST | `/viewer/clipboard/send` | テキストをホストのクリップボードに設定（FR-W07） | フォーム `text`（1 MiB まで）。要操作権。200 フラグメント |
| POST | `/viewer/clipboard/fetch` | ホストのクリップボードを取得して表示 | 要操作権。200 フラグメント（`<textarea readonly>`。利用者が手動でコピーする） |
| POST | `/viewer/keys/send` | ブラウザが先取りするショートカットの送信メニュー（FR-W06） | フォーム `keys`（§3.3 の書式）。要操作権。`ctrl+alt+delete` は 409 `input_blocked`。200 フラグメント |
| GET | `/ws/screen` | WebSocket（§5） | 101 |
| GET | `/static/*` | 静的アセット（`go:embed` した `dist/`） | 200（`Cache-Control: no-cache` + `ETag`。`If-None-Match` 一致で 304） |

ブラウザが未登録デバイスのとき、すべてのルートは 403 `device_not_registered` となり、`Accept: text/html` には待機ページ（「接続要求を送信しました。ホストの許可を待っています」）を返す。許可後に再読み込みするとビューアが開く。拒否・失効（24 時間）のときはその旨のページ。

**待機ページの出し分け**（FR-W02）: ステータスとエラーコード（403 `device_not_registered`）、接続要求の作成・集約・拒否後の抑止（FR-A06）は §1 の連鎖のとおりで変わらない。ページの内容だけを、許可リストの照合（と接続要求の作成・集約）のあとに、デバイスの node ID で接続要求の最新の 1 件を**読み取り専用**で引いて選ぶ: `pending`（期限内）または状態が無い・読めない → 待機、`denied`（拒否から 24 時間以内）→ 拒否、`expired`（期限切れ。`pending` が期限を過ぎたもの、拒否の抑止期間（24 時間）が過ぎたものを含む）→ 失効。ページは `data-error-code="device_not_registered"` と `data-connection-state="pending|denied|expired"` を持ち、スタイル・スクリプトは読み込まない（未登録のデバイスは `/static/*` も 403 のため）。接続要求の作成は照合の中で先に行われるため、通常は新しい要求が作られて待機になり、拒否の抑止中は拒否、新しい要求を作れなかったとき（作成の頻度制限など）は失効が出る。

**Web UI の入力とエラー**（M2。#62）:

- フォームは `application/x-www-form-urlencoded`、本文は 1 MiB まで（超過・読めないときは 400 `invalid_argument`。クリップボードの `text` は本文の上限の内側でも 1 MiB まで）。ビューアのセッションは `X-Viewer-Id`（§4.1）で伝え、無い・未知・期限切れ・別のクライアントに束縛されたものは、アクションルートも `GET /viewer/lease` も 400 `invalid_argument`
- アクションの失敗は、同じステータス・`data-error-code` 付きのインラインアラート（`HX-Retarget: #alert-root`・`HX-Reswap: innerHTML`。ミドルウェアの拒否のフラグメントも同じ）に、確認モーダル（強制剥奪）を閉じる OOB を添える。`POST /viewer/settings` の検証エラー（`monitor` が存在しない・`quality`・`fps` が範囲外・整数でない）は 422 `invalid_argument` で、入力値とメッセージ付きのツールバー（`#viewer-toolbar`）を再描画する（`hx-target-422`。ホスト GUI の検証エラーと同じ）。接続していない `viewer_id` の設定変更は 400 `invalid_argument`（`ViewerSessions.Configure`）
- `POST /viewer/lease/revoke` は、自分が保持しているときは 409 `conflict`（解放を使う）。保持者がいなければ何もせず現在のパネルを返す。リースの 3 つのルートと `GET /viewer/lease` の応答は、リースパネル（`#lease-panel`）に、操作権の有無で変わるクリップボード・ショートカットの領域（`#viewer-ops`）を OOB で添える（持っていないときは空）
- `POST /viewer/clipboard/send` の 200 は送った文字数だけを返し、本文は返さない。動的な応答はすべて `Cache-Control: no-store`

**ショートカット送信メニュー**（FR-W06。`keys` の値）: `alt+tab`（Alt+Tab）・`alt+f4`（Alt+F4）・`win+d`（Win+D。`keys` の書式では `win` は修飾キーのため Win キー単独は送れず、デスクトップの表示で代える）・`ctrl+w`（Ctrl+W）・`escape`（Esc）。`ctrl+alt+delete` は含めない（UI から送れない旨を表示する。FR-W08）。ルートは §3.3 の書式であれば任意の `keys` を受けるが、メニューが出すのは上の 5 つだけ。

### 4.3 ライブ操作（`/live`。#313。文字だけ）

認可は §1 の連鎖（登録済みで `web_enabled` なクライアント。操作はそのクライアントとして `run_task` と同じ条件で行う: エージェント有効・同意・接続方式が使える・クライアントの `agent_enabled`・キルスイッチ中でない。FR-LV02）。ビューアの `viewer_id`（§4.1）は使わない（`/live` のページは長く開いたままにするため、接続のない `viewer_id` の 5 分の失効と相性が悪い。本人の判定は連鎖が確定したクライアントの `ClientID`）。**声の経路（`/live/voice*`）はリモートルーターに存在しない（404）**。声が使えない理由は、ページ（`GET /live`）がサーバー側で描く（`data-voice-reason="host_only"`。FR-LV08）。

| メソッド | パス | 概要 | 応答 |
|---------|------|------|------|
| GET | `/live` | ライブ操作のページ（方式の選択・文字の指示の入力・停止ボタン・実行中のタスクの様子・`data-voice-reason="host_only"` の声が使えない理由） | 200 HTML（ライブ操作のナビゲーションつき） |
| GET | `/live/panel` | 実行中（または直近に終わった）タスクの様子のフラグメント。ページが 1 秒ごとにポーリングする（HTMX）。クエリ `panel_rev`・`ctl_rev`（クライアントが持つ版） | 200 HTML（状態が変わったときだけ。実行の有無が変わったときは入力欄も OOB で添える）/ 変化がなければ 204（何も差し替えない。`Cache-Control: no-store`）。自分のタスクだけが見える |
| POST | `/live/start` | ライブ操作を始める。フォーム `mode`（`act` / `guide`。省略は `act`。定義外は 400 `invalid_argument`）、`text`（最初の指示。1〜10,000 文字） | 200 入力欄（`#live-controls`）と状態（OOB）。`agent_disabled`・`kill_switch_active`・`lease_held_by_other`（実行枠が使用中。`run_task` と共有）など。`text` が空・長すぎは 400 `invalid_argument`（リモートは入力の不備を 400 のまま返す。ホスト GUI は同じ不備を 422 にして返す〔§7.7〕）。本文は 1 MiB まで（超えると 400 `invalid_argument`。マルチパートは読まない） |
| POST | `/live/say` | 実行中のタスクへ追加の指示を足す（ステア。FR-LV06）。フォーム `task_id`・`text`（1〜10,000 文字）。停止の言葉（完全一致。`domain.IsStopPhrase`）はモデルへ渡さずタスクを中断する | 200 入力欄と状態（OOB）。停止の言葉のときはトースト「止めます。次の操作の前に止まります。」を添える。自分のタスクでない・終了済みは 404 `task_not_found`。空・長すぎは 400 `invalid_argument`（GUI は 422）。本文は 1 MiB まで |
| POST | `/live/stop` | 実行中のタスクを止める（確認なし・1 操作。FR-LV06）。フォーム `task_id` | 200 入力欄と状態（OOB）とトースト。終了済みなら何もせず 200（冪等）。自分のタスクでなければ 404 `task_not_found` |

- 状態を変更する 3 つの POST は `X-Puppet-Remo: 1` が必須（NFR-S03。HTMX が付ける）。アクションの失敗は、同じステータス・`data-error-code`（`detail.reason` があれば `data-error-reason`）付きのインラインアラート（`HX-Retarget: #alert-root`・`HX-Reswap: innerHTML`）
- `/live/start|say|stop` は、監査にタスクの既存のイベント（`agent.task_start` ほか。ER「イベントのカタログ」）を残す。指示の本文は監査に残さない（FR-AU03）
- 動的な応答は `Cache-Control: no-store`

## 5. WebSocket（`/ws/screen`）

### 5.1 接続

- URL: `ws://<host>:<port>/ws/screen?viewer_id=<ULID>`。サブプロトコル `puppet-remo.v1` を指定する
- 検査: §1 の連鎖（`Origin` は同一オリジンのみ）、`viewer_id` の束縛、`web_enabled`
- 同時閲覧者は最大 5（NFR-C03）。超過は閉じコード 4429
- keepalive: サーバーが 15 秒ごとに ping、45 秒応答が無ければ切断（NFR-A04）。切断すると、閲覧者を `Streamer` から外し、`web` のリースを解放する
- 閲覧者がゼロになるとキャプチャを停止する（FR-W09）
- ハンドシェイクの前のエラー（連鎖の拒否、サブプロトコルの不一致）は problem+json（§2。サブプロトコルの不一致は 400 `invalid_argument`）。ブラウザはハンドシェイクの失敗の理由を読めないため、`viewer_id` の不正（未知・期限切れ・別のクライアントに束縛）・同時閲覧者の上限・キルスイッチの発動中は、ハンドシェイクを受け付けてから閉じコード（§5.2）で閉じる
- 接続すると、プライマリモニター・既定の品質と FPS（設定 `viewer.default_quality` / `viewer.default_fps`）で配信を始める。同じ `viewer_id` の新しい接続は古い接続を閉じて置き換える（§4.1）
- アプリの終了時は、接続中の WebSocket を 1001 で閉じる

### 5.2 閉じコード

| コード | 意味 |
|--------|------|
| 4400 | 不正なメッセージ（形式・サイズ超過・範囲外の `config`・`wheel` の絶対値 > 50・バイナリフレーム） |
| 4401 | 認可失敗（未登録・無効・`viewer_id` 不正）。同じ `viewer_id` の新しい接続に置き換えられた古い接続も 4401 で閉じる（再接続しないコードなので、置き換え合わない） |
| 4429 | 同時閲覧者の上限 |
| 4503 | キルスイッチで受付停止 |
| 4510 | クライアントが削除・無効化された |

### 5.3 メッセージ（テキストフレーム、JSON）

すべて `{ "type": "<名前>", ... }` の形。

**サーバー → クライアント**

| type | 内容 |
|------|------|
| `ready` | 接続直後に 1 回（画面フレームより前）。`{ "monitors": [...], "monitor": 0, "source": "monitor", "width": 2560, "height": 1440, "origin"?, "quality": 70, "fps": 10, "lease": {…} }`。`source` は配信の源（`monitor`＝選択モニター、`group`＝スコープ付きのリースの対象グループの合成画像。#157。実機未確認）。`monitor` 源では `width` / `height` はストリームの座標空間（選択モニターの物理ピクセル）、**`group` 源では合成画像の大きさ（最初のコマまでは 0）で、`origin` は合成画像の左上の物理座標**（物理座標 = `origin` + 画像内の座標）。`monitors[]` の各要素は `get_screen_info`（§3.3）から縮小に関する項目（`scale`・`scaled`）を除いた `{ "index", "name", "primary", "origin": { "x", "y" }, "physical": { "width", "height" }, "dpi_scale" }`。`lease` は下の `lease` メッセージと同じ形 |
| `config` | 設定の反映結果。`{ "monitor", "source", "width", "height", "origin"?, "quality", "fps" }`（`source` と `origin` は `ready` と同じ）。モニター変更時はキーフレームが続く。WebSocket の `config` だけでなく、`POST /viewer/settings` で変えたときにも届く。**グループ源では、メニュー・ダイアログの開閉などで合成画像の大きさか原点が変わったとき、その最初のコマの前に `config` を送る**（クライアントは canvas を作り直してキーフレームを待つ） |
| `target` | 対象ウィンドウ（スコープ付きのリース。#157。FR-W13。実機未確認）の状態。`{ "state": "none" \| "active" \| "halted", "process"?, "reason"?, "reselect"?, "blocked_by"?: { "window_id", "process", "pid", "reason" }, "members": 1, "notices"?: ["capture_partial"], "excluded"?: [{…}] }`。状態が変わるたび（前回送ったものと同じなら送らない）に配信する。**スコープ付きのリースがない初期状態の `none` は送らない**（接続直後にリースを保持していれば、`ready` の次に現在の状態を送る）。`none` は、保持していたスコープ付きのリースを失った・解放したときに 1 回送り（モニター表示に戻る）、`halted` の `reason` は §3.4 の `detail.reason`（`target_closed` / `target_replaced` / `target_unsupported` / `target_minimized` / `target_not_foreground` / `unrelated_same_process` / `related_cross_process` / `related_unverifiable` / `outside_target_group` / `target_obscured` / `capture_unavailable` / `capture_member_unavailable`）。`reselect: true` は「再開」ができず選び直しのみ（`target_closed` / `target_replaced` / `target_unsupported`）。`notices` の `capture_partial` は**停止ではなく通知**（所有関係を確かめられず表示から除外したウィンドウがある。`excluded` に分類つきで並べる。そのウィンドウが前面・フォーカス先・座標の最上位になったときに停止する）。ウィンドウのタイトルは載せない |
| `lease` | リースの変化。`{ "state": "idle" \| "pending_approval" \| "held", "holder": { "kind", "label" }, "mine": true }`。`holder` は `idle` のときだけ省く（M3: `pending_approval` では承認待ちの要求者の `holder` を付け、`mine` は要求者が自分のビューアかどうか。承認待ちでは入力が許されない）。リースの変化は、承認待ちの開始（`pending_approval`）・許可（`held`）・拒否・タイムアウト・取り下げ（`idle`）のたびに全ビューアへ送る。クライアントは CustomEvent `remo:lease-changed` を発火し、HTMX がリースパネルを再取得する |
| `killswitch` | `{ "active": true }`。続けて 4503 で閉じる。以降の接続も 4503 で閉じられる |
| `error` | `{ "code", "message" }`。入力の拒否と、`POST /viewer/lease/acquire` の承認待ちの失敗。`code` は §2 のコードで、`lease_required` / `lease_held_by_other`（承認待ちの間の入力は、要求者本人でもこれ）/ `lease_revoked` / `input_blocked` / `invalid_coordinates` / `invalid_argument`（`input.text` の長さなど）/ `kill_switch_active` / `input_paused`（FR-M30。`resumes_at`・`retry_after_ms` も付く）/ `desktop_unavailable` / `internal`、承認待ちの失敗の `approval_denied`（ホストが拒否）/ `approval_timeout`（60 秒の無応答）。承認待ちの失敗の `error` は、要求したビューアの接続だけに送り（他のビューアには送らない）、同時に `lease`（`idle`）が全ビューアへ届く。`internal` の `message` は詳細を含まない固定文。切断はしない。**`input_blocked`・`invalid_coordinates` には `reason`（§3.4 の `detail.reason`。`halted` の理由・`key_out_of_scope`・`clipboard_out_of_scope`・`target_halted` など。#157）を付ける** |

**クライアント → サーバー**

| type | 内容 |
|------|------|
| `config` | `{ "monitor": 0, "source": "monitor" \| "group", "quality": 70, "fps": 10 }`（任意の項目のみ。省いた項目は今の値のまま。範囲外は 4400。`quality` は 1〜100、`fps` は 1〜30、`monitor` は `ready` の `monitors[]` の `index`）。**`source`（#157。実機未確認）**: `monitor` はモニター源（画面全体。スコープ付きのリースは保たれる。D1: モニター表示は権限として残る）、`group` はこのビューア自身が保持しているスコープ付きのリースの対象グループへ戻る。**リースを保持していない・他のビューアが保持しているときの `group` は `error`（`invalid_argument`）で、源は変わらない**。`monitor` を今と違う値にしても monitor 源になる。ビューアのツールバーの「モニター表示」「ウィンドウ表示（選択中の対象に戻る）」が使う |
| `target.resume` | `{}`。スコープ付きのリースの「再開」（#157。FR-W13）。保持者だけ。サーバーが全条件を再検証し（`Control.ResumeTarget`）、通れば `target` が `active`、通らなければ理由を更新した `halted`（`error` は返さず `target` で返す）。**停止中でもこれだけは受け付ける**（Esc・クリック・文字・クリップボード書き込みなどの入力は受け付けない。自動では再開しない）。リースを保持していなければ `error`（`lease_required` など）、スコープ付きでなければ `error`（`invalid_argument`） |
| `clipboard.read` | `{}`。**拒否専用**（#157。FR-W14。成功の応答も、クリップボードの内容を返す経路も無い）。そのビューアが**スコープ付きのリースの保持者**のとき（配信の源がモニターでも保持者）、`error`（`code: input_blocked`・`reason: clipboard_out_of_scope`）を返す。接続は閉じず、停止（`halted`）の理由・`blocked_by` も書き換えない（`target` は送らない）。Control も platform のクリップボードも呼ばない。保持者でないセッション（スコープ無し・他のビューアが保持・リース無し）では未知の `type` として扱い、閉じコード 4400（従来どおり）。`clipboard.read` 以外の未知の `type` も 4400 のまま |
| `input.mouse` | `{ "action": "move" \| "down" \| "up" \| "wheel", "x": 100, "y": 200, "button": "left" \| "right" \| "middle", "dx": 0, "dy": 1 }`。`x` / `y` は**ストリームの座標**（モニターの物理ピクセル。MCP の縮小座標ではない。**グループ源では合成画像内の座標**）。**グループ源では、座標を読んだ画像の `ox` / `oy`（原点）と `w` / `h`（大きさ）を添える**（#157。4 つ揃えて送る。1〜3 個は 4400）。サーバーの今の画像の原点・大きさと違えば（メニュー・ダイアログの開閉の間に届いた古い座標）、**注入せず、停止にもせず**、`error`（`invalid_coordinates`、`reason: "stale_frame"`）を返す。クライアントは次の `config` とキーフレームで読み直す。省いたとき（モニター源・古いクライアント）は検査しない。ビューアは、グループ源ではボタンを押していないあいだの `move`（ホバー）を送らない（対象の外の座標の `move` は停止の理由になるため。`down` / `up` は座標を持つので、クリックは入る。ドラッグ中の `move` は送る）。`wheel` は `dx` / `dy` を使い、**単位はノッチ**（数値。小数可。MCP `scroll` の `amount` と同じ単位。下記） |
| `input.key` | `{ "action": "down" \| "up", "code": "KeyA", "key": "a", "modifiers": ["ctrl"] }`。`code` はブラウザの `KeyboardEvent.code` で、サーバーがスキャンコードに変換する |
| `input.text` | `{ "text": "こんにちは" }`。IME で確定した文字列を Unicode で送る |
| `ping` | `{ "type": "ping" }` → サーバーが `{ "type": "pong" }` を返す |

入力メッセージはリース（保持者が自身の `viewer_id`）が必要で、InputGuard を通る。拒否は `error` で返し、入力は破棄する。入力の座標・モニターは、その時点の選択モニターのもの。クライアント → サーバーのメッセージは 64 KiB まで（超過は 4400。NFR-S09）。バイナリフレーム・未知の `type`・必須の項目の欠け・未知の `action` / `button` / 修飾キーも 4400。

`input.mouse` の `down` / `up` はカーソルを `x` / `y` へ動かしてからボタンを押す・離す（`move` は動かすだけ。ブラウザ側で `Click` / `Drag` にまとめず、1 つずつ注入する）。押したままのボタン・キーを離すのは、`up` の入力（ブラウザ側が、フォーカスを失ったときなどに送る）、WebSocket の終わり（切断、同じ `viewer_id` の新しい接続による置き換え、クライアントの削除・無効化）、キルスイッチ（`ReleaseAll`）。WebSocket の終わりでは、サーバーがその接続で押したままのボタン・キーに `up` を、リースを解放する前に注入する（ボタンは最後のポインタの位置。ベストエフォートで、失敗はログに残すだけで、リースの解放は続ける）。`input.key` の `code` と `key` は、監査ログに記録しない（`type` の本文と同じ扱い）。`Ctrl+Alt+Delete`（`Delete` に `ctrl` と `alt`）は `input_blocked` の `error` で返す

**`wheel` の単位と変換**（FR-M07 / FR-W）:

- `dx` / `dy` はホイールの**ノッチ数**。符号は MCP `scroll` の方向に合わせ、`dy > 0` が下、`dx > 0` が右。1 メッセージの絶対値は 50 まで（超過は 4400）
- サーバーは `ノッチ × 120`（Win32 の `WHEEL_DELTA`）を丸めて入力に変換し、丸めの端数は次の `wheel` に繰り越す（小数のノッチを失わない）。Win32 の縦ホイールは正が上向きなので、`dy` の符号は反転して送る
- ブラウザ側（`<remo-screen-viewer>`）は `WheelEvent.deltaMode` で換算してからノッチを送る: `DOM_DELTA_PIXEL` は `delta / 100`、`DOM_DELTA_LINE` は `delta / 3`、`DOM_DELTA_PAGE` は `delta × 10`

### 5.4 画面フレーム（バイナリフレーム）

サーバー→クライアントのバイナリメッセージ 1 つが、1 回の更新を表す。リトルエンディアン。

| オフセット | 型 | 内容 |
|-----------|----|------|
| 0 | u8 | バージョン（1） |
| 1 | u8 | フラグ（bit0: キーフレーム = 全面、bit1: グループ源。#157） |
| 2 | u16 | モニター index（グループ源は `0xFFFF`） |
| 4 | u32 | 連番（フレームごとに +1） |
| 8 | u16 | フレームの幅（px） |
| 10 | u16 | フレームの高さ（px） |
| 12 | u16 | タイル数 N |
| 14〜 | N 個 | `u16 x, u16 y, u16 w, u16 h, u32 jpeg_len, jpeg_len バイトの JPEG` |

**グループ源のフレーム**（フラグの bit1。#157。実機未確認）: ヘッダー（14 バイト）の直後に `i32 originX, i32 originY`（合成画像の左上の物理座標。8 バイト）が入り、その後ろに N 個のタイルが続く。フレームの幅・高さは合成画像の大きさ（T と関連ウィンドウの外接矩形。物理ピクセル）で、画素は透明なキャンバスに合成した T と関連ウィンドウだけ（他のウィンドウ・デスクトップの画素を含まない）。クライアントの入力の座標は合成画像内の座標 p で、サーバーが `origin + p` を物理座標にして、含まれるモニターのストリーム座標へ直し、既存の入力経路へ渡す（画像の外の座標は 4400 ではなく `invalid_coordinates` の `error`）。画像の大きさか原点が変わるコマの前には `config`（§5.3）を送る。

- タイルは変化した 64×64 の格子を矩形にまとめたもの。クライアントは `createImageBitmap` で復号し、`canvas` の `(x, y)` に描画する
- キーフレームは接続直後、モニター変更時、一定間隔（既定 5 秒）に、フレーム全体を覆うタイル群として送る
- 送信キューが詰まったクライアントには古いフレームを捨て、次のキーフレームから復帰させる（遅延の累積を防ぐ）
- 解像度が変わった場合（`width` / `height` が前回と異なる）は、クライアントはキャンバスを作り直し、キーフレームを待つ

## 6. JSON API（`/api/v1`、Huma）

運用確認と将来の Lit アイランドのための小さな参照専用 API（初版のビューアはこれを呼ばない）。`web/handler/api`（Huma。`humago`）が実装し、`router.NewRemote` が `GET /api/v1/*` でマウントする。認可は §1 の連鎖（登録済みのクライアント）。エラーは problem+json（§2。内部の失敗は `internal`、内容はログにだけ残す）。

| メソッド | パス | 概要 | 応答 |
|---------|------|------|------|
| GET | `/api/v1/status` | サーバー状態 | `{ "version", "tailnet_ip", "port", "killswitch": {"active": false}, "agent_enabled": false }`（`tailnet_ip` は先頭の tailnet IP。無ければ空文字） |
| GET | `/api/v1/monitors` | モニター一覧 | MCP の `get_screen_info` の `monitors` と同じ項目の配列（モニターが無ければ `[]`） |
| GET | `/api/v1/lease` | リース状態 | MCP の `get_control_status` と同じ形（`mine` は呼び出しのクライアントの `viewer_id` を `X-Viewer-Id` で渡したときだけ意味を持つ。渡さなければ `false`。クライアントに束縛されていない `viewer_id` は 400 `invalid_argument`） |
| GET | `/api/v1/openapi.json` | OpenAPI 3.1 の仕様 | 上の 3 経路だけを記述する（`application/vnd.oai.openapi+json`） |

操作系の JSON API は設けない（入力は MCP と WebSocket のみ）。上の 4 経路以外（Huma 既定の `/docs`・`/schemas`・YAML 版の仕様など）は公開せず、404。

## 7. GUI ルーター（プロセス内）

ホスト GUI。Wails の WebView からのみ到達でき、TCP のソケットを開かない。Templ + HTMX で描画し、HTML フラグメントを返す。リモートの `X-Puppet-Remo`・Host / Origin の検査は付けない。ソケットを開かず、到達できるのは本アプリのプロセス内の WebView だけで（NFR-S06 により AI の入力も受けない）、それを前提とする設計であり、ネットワークから来る CSRF・DNS リバインディングは経路が無いため成立しない。プロセス内の別の呼び出し元が現れる（GUI ルーターをソケットで公開する）変更では、この前提を見直し、`RequireCSRFHeader` と Host / Origin の検査を入れること。状態変更（GET / HEAD / OPTIONS 以外）のリクエストの本文は 1 MiB まで（`router.GUIMaxBodyBytes`。NFR-S09 と同じ値）で、超えたら 413 を返してハンドラを呼ばない。WebView は外部 URL へ遷移させない。HTML 応答には §1 の CSP ヘッダーを付ける。高速パスの設定（§7.3）は**このルーターにだけ**あり、リモートルーターに同名の経路は作らない。

GUI は AI が操作できないよう、自ウィンドウをキャプチャから除外し、InputGuard が入力を拒否する（NFR-S06）。以下はすべて**ホスト所有者の操作**として監査ログに `actor_type = host` で記録する（閲覧のみの `GET` を除く）。

### 7.1 ページ（`GET`、200 HTML）

| パス | 画面 | 優先度 |
|------|------|--------|
| `/` | ダッシュボード。M1: サーバー状態、接続中セッション、リース保持者（種別付き。M2 から他者が保持中のときだけ強制剥奪ボタンを出す。FR-L06）、キルスイッチ、接続要求・クライアント管理への導線。M4 から、実行中（承認待ちを含む）のエージェントのタスクのパネル（ID の末尾 8 文字・依頼元・指示の先頭 80 文字・状態・ステップ数 / 上限・経過時間・中断ボタン。実行中のタスクが無いときは中身を出さず、`#running-tasks` と隠し入力 `rev_tasks` だけを描画する）を出し、強制剥奪ボタンは `mcp` / `web` / `agent` の保持者のとき出す（`agent` には、剥奪するとタスクが中断される旨を添える）。FR-H02・H10 | M1（強制剥奪ボタンは M2、実行中タスクと中断ボタンは M4） |
| `/requests` | 接続要求の一覧（許可 / 拒否）。「未処理」と「履歴」のタブを持つ。FR-H03 | M1 |
| `/requests/history` | 接続要求の履歴（許可・拒否・失効・未処理のすべて）。届いた日時の新しい順に 1 ページ 20 件の表（届いた日時・デバイス名・tailnet IP・ユーザー・結果・処理した日時）で、読み取り専用。クエリ `page`（1 始まり。無い・数値でない・1 未満は 1、10000 を超える値は 10000 とみなす）。前へ・次へのリンクは、その向きのページがあるときだけ出る。範囲外のページは空の表示（200）。`HX-Request` ならフラグメント（`#request-history`。ページ送りのリンクが `hx-get` で差し替えて URL を更新する）、`HX-Boosted` とそれ以外はフルページ（履歴の復元もフルページ）。ポーリング（`/poll`）の対象ではない。監査ログの閲覧（`/audit`）とは別。FR-H03 | M1 |
| `/logs` | アプリのログ（運用ログ。NFR-O01）。日時・レベル・内容（属性つき）の表で、新しい順に 1 ページ 50 件、読み取り専用。画面にログファイルのパスと、「ログフォルダーを開く」ボタン（`POST /logs/open-folder`。§7.3。#54）を出す（ボタンは `#app-log` の外にあり、絞り込み・ページ送りで差し替わらない）。クエリ `level`（`all`（既定）・`warn`（WARN 以上）・`error`（ERROR のみ）。大文字小文字を区別せず、無い・未知の値は `all`）、`page`（1 始まり。無い・数値でない・1 未満は 1、100 を超える値は 100 とみなす）。前へ・次へのリンクは、その向きのページがあるときだけ出て、`level` を保つ。範囲外のページは空の表示（200）。ログファイルが無ければ空の表示。`HX-Request` ならフラグメント（`#app-log`。絞り込みとページ送りのリンクが `hx-get` で差し替えて URL を更新する）、`HX-Boosted` とそれ以外はフルページ（履歴の復元もフルページ）。ログの読み出しに失敗したら 500（理由は画面に出さない）。監査ログの閲覧（FR-AU01）とは別。FR-H13 | M1 |
| `/clients` | クライアント一覧。`/clients/{id}`: 詳細（有効化・承認モード・トークン）。FR-H04 | M1 |
| `/apps` | 起動許可アプリの一覧・追加フォーム（`HX-Request` なら一覧のフラグメント）。`/apps/new`: 追加フォーム、`/apps/{id}/edit`: 編集フォーム（`HX-Request` ならフォームのフラグメント。フルページは一覧の該当行が編集フォーム。対象が無ければ 404）。**起動の方式**のパネル（現在の方式・「ブラックリスト方式に切り替える…」「ホワイトリスト方式に戻す」）と、許可リストの下の**拒否リスト**のセクション（`/apps/denied`: 項目の種別〔パス / 実行ファイル名〕・値・編集・削除・追加フォーム。`HX-Request` ならセクションのフラグメント。`/apps/denied/{id}/edit`: その行が編集フォームのセクション。対象が無ければ 404。#88）。FR-H12 | M1.5 |
| `/approvals/{id}` | 承認ダイアログ（専用の Wails ウィンドウの中身。サイドバー・ヘッダーの無い簡素なレイアウト）。クライアント名・種別・要求の内容（`lease`: 「操作権（リース）の取得」）・残り時間（60 秒のカウントダウン）・許可 / 拒否のボタンだけを出し、秘密・パス・引数は出さない。`kind` は `lease` / `safety_check`（FR-G08）/ `judge_action`（FR-G12。M4）の 3 つで、見出しと要求の内容が違い（`data-approval-type` に種類）、`safety_check`・`judge_action` は `ApprovalRequest.Detail`（サービスが秘密・入力した文字列の本文・パス・引数を除いて渡す短い文。500 文字で切り、HTML エスケープして表示）と結果の説明も出す: `safety_check` は「クライアントの承認モードが『自動許可』でも省略されない。拒否・60 秒の無応答はタスクの失敗（`safety_check_denied`）」、`judge_action` は「拒否・無応答ならそのアクションは実行されず、タスクが失敗する」。`lease` は M3 のまま（`Detail` を持たず、結果の説明も出さない）。残り時間は HTMX が 1 秒ごとに `GET /approvals/{id}`（`HX-Request`）で再取得して `#approval-remaining` だけを差し替える（ボタンは差し替えない）。`id` が失効・解決済み・存在しない・`kind` が未知なら 410 `approval_timeout`（フルページは終了した旨の表示、HTMX の応答は `data-error-code` 付きのインラインアラート）。応答は `Cache-Control: no-store`。FR-H05 | M3 |
| `/audit` | 監査ログ一覧（ホスト GUI だけ。リモートのルーターには無い）。日時（`from` / `to`。RFC 3339 のテキスト入力）・クライアント・種別・結果・イベント名で絞り込み、`ts` 降順の表（日時はホストのローカル時刻・クライアント名（スナップショット）・種別・イベント・結果バッジ（`ok` は ok、`denied` は warn、`error` は danger）・所要時間・サムネイルの有無）と「前へ／N ページ目／次へ」（`molecules.Pager`。`cursor` は前向きだけなので、前へは `back`（そこまでに通った 2 ページ目以降の先頭の `cursor`。繰り返しのクエリ）をたどって戻る。1 ページに収まる一覧には出さない。#167）。`HX-Request` なら `#audit-list` のフラグメント。`/audit/{id}`: 詳細（日時・種別・イベント・操作主体・クライアント名・セッション・リース・ツール・結果・エラーコード・所要時間・引数のキー・値の表・サムネイルの `<img src="/audit/{id}/thumbnail">`）。サイドバーの「監査ログ」。FR-AU05 | M3（#72） |
| `/settings` | 設定。FR-S | M1〜 |
| `/update` | 更新の確認・適用。FR-H09。現在の版・チャネル（正式版 / ナイトリー）・適用方法・最後の確認の時刻（未確認なら「未確認」）・新版（版・公開日時・リリースノートの要約・署名の検証結果）と、「今すぐ確認」（`POST /update/check`）・「更新する」（署名を検証できた新版があるときだけ。確認モーダル `GET /update/apply/confirm` を経て `POST /update/apply`）。サイドバーに「更新」。リリースノートは GitHub の Release 由来の外部文字列なので HTML エスケープして表示する（`<pre>`）。確認に失敗したとき（オフライン・非公開のリポジトリ・不正な応答）は、理由の短い文を出す（URL・応答の本文は出さない）。署名鍵が未設定のときは「署名鍵が未設定」と出し、「更新する」を出さない。`dev` ビルドは確認・適用のボタンを出さない | M3（#74） |
| `/tasks` | タスク一覧（新しい順に 50 件。クエリ `cursor`（不透明な文字列。不正は 422 `invalid_argument`）で次のページ、`back`（そこまでに通った 2 ページ目以降の先頭の `cursor`。繰り返しのクエリ。`cursor` なし・100 件超は 422）で「前へ」（`molecules.Pager` の「前へ／N ページ目／次へ」。#167）。HTMX の部分更新は `#task-list`、`hx-boost` は本文、それ以外はフルページ）。依頼元・指示の先頭 80 文字・状態・ステップ数 / 上限・開始・所要時間の表と詳細へのリンク。`/tasks/{id}`: 詳細（指示、状態、モデル、上限、`step_count`（= `fast_steps` + `openai_steps`）と内訳、`handoff_reason`（8 種の説明付き。無ければ出さない）、使用トークン、最終回答（`completed` のときは「モデルの申告であり、成否の確認は呼び出し側の責任」の注意書きを添える。FR-G13）、`error_code`（既知は説明付き）、作成・開始・終了の時刻、ステップの表（`step_no` 昇順の経路 `fast` / `openai`・アクションの要約・結果・引数（監査が伏せたもの）・`/audit/{audit_id}` へのリンク・サムネイルがあれば `/audit/{audit_id}/thumbnail`）。実行中・承認待ちは状態の行に中断ボタン）。無い `id` は 404 `not_found`。指示・最終回答・ステップの文字列は HTML エスケープし、入力した文字列の本文・要素の値は出さない（FR-G23）。FR-H10 | M4 |
| `/agent` | エージェント設定（**接続方式の選択**、**ChatGPT のプランのカード**〔`#chatgpt-card`。状態・サインイン / 解除・使用量の上限の表示と対応・ワークスペースのポリシー拒否のときの「Codex 経由で使う」の案内・モデルの選択〕、**Codex 経由のカード**〔`#codex-card`。エンジンの取得・状態・サインイン / サインアウト・使用量の上限の表示と対応・モデルの選択〕、有効化と同意、OpenAI API キー、モデル、上限、`keep_screenshots`、Judge のリスト、**高速パス**: 有効化と同意、TypeSafe API キー、モデル、最小確信度、最大ステップ、除外ラベル）。FR-H11 | M4 |
| `/live` | ライブ操作（#313。FR-H14・FR-LV）。方式（操作する `act` / 教えるだけ `guide`）と文字の指示での開始、**声のカード**（同意・声の開始 / 停止・途中の文字と確定した発話・使えない理由。ホスト GUI だけ。`<remo-live-voice>`）、実行中のタスクの様子（方式・状態・ステップ数・届けた指示・印の数・結果）、追加の指示の入力欄、停止ボタン。ルートは §7.7。操作主体は常にホスト | M6 |
| `/poll` | ホスト GUI の更新（OOB のフラグメント。§7.4） | M1 |
| `/events` | SSE（§7.4）。ホスト GUI のレイアウトは購読しない | M1 |

### 7.2 接続要求とクライアント

| メソッド | パス | リクエスト（フォーム） | 応答 |
|---------|------|-----------------------|------|
| POST | `/requests/{id}/approve` | `approval_mode`（`always` / `first_time` / `auto`、既定 `always`。空は `always`。定義外は 422 `invalid_argument`。**M3 から**選べる（M1・M2 のフォームは `always` だけ）。許可した時点で `clients.approval_mode` に保存する。FR-H03）、`web_enabled`、`mcp_enabled`、`agent_enabled`（既定 off。`run_task` の可否に効く（M4。M1〜M3 は保存だけで効果がない）。FR-A09）、`display_name` | 200 一覧フラグメント（クライアントを登録し、要求を `approved`）。要求が `pending` でなければ 409 `conflict` |
| POST | `/requests/{id}/deny` | なし | 200 一覧フラグメント（`denied`。24 時間は同デバイスの再要求を作らない） |
| PATCH | `/clients/{id}` | `web_enabled`、`mcp_enabled`、`agent_enabled`（`run_task` の可否に効く（M4。M1〜M3 は保存だけで効果がない）。FR-A09。`agent_enabled` を外すと、そのクライアントの実行中のタスクを中断する）、`approval_mode`（M3 から。`always` / `first_time` / `auto`、定義外は 422 `invalid_argument`）（いずれか。`approval_mode` を変えると `approved_at` を NULL に戻し、監査 `client.update` の `detail` に `approval_mode_before`・`approval_mode` を入れる。同じ値の保存では戻さない） | 200 クライアントのフラグメント。Web / MCP を無効にしたクライアントのセッションは即時に切断（そのクライアントの実行中のエージェントのタスクも中断する（FR-G10）。`agent_enabled` の変更ではセッションを切断しない） |
| POST | `/clients/{id}/approval/reset` | なし | 200 クライアントのフラグメント（`first_time` で承認済みのときだけ。`approved_at` を NULL に戻し、次のリース取得から再び承認が要る。破壊的ではないので確認モーダルは挟まない。詳細ページからは `?view=detail`）。`first_time` でない・承認済みでなければ 409 `conflict`、クライアントが無ければ 404。監査は `approval.reset`（`kind = lease`、`actor_type = host`。`detail` に `client_id`・取り消した `approved_at`）と運用ログ `client approval reset`。拒否・タイムアウト直後のクールダウン（30 秒）も解く |
| DELETE | `/clients/{id}` | なし | 200（許可リストから除外。トークンは `CASCADE` で削除、セッション・タスクは切断・中断） |
| POST | `/clients/{id}/tokens` | `label`\*、`expires_in_days`（既定 90、`never` で無期限） | 200 **トークン平文を一度だけ表示するフラグメント**。`Cache-Control: no-store`。ラベル重複は 409。以後は `token_prefix` のみ表示 |
| DELETE | `/clients/{id}/tokens/{token_id}` | なし | 200 トークン一覧のフラグメント（`revoked_at` を設定。当該トークンの MCP セッションは切断） |

#### 起動許可アプリ（M1.5。FR-H12）

登録・変更・削除、起動の方式の切り替え、拒否リストの登録・変更・削除は GUI ルーターだけ。リモートルーター・MCP には対応する経路を作らない（下の `/apps/mode`・`/apps/denied*` の 8 ルートも、リモートルーターには**存在しない**）。フォームの値は `application/x-www-form-urlencoded`。検証の規則は FR-H12（表示名 1〜64 文字・重複不可、実行ファイルは絶対パスのローカル `.exe` で存在すること、引数は 1 行 1 引数で 32 個・合計 8,192 文字まで、作業ディレクトリは絶対パスの既存ディレクトリ）。

| メソッド | パス | リクエスト（フォーム） | 応答 |
|---------|------|-----------------------|------|
| POST | `/apps` | `label`\*、`exe_path`\*、`args`（改行区切り。LF・CRLF どちらも可、空行は無視）、`working_dir` | 200 一覧のフラグメント（追加した行を含む。追加フォームを空に戻す OOB とトーストを添える）。検証エラーは 422（フォーム自身を入力値と項目別のメッセージで再描画）。登録が 50 件に達していれば 409 `conflict`（NFR-C06） |
| PUT | `/apps/{id}` | 同上（全項目を置き換える） | 200 行のフラグメント（トーストを添える）。422 は同上（編集フォームを再描画）。対象が無ければ 404（`data-error-code="not_found"`）。実行ファイルを変えても `id` は変わらない |
| GET | `/apps/{id}/delete/confirm` | なし | 200 確認モーダル（フラグメント）。対象が無ければ 404 |
| DELETE | `/apps/{id}` | なし | 200 一覧のフラグメント（モーダルを閉じる OOB とトーストを添える）。対象が無ければ 404。起動済みのプロセスには影響しない |
| POST | `/apps/pick-file` | `form_id`（入力欄の `id` の元。`app-form-` で始まる値だけ受け付け、それ以外は `app-form-new` にする。HTMX が送る） | ネイティブのファイル選択ダイアログ（`.exe` のフィルター。メインウィンドウに対してモーダル）を開き、**選ばれたパスを入れた `exe_path` の入力欄**のフラグメントを 200 で返す（利用者は手入力と同じように編集できる）。キャンセルは 204（差し替えない）。ダイアログが閉じるまで応答を返さない。選択だけでは何も登録せず、保存は `POST /apps` / `PUT /apps/{id}` |
| PUT | `/apps/mode` | `mode`\*（`allowlist` / `denylist`。定義外は 422 `invalid_argument`） | 200 「起動の方式」のパネル（`#launch-mode`）のフラグメント（拒否リストのセクションを OOB で、確認モーダルを閉じる OOB とトーストを添える）。変更があれば `settings.launch_mode.update` を監査する（値が変わらないときは監査しない）。監査の行は設定の書き込みのあとに同期で書き、書けなければ設定を元の方式へ戻して 503 `audit_unavailable`（アラートは「監査ログに書き込めないため、起動の方式は変更しませんでした」の旨。#174。fail-closed。§7.3 の冒頭）。戻す書き込みも失敗したときは 503 `audit_unavailable` に「監査ログに書き込めず、起動の方式を元に戻すこともできませんでした。現在の状態を確認してください」のアラートを返し、方式のパネルと拒否リストのセクションを、保存された実際の方式で OOB に差し替える（「変更しませんでした」とは言わない）。同じ画面からの並行する切り替えは直列に処理する（ロールバックが他の成功した切り替えを取り消さない）。`denylist` へ切り替えるフォームは確認モーダル（下）の確定ボタンだけが送り、`allowlist` へ戻すボタンは確認を挟まない。起動済みのプロセスには影響しない |
| GET | `/apps/mode/confirm` | クエリ `mode=denylist` | 200 確認モーダル（フラグメント）。ブラックリスト方式にすると、拒否リストに載せたアプリ以外はリモートの AI が `path` を指定して何でも起動できること（`cmd.exe`・`powershell.exe` などのコマンドインタープリタも、拒否リストに載せない限り起動できること）、引数・作業ディレクトリは渡せないこと、いつでもホワイトリスト方式に戻せることを書く。確定ボタンが `PUT /apps/mode`（`mode=denylist`） |
| GET | `/apps/denied` | なし | 200 拒否リストのセクション（フラグメント。編集のキャンセルが使う。`HX-Request` でなければフルページ） |
| POST | `/apps/denied` | `value`\*（「パスまたは実行ファイル名」の 1 項目。`\` `/` `:` を含めばパス、含まなければ実行ファイル名として扱う） | 200 拒否リストのセクション（追加した行を含む。トーストを添える）。検証エラー（空・形の不正・重複）は 422（セクションを入力値とメッセージで再描画）。登録が 200 件に達していれば 409 `conflict`。`settings.launch_denylist.create` を監査する |
| GET | `/apps/denied/{id}/edit` | なし | 200 その行が編集フォームのセクション（フラグメント）。対象が無ければ 404 |
| PUT | `/apps/denied/{id}` | `value`\*（同上。種別は値から決め直す） | 200 拒否リストのセクション（トーストを添える）。422・重複は `POST /apps/denied` と同じ。対象が無ければ 404。`settings.launch_denylist.update` を監査する |
| GET | `/apps/denied/{id}/delete/confirm` | なし | 200 確認モーダル（フラグメント）。対象が無ければ 404 |
| DELETE | `/apps/denied/{id}` | なし | 200 拒否リストのセクション（モーダルを閉じる OOB とトーストを添える）。対象が無ければ 404。`settings.launch_denylist.delete` を監査する |

- 一覧・編集の HTML は、ホスト所有者だけが見るため実行ファイルのパス・引数・作業ディレクトリを表示する（リモートには出さない）
- 追加・変更・削除はすべて `actor_type = host`、`kind = settings` で監査する（`settings.launchable_app.create` / `.update` / `.delete`。FR-AU06）。監査の行は変更のあとに同期で書き、書けなければ変更を元に戻して 503 `audit_unavailable`（#182。§7.3 の冒頭）。選択ダイアログの操作は監査しない（登録されたときに記録する）。起動の方式の切り替えと拒否リストも同じ扱い（#88）: `settings.launch_mode.update`（`detail` は `{ "from", "to" }`。**方式が実際に変わったときだけ**記録する。**同期で書き、書けなければ切り替えを戻して失敗を返す**〔fail-closed。#174〕）、`settings.launch_denylist.create` / `.update` / `.delete`（`detail` は `{ "id", "kind", "value" }`。`.update` は変更前の `before_kind` / `before_value` も付く）
- 許可リストはホスト所有者だけが変えるため、`GET /poll` の対象に追加しない（一覧の更新は操作の応答のフラグメントで行う）
- キルスイッチ中も登録・編集・削除はできる（止めるのはリモートからの起動。FR-H06）
- 注意書き: 追加・編集のフォームに、`cmd.exe`・`powershell.exe` などコマンドインタープリタやスクリプトホストを登録すると任意コードの実行を許すことになる旨の注意を常時表示する（FR-H12、NFR-S20）。拒否リストのセクションには、拒否リストはブラックリスト方式のときだけ効くこと、ブラックリスト方式では拒否リストに載せたもの以外の（`cmd.exe`・`powershell.exe` などのインタープリタを含む）プログラムを AI が起動できること、実行ファイルを**名前を変えてコピーしたもの**は実行ファイル名の項目では検出できないことを常時表示する
- 起動の方式（設定 `launch.mode`。値は JSON の文字列 `"allowlist"`（既定。行が無いとき・読めない値・定義外の値も同じ）/ `"denylist"`）は、この GUI ルーターの `PUT /apps/mode` だけが書く。MCP・Web UI・`PUT /settings` では変えられない。拒否リストの登録は 200 件まで（超えると 409 `conflict`）。同じ種別で、大文字小文字・区切り文字（`/` と `\`）の違いを無視した値が同じものは重複として 422。`path` の項目は、登録時にファイルが固定ディスク上に実在すれば実体のパスで、そうでなければ入力の綴り（区切りを `\` にそろえ、連続した区切りを 1 つにする）で保存する。実行ファイル名の項目は、フォルダーを含まず `.exe` で終わる 255 文字までの名前

### 7.3 リース・キルスイッチ・承認・タスク・設定・監査・更新

**設定の変更は監査に書けなければ成立しない（fail-closed。#174・#182）**: ホスト所有者の設定変更の GUI ルート（`PUT /settings`、`PUT /agent`、`PUT` / `DELETE /agent/api-key`、`PUT /agent/fastpath`、`PUT` / `DELETE /agent/fastpath/api-key`、`/apps` と `/apps/denied` の登録・変更・削除、`PUT /apps/mode`）は、変更を書いたあとに監査の行を同期で書き、書けなければ変更を元に戻して 503 `audit_unavailable` を返す（アラートは「監査ログに書き込めないため、〈対象〉は変更しませんでした。時間をおいてやり直してください。」の旨。対象は設定・起動の方式・起動許可リスト・拒否リスト・エージェントの設定・高速パスの設定・API キーの登録状態）。成功（200）を返すのは、変更と監査の行がそろったときだけ。戻す書き込みも失敗したときも 503 `audit_unavailable` で、アラートは「監査ログに書き込めず、〈対象〉を元に戻すこともできませんでした。現在の状態を確認してください。」の旨（変更が残っている可能性がある。警告文だけで、画面の再描画はしない。`PUT /apps/mode` だけは実際の方式のパネルも差し替える）。同じ対象への並行する変更は直列に処理する（ロールバックが他の成功した変更を取り消さない）。`PUT /settings` の `server.port` などの `OnChange`（再 Listen・ホットキーの再登録）は、監査に書けたあとにだけ実行する。対象にしないもの: キルスイッチの発動・解除、システム側のエージェント・高速パスの無効化（401）、クライアントの管理（§7.2。`client.*`）は従来どおり（データ設計 §監査の「設定変更の監査は fail-closed」）。

| メソッド | パス | リクエスト | 応答 |
|---------|------|-----------|------|
| GET | `/lease/revoke/confirm` | なし | 200 強制剥奪の確認モーダル（フラグメント。保持者の名前を表示し、`agent` ならタスクが中断される旨を添える。確定のボタンが `POST /lease/revoke`）。剥奪できる保持者（`mcp` / `web` / `agent`）がいなければ 409 `conflict`（モーダルなし） |
| POST | `/lease/revoke` | なし | 200 リースのフラグメント（`#lease` の中身。保持者を剥奪して空きにする。`agent` ならタスクを中断。確認モーダルを閉じる OOB を添える）。**M2 から**（FR-H02、FR-L06）。操作主体は `host` で、監査は `lease.revoke`（`actor_type = host`）。**保持者がいなければ何もせず 200**（冪等。トーストも出さない）。剥奪できるのは `mcp` / `web` / `agent` の保持者（保持者の種別から決める）で、`agent` の剥奪はそのタスクを `cancelled` にする（M4。FR-L08）。成功すると「操作権を剥奪しました。」のトーストを OOB で添える |
| POST | `/logs/open-folder` | なし（本文・クエリ・パスを読まない） | 200（OOB のトースト「ログフォルダーを開きました。」だけ。ボタンは `hx-swap="none"`）。**ログ画面（FR-H13）のボタンの操作で、開く場所は実装（`service.AppLog.OpenFolder` の実体 `app.LogReader`）が固定する**: ログファイルのあるフォルダー（`%LOCALAPPDATA%\puppet-remo\logs\`）ちょうど 1 つを OS のファイルマネージャー（Windows は `ShellExecute` の `open`。シェル・コマンドラインを経由しない）で開く。パス・ファイル名・フォルダーをリクエストで指定する手段は無く、ファイルは開かず、フォルダーは作らない。フォルダーが無ければ 404 `not_found`（「ログフォルダーが見つかりません。」）、それ以外の失敗は 500 `internal`（「ログフォルダーを開けませんでした。」）で、どちらもエラーのインラインアラート（固定の文言。パス・OS のエラー文は出さない）。GUI ルーターだけにあり（リモートルーターに同名の経路は作らない）、POST だけ（GET は 404）。ログの内容は変えず、監査はしない（設定・状態を変えない）。FR-H13 |
| POST | `/killswitch/trigger` | なし | 200 ダッシュボードのフラグメント（FR-H06 の手順。1 秒以内） |
| POST | `/killswitch/release` | なし | 200（解除。受付を再開）。ダッシュボードのキルスイッチのパネルを返し、ヘッダーのバッジの更新・確認モーダルを閉じる・トーストを OOB で添える |
| GET | `/killswitch` | なし | 200 キルスイッチのパネルのフラグメント。発動中は解除のボタンだけ、そうでなければ発動のボタンだけを含む。画面の更新は `GET /poll`（§7.4）が OOB で差し替える |
| GET | `/killswitch/release/confirm` | なし | 200 解除の確認モーダル（フラグメント）。発動中でなければ 409 `conflict` |
| GET | `/clients/{id}/delete/confirm`、`/clients/{id}/tokens/{token_id}/revoke/confirm` | なし | 200 確認モーダル（破壊的な操作は、サーバーが描画したモーダルの確定ボタンだけが実際の `DELETE` を送る。frontend.md §5.4）。対象が無ければ 404 |
| POST | `/approvals/{id}/allow` | なし | 200 ダイアログを閉じる指示（`HX-Trigger: closeWindow`。本文は「許可しました。」）。`Approval.Resolve(id, true)` を呼び、リースの取得が `held` になる。`id` が失効（60 秒）・解決済み・存在しないなら 410 `approval_timeout`（`HX-Trigger` なし。インラインアラート） |
| POST | `/approvals/{id}/deny` | なし | 同上（拒否。`Approval.Resolve(id, false)`。取得は `approval_denied`） |
| GET | `/tasks/{id}/cancel/confirm` | なし | 200 中断の確認モーダル（フラグメント。確定のボタンが `POST /tasks/{id}/cancel` を送り、`#task-status-{id}` を `outerHTML` で差し替える）。無いタスクは 404 `not_found`、終了済みは 409 `conflict`（モーダルなし） |
| POST | `/tasks/{id}/cancel` | なし | 200 タスクの状態の 1 行（`[data-task-status]`。状態バッジ・ステップ数 / 上限・経過時間。中断できる状態なら中断ボタン）と、完了のトースト（OOB）。ダッシュボードの実行中タスクと詳細の先頭が同じ部品で、中断のボタンは確認モーダル（`GET /tasks/{id}/cancel/confirm`）を開き、確定のボタンが `#task-status-{id}` を `outerHTML` で差し替える（応答は `#modal-root` も OOB で空にする）。操作主体は `host` で、監査は `TaskAdmin.CancelByHost` が記録する。**終了済みなら現在の状態をそのまま返し**（冪等。トーストは「すでに終了しています」）、中断した（`cancelled`）ときは「タスクを中断しました。」、まだ終わっていないときは「タスクの中断を要求しました。」。無い `id` は 404 `not_found`（エラーのインラインアラート。確認モーダルを開いたままにしないよう、応答は `#modal-root` を空にする OOB も添える）。M4 |
| PUT | `/settings` | `server.port`（1024〜65535）、`killswitch.hotkey`、`screenshot.max_dimension`（256〜4096）、`lease.idle_timeout_sec`（30〜3600）、`viewer.default_quality`、`viewer.default_fps`、`audit.thumbnails_enabled`、`audit.record_text`、`audit.retention_days`、`audit.thumbs_max_bytes`、`file_transfer.root`（ファイル転送の置き場所。ローカルの絶対パス。UNC・ドライブの直下は不可。空なら既定の `%LOCALAPPDATA%\PuppetRemo\inbox`。FR-S24）、`file_transfer.max_file_bytes`（1〜2^53。既定 104857600）、`file_transfer.max_total_bytes`（1〜2^53。既定 1073741824）、`command.enabled`（チェックボックス。外れていると off。既定 off。コマンド実行を認める。FR-S25。#265）、`command.allowlist_path`（許可リストのファイル。ローカルの絶対パス。UNC・ドライブの直下は不可。空なら既定の `%LOCALAPPDATA%\puppet-remo\commands.json`）、`update.apply_mode`、`update.channel`（`stable` / `nightly`）、`hostinput.pause_enabled`（チェックボックス。外れていると off。FR-M30）、`hostinput.pause_idle_sec`（1〜600）、`autostart`（OS のスタートアップ登録）。ログのレベル（NFR-O01）は設定項目ではなく、環境変数 `PUPPET_REMO_LOG_LEVEL` で指定する（受け付けない） | 200 フォームのフラグメント。検証エラーは 422 のフラグメント（項目別のメッセージ）。`server.port` の変更は再 Listen する |
| PUT | `/agent` | `enabled`、`consent`（`enabled` を on にするときは必須のチェック。文面は接続方式が `chatgpt`・`chatgpt-codex` のときは ChatGPT のプランの使用量が使われる旨を含む。FR-G14）、`model`（接続方式 `openai_api_key` 用。FR-S11）、`max_steps`（1〜500）、`max_duration_sec`（30〜7200）、`keep_screenshots`（1〜10。FR-S19。`chatgpt-codex` では効かない）、`deny_processes`、`approve_processes`（改行区切り） | 200 フラグメント。選んだ接続方式が使えない状態（`openai_api_key` で API キー未登録、`chatgpt` で未サインイン・認可切れなど、`chatgpt-codex` でエンジン未取得・未サインイン・認可切れなど）で `enabled` にしようとすると 409 `agent_disabled`。同意なしは 422。有効化時は `agent.consent_at` と監査記録（FR-G14） |
| PUT | `/agent/api-key` | `api_key`（伏せ字の入力） | 200 「登録済み」のフラグメント。**値は応答・ログ・監査に出さない**。資格情報マネージャーに保存し、保存に失敗したら 500 `internal` |
| DELETE | `/agent/api-key` | なし | 200（資格情報を削除し、エージェントを無効にする。実行中のタスクは中断） |
| PUT | `/agent/fastpath` | `enabled`、`consent`（`enabled` を on にするときは必須のチェック。エージェントの `consent` とは別）、`model`（既定 `jev-1.13`。FR-S15）、`min_confidence`（0〜1、既定 0.7。FR-S16）、`max_steps`（1〜500、既定 15。FR-S17）、`excluded_labels`（改行区切り。FR-S18） | 200 フラグメント。TypeSafe API キー未登録で `enabled` にしようとすると 409 `conflict`、同意なしは 422（項目別メッセージ）。on にしたとき `agent.fastpath.consent_at`（UTC ミリ秒）を記録し、off にしたとき削除する。どちらも高速パス用の別の監査イベントを残す（FR-G22）。エージェント自体の有効・無効とは独立 |
| PUT | `/agent/fastpath/api-key` | `api_key`（伏せ字の入力） | 200 「登録済み」のフラグメント。**値は応答・ログ・監査に出さず、登録後は表示しない**。資格情報マネージャーのターゲット `puppet-remo/typesafe:puppet-remo` に保存し、保存に失敗したら 500 `internal`。登録だけでは高速パスは有効にならない（`enabled` と同意が別に要る） |
| DELETE | `/agent/fastpath/api-key` | なし | 200（資格情報を削除し、`agent.fastpath.enabled` を off、`consent_at` を削除する。実行中のタスクは失敗させず、以後の高速ステップを行わず OpenAI で続行する） |
| PUT | `/agent/connection` | `connection`（`chatgpt` / `chatgpt-codex` / `openai_api_key`。定義外は 422 `invalid_argument`）、`confirmed`（`openai_api_key` にするときだけ必須。**確認モーダル（`GET /agent/connection/api-key/confirm`）の確定ボタンだけが付ける隠し値 `1`**。付いていなければ 422 `invalid_argument` で、設定は変わらない。通常の設定フォームは送らない）、`reason`（確認モーダルが付ける `usage_limit` / `manual`。監査用。既定 `manual`） | 200 `#agent-sections`（モーダルを閉じる・トーストを OOB で添える）。`openai_api_key` にするときに OpenAI API キーが未登録なら 409 `conflict`。**保存するのは `agent.connection` だけ**（エージェントの有効・同意・ChatGPT のトークン・Codex のエンジンとサインインは変えない）。実行中のタスクは自身の接続方式のまま続く（FR-G25）。**`chatgpt` ↔ `chatgpt-codex` の切り替えは確認なし**（`confirmed` は要らない。どちらも ChatGPT のプランの使用量で API 課金ではない。公式のカードの「Codex 経由で使う」〔FR-G40〕もこのルートに `connection=chatgpt-codex` を送る）。`chatgpt` へ戻すのも確認なし。監査 `agent.connection`（`detail`: `from`・`to`・`reason`。`actor_type = host`。FR-G30・FR-AU01）。FR-S20・NFR-S22 |
| GET | `/agent/connection/api-key/confirm` | クエリ `reason`（`usage_limit` / `manual`。既定 `manual`） | 200 確認モーダル（フラグメント。サーバーが描画）。以後のタスクが OpenAI API の従量課金になること・ChatGPT のプランの使用量は使われないこと・ツール（`computer`）と API の安全チェックが変わること・止まったタスクは再開されない（もう一度 `run_task` が要る）ことを書く。確定のボタンが `PUT /agent/connection`（`connection=openai_api_key`、`confirmed=1`、`reason`）を送る。OpenAI API キーが未登録、または接続方式がすでに `openai_api_key` なら 409 `conflict`（モーダルなし）。FR-G30 (4) |
| POST | `/agent/chatgpt/signin` | なし（本文・クエリを読まない） | 200 ChatGPT のカード（`#chatgpt-card`。状態 `signing_in`。「中止」つき）。システムの既定ブラウザで、**アプリが組み立てた認可の URL 1 つだけ**（`https://auth.openai.com/api/accounts/authorize…`。FR-G28 (3)。リクエストで変えられない）を開き、コールバックの受信口（§7.6。ポートは `1455` → `1457` → 空きポート）を開く。サインインの完了は `/poll` の `rev_chatgpt`（§7.4）で画面に反映する。コールバックの `error` がワークスペースのポリシーによる拒否のときは `signed_out` のカードに Problem `policy_denied` と「Codex 経由で使う」の案内（FR-G40。接続方式は自動では変えない）。状態が `signed_out`・`reauth_required` 以外（進行中を含む）なら 409 `conflict`。ブラウザを開けなかったときは `signed_out` のカードとエラーのインラインアラート（URL・パラメーターは出さない）。監査 `agent.chatgpt.signin_start`（FR-AU01） |
| POST | `/agent/chatgpt/signin/cancel` | なし | 200 カード（`signed_out`）。受信口を閉じる。進行中でなければ何もせず 200（冪等）。監査 `agent.chatgpt.signin`（`result = denied`、`detail.reason = cancelled`） |
| GET | `/agent/chatgpt/signout/confirm` | なし | 200 確認モーダル（解除すると、実行中の ChatGPT 経路のタスクが中断されること・ChatGPT 側の失効を試みること・再サインインまで `run_task` が `agent_disabled` になることを書く。チェックボックス「別のアカウントでサインインする」〔`forget_account`〕）。状態が `signed_out` なら 409 `conflict`。FR-G29 (6) |
| DELETE | `/agent/chatgpt` | `forget_account`（チェックボックス。送られたら on） | 200 カード（`signed_out`）。モーダルを閉じる・トーストを OOB で添える（ChatGPT 側の失効を確認できたか。確認できないときは FR-G29 の文言）。**FR-G29 (6) の手順**（実行中タスクの中断 → 失効 → ローカルのトークン削除。`forget_account` なら `client_id`・`sub`・メールも削除）。`agent.enabled`・`agent.consent_at`・`agent.connection` は変えない。状態が `signed_out` なら 409 `conflict`。失効の失敗は 200 のまま（ローカルの削除は完了する）。監査 `agent.chatgpt.signout`（`detail`: `revoked`〔失効を確認できたか〕・`forget_account`・`cancelled_task`〔中断したタスクの ID〕） |
| POST | `/agent/chatgpt/resume` | なし | 200 カード（`connected`）。`usage_limited` を解除する（使えるかは次のタスクの最初の呼び出しで分かる。FR-G30 (3)）。`usage_limited` でなければ 409 `conflict`。監査 `agent.chatgpt.resume` |
| POST | `/agent/chatgpt/open-usage` | なし（本文・クエリ・パスを読まない） | 200（OOB のトースト「ChatGPT の使用量の設定を開きました。」だけ。`hx-swap="none"`）。**開く先は実装が固定する `https://chatgpt.com/settings/usage` の 1 つ**で、リクエストで指定する手段は無く、トークン・クエリを付けない（`POST /logs/open-folder` と同じ作り。NFR-S21）。開けなければ 500 `internal` のエラーのインラインアラート |
| GET | `/agent/chatgpt/models` | なし | 200 モデルの選択肢のフラグメント（同じ Bearer で `GET https://api.openai.com/v1/models` を呼び、`visibility` が `list` のものの `slug`・`display_name`。サーバーの並び順のまま。FR-G26）。更新が必要なら先に更新する（FR-G29）。状態が `connected` でなければ 409 `conflict`。取得に失敗したら現在の値だけの選択肢とエラーのインラインアラート（本文・トークンは出さない） |
| PUT | `/agent/chatgpt` | `model`（`GET /agent/chatgpt/models` の `slug`） | 200 カード。一覧に無い値は 422 `invalid_argument`（FR-G26）。`agent.chatgpt.model` を保存する（FR-S21） |
| POST | `/agent/chatgpt/welcome/dismiss` | なし | 200（初回のサインイン後の確認モーダルを閉じる OOB。`agent.chatgpt.welcome_shown` を保存し、以後は出さない。FR-G28 (7)） |
| POST | `/agent/codex/install` | なし（本文・クエリを読まない） | 200 Codex のカード（`#codex-card`。エンジン `installing`・進捗・「中止」つき）。固定版（`rust-v0.164.0`）のエンジンの取得を非同期で始める（取得元・検証・置き場所は FR-G32。リクエストで変えられない）。完了・失敗は `/poll` の `rev_codex`（§7.4）で画面に反映する。エンジンの状態が `unsupported`（この OS・CPU に公式のエンジンが無い）・`installing` なら 409 `conflict`。監査 `agent.codex.install`（FR-AU01） |
| POST | `/agent/codex/install/cancel` | なし | 200 カード（エンジン `missing` / 取得前の状態）。取得を中止する。進行中でなければ何もせず 200（冪等） |
| POST | `/agent/codex/signin` | なし（本文・クエリを読まない） | 200 Codex のカード（状態 `signing_in`。「中止」つき）。app-server の `account/login/start`（`type: chatgpt`）が返した認可の URL を、システムの既定ブラウザで開く（`https` の URL だけ。URL はログ・監査・応答に出さない。FR-G36）。完了は `account/login/completed` で受け、`/poll` の `rev_codex` で画面に反映する。エンジンが `installed` でない、または状態が `signed_out`・`reauth_required` 以外なら 409 `conflict`。ブラウザを開けなかったとき・app-server を起動できなかったときは `signed_out` のカードとエラーのインラインアラート（URL・パスは出さない）。監査 `agent.codex.signin_start`（FR-AU01） |
| POST | `/agent/codex/signin/cancel` | なし | 200 カード（`signed_out`）。`account/login/cancel` を頼む。進行中でなければ何もせず 200（冪等）。監査 `agent.codex.signin`（`result = denied`、`detail.reason = cancelled`） |
| GET | `/agent/codex/signout/confirm` | なし | 200 確認モーダル（サインアウトすると、実行中の Codex 経路のタスクが中断されること・再サインインまで `run_task` が `agent_disabled` になることを書く。チェックボックス「取得した Codex のエンジンと専用データも削除する」〔`remove_engine`〕）。状態が `signed_out` でエンジンも無いなら 409 `conflict`。FR-G36 (2) |
| DELETE | `/agent/codex` | `remove_engine`（チェックボックス。送られたら on） | 200 カード。モーダルを閉じる・トーストを OOB で添える。**FR-G36 (2) の手順**（実行中タスクの中断 → `account/logout` → `remove_engine` なら app-server を止めてエンジンと専用の `codex-home`・`codex-work` を削除）。`account/logout` が失敗したときは何も削除せずエラーのインラインアラート。状態が `signed_out` でも `remove_engine` だけの削除はできる（`signed_out` で `remove_engine` なしなら 409 `conflict`）。`agent.enabled`・`agent.consent_at`・`agent.connection` は変えない。監査 `agent.codex.signout`（`detail`: `remove_engine`・`cancelled_task`〔中断したタスクの ID〕） |
| POST | `/agent/codex/resume` | なし | 200 カード（`connected`）。`usage_limited` を解除する（使えるかは次のタスクの最初の呼び出しで分かる。FR-G39）。`usage_limited` でなければ 409 `conflict`。監査 `agent.codex.resume` |
| GET | `/agent/codex/models` | なし | 200 モデルの選択肢のフラグメント（app-server の `model/list` の `slug`・`display_name`。サーバーの並び順のまま。FR-G36 (4)）。状態が `connected` でなければ 409 `conflict`。取得に失敗したら現在の値だけの選択肢とエラーのインラインアラート（本文・トークンは出さない） |
| PUT | `/agent/codex` | `model`（`GET /agent/codex/models` の `slug`） | 200 カード。一覧に無い値は 422 `invalid_argument`。`agent.codex.model` を保存する（FR-S23） |
| GET | `/audit` | クエリ: `from`, `to`（RFC 3339）、`client_id`, `kind`, `result`, `q`（イベント名の部分一致）、`cursor`, `limit`（既定 50、最大 200） | 200 一覧フラグメント（`ts` 降順。`cursor` は最後の `id`）。**M3（#72）の実装**: `HX-Request`（履歴の復元を除く）は `#audit-list` のフラグメント、`HX-Boosted` とそれ以外（履歴の復元を含む）はフルページ。範囲外・結果なしは空の表示（200）。不正な値（RFC 3339 でない `from` / `to`・未知の `kind`（`auth` / `client` / `token` / `lease` / `tool` / `input` / `agent` / `killswitch` / `settings` / `update`）・未知の `result`（`ok` / `denied` / `error`）・数値でない・負の `limit` / `cursor`）は 422（同じフラグメントを項目別のメッセージ（`data-field-error`）付きで描き直し、読み出しはしない）。`limit` は 200 を超えると 200。`from` / `to` は RFC 3339 のテキスト入力で、URL にもそのまま出る（ブラウザの日時入力欄への変換・ホストのタイムゾーンの補完はしない）。ページ送りの URL は今の絞り込みと、移る先の `cursor`・`back` を持つ。`back` は `cursor` なしでは受け付けない（422 `invalid_argument`。100 件まで） |
| GET | `/audit/{id}` | なし | 200 詳細のページ（`HX-Request` は `#main` の中身）。対象が無い・`id` が正の整数でないときは 404（`data-error-code="not_found"`）。引数は `AuditReader` が秘密を伏せた値だけを、キーの昇順で出す（HTML エスケープ。M3・#72） |
| GET | `/audit/{id}/thumbnail` | なし | 200 `image/jpeg`（`audit_thumbnails.rel_path` を `thumbs/` 配下に限定して配信。パスの走査を拒否）。無ければ 404。**M3（#72）の実装**: `Cache-Control: no-store`・`X-Content-Type-Options: nosniff`。パスはユーザー入力ではなく DB の `rel_path` で、`ThumbStore` が `thumbs/` の外を指すパスを拒否したとき（`ErrInvalidArgument`）も画像は返さず 404（運用ログに警告）。サムネイルの無い行・ファイルの無い行・`id` が正の整数でない場合も 404。読み出しの失敗は 500 |
| GET | `/update/apply/confirm` | なし | 200 確認モーダル（版を表示。確定のボタンが `POST /update/apply`）。署名を検証できた新版が無いときは 409（`data-error-code="conflict"`、モーダルなし） |
| POST | `/update/check` | なし | 200 更新のパネルのフラグメント（`#update-panel`。新版の有無・署名の検証結果・失敗の理由）と通知（OOB）。GitHub への確認と、新版があれば署名の検証まで済ませる（`update.detected` / `update.verify_failed` / `update.downgrade_rejected` を `actor_type = host` で監査）。確認の失敗は 200 で、パネルに理由を出す。通知は、新しい版が無い・あるとき・開発用のビルドの対象外は完了のトースト（`info`。`#toast-root`）、確認の失敗（`LastError`）と署名を確認できない新版は `#alert-root` へのインラインアラート（OOB。`GET /poll` のエラーと同じ） |
| POST | `/update/apply` | なし | 200（署名検証に成功した更新を適用する。適用の直前に署名をもう一度検証し、NSIS のインストーラを `/S` で起動して、アプリを終了する。パネル・確認モーダルを閉じる・トーストを返す。`update.apply_started` を監査）。**409 `conflict`**（インラインアラートに理由。確認モーダルの確定が失敗しても、アラートが暗幕の背面に隠れないよう、応答は確認モーダルを閉じる OOB も添える）: リース保持中・承認待ち・接続中（MCP のセッション）・タスク実行中、適用できる更新が無い、署名鍵が未設定、適用の直前の検証に失敗。500 `internal`（インストーラを起動できなかった。`update.apply_failed` を監査。パス・OS のメッセージは画面に出さない） |

### 7.4 GUI の更新の配信（`GET /poll`・`GET /events`）

**ホスト GUI のレイアウトは `GET /poll` を 3 秒ごとに呼んで更新する。SSE（`GET /events`）は購読しない。** Wails v3.0.0 の Windows の AssetServer は `AssetOptions.Handler` の応答をハンドラが返るまでバッファし、`http.Flusher` を持たないため、開いたままの SSE の応答が WebView に届かない（frontend.md §5.3）。`GET /events` は、ストリームを流せる経路で GUI を配信するとき・テストのために残す。

#### `GET /poll`

| 項目 | 内容 |
|------|------|
| リクエスト | クエリ `rev_killswitch`（ダッシュボードを表示中の画面が送る。キルスイッチのパネルが持つ版）、`rev_requests`（接続要求の一覧を表示中の画面が送る。一覧が持つ版）、`rev_chatgpt`（エージェント設定を表示中の画面が送る。ChatGPT のカードが持つ版）、`rev_codex`（エージェント設定を表示中の画面が送る。Codex のカードが持つ版）。いずれも省略できる。`HX-Request` は不要 |
| 応答 | 200 HTML。`hx-swap-oob` のフラグメントだけを並べた 1 つの応答（フルページではない）。`Cache-Control: no-store`。CSP ヘッダーは §1 のとおり |

| OOB の差し込み先 | 内容 | 返す条件 |
|-----------------|------|---------|
| `#header-killswitch`（innerHTML） | ヘッダーのキルスイッチ状態バッジ | 常に |
| `#nav-requests-badge`（innerHTML） | サイドバーの接続要求の件数バッジ | 常に |
| `#server-status`・`#sessions`・`#lease`（innerHTML） | サーバー状態・接続中セッション・リース保持者（M2 から強制剥奪ボタンを含む） | `rev_killswitch` があるとき（ダッシュボード） |
| `#killswitch-panel`（outerHTML） | キルスイッチのパネル（状態駆動: 発動中は解除だけ） | `rev_killswitch` があり、現在の版と違うとき |
| `#request-list`（outerHTML） | 接続要求の一覧 | `rev_requests` があり、現在の版と違うとき |
| `#chatgpt-card`（outerHTML） | ChatGPT のプランのカード（サインインの完了・失敗・タイムアウト、認可切れ、使用量の上限、再開、解除、ポリシー拒否〔`policy_denied`〕などの状態の変化。要素の `data-chatgpt-state` が状態を持つ） | `rev_chatgpt` があり、現在の版と違うとき。版は、状態・アカウントの表示・選んだモデル・OpenAI API キーの登録の有無・初回の確認を出すか・Problem の表示モデルのハッシュで、秘密を含まない |
| `#codex-card`（outerHTML） | Codex 経由のカード（エンジンの取得の進捗・完了・失敗、サインインの完了・失敗、認可切れ、使用量の上限、再開、サインアウト、エンジンの削除などの変化。要素の `data-codex-state`〔接続の状態〕・`data-codex-engine`〔エンジンの状態〕が持つ） | `rev_codex` があり、現在の版と違うとき。版は、エンジンの状態・進捗・接続の状態・アカウントの表示・プランの種類・選んだモデル・OpenAI API キーの登録の有無・Problem の表示モデルのハッシュで、秘密を含まない |
| `#toast-root`（beforeend） | 前回の呼び出し以降に溜まった完了の通知（`toast` の `info`。取り出した分は次の応答に出ない） | あるとき |
| `#alert-root`（innerHTML） | 前回の呼び出し以降に溜まったエラー（`toast` の `error`）のインラインアラート | あるとき |

版（`rev_*`）は、描画した表示モデルのハッシュで、一覧・パネルの隠し入力（`<input type="hidden" name="rev_…" data-poll-rev>`）が持つ。レイアウトの `#live-poll` が `hx-include="[data-poll-rev]"` で送り返す。版が同じ領域は差し替えない（入力中の許可フォームを、ポーリングで消さないため）。応答に秘密（トークンなど）は含めない。`approval`（M3）は、この経路の対象外。`tasks`（M4）はダッシュボードの `#running-tasks`（`rev_tasks`。実行中・承認待ちのタスクの表示。経過時間を含むので、実行中は毎回差し替わる。無いときは中身が空の同じ要素）で、タスクの一覧・詳細は対象にしない。

#### `GET /events`（SSE）

接続は 1 本で、`data` は `GET /poll` と同じボディのコンポーネントで描画した HTML フラグメント。

| event | 内容（`data`） | 更新される画面 |
|-------|---------------|---------------|
| `server-status` | サーバー状態のフラグメント（tailnet IP・ポート・tailscaled 状態） | ダッシュボード |
| `sessions` | 接続中セッション一覧のフラグメント | ダッシュボード |
| `lease` | リース保持者のフラグメント（種別付き。M2 から強制剥奪ボタンを含む） | ダッシュボード |
| `connection-requests` | サイドバーの件数バッジのフラグメント | 接続要求、トレイ通知 |
| `approval` | `{ "id": "…", "kind": "lease" \| "safety_check" \| "judge_action" }`。受信したアプリが承認ダイアログのウィンドウを開く（M3 は `lease` だけ） | （ウィンドウ生成。DOM は更新しない） |
| `approval-closed` | `{ "id": "…" }`（M3・#68）。承認待ちが終わった（許可・拒否・60 秒の失効・取り下げ）。受信したアプリが開いているダイアログを閉じる | （ウィンドウを閉じる。DOM は更新しない） |
| `tasks` | 実行中タスクのフラグメント（ステップ数・状態・現在の経路 `fast` / `openai` と引き継ぎ理由。M4） | ダッシュボード、タスク |
| `killswitch` | ヘッダーのキルスイッチ状態バッジのフラグメント | 全画面のヘッダー |
| `toast` | 通知メッセージ（更新の通知、DB 破損の隔離、TypeSafe が 401 を返して高速パスを無効にした通知など）。`Level` が `info` なら完了の通知（`#toast-root` のトースト）、`error` ならエラーのインラインアラート（`#alert-root`） | 全画面 |

承認ダイアログに表示する内容は `kind` による。`lease`: クライアント名・種別・（`agent` なら指示の要約）。`safety_check`: OpenAI の `pending_safety_checks` の内容。`judge_action`: アクションの内容、対象ウィンドウ（タイトル・プロセス名）、判定の理由。いずれも 60 秒で失効し拒否扱い。

### 7.5 M1 実装での差分

M1 の実装が本書の他の節と異なる点（段階の前倒しではなく、実装の事実）。

| 項目 | 設計 | M1 の実装 |
|------|------|----------|
| リモートルーターの提供物（§1） | `/mcp`、`/viewer`、`/ws/screen`、`/api/v1` | **`/mcp`・`GET /ws/screen`（M2。#61）・Web UI（`GET /`・`/viewer*`。M2。#62）・`GET /static/*`（M2。#62）・`GET /api/v1/*`（status・monitors・lease・openapi.json。#232）**。それ以外のパスは 404 |
| GUI ルーターのルート（§7.1〜§7.3） | 表のとおり | M1 にあるのは `GET /`・`/requests`・`/clients`・`/clients/{id}`・`/settings`・`/poll`・`/events`・`/killswitch`、確認モーダル（`/clients/{id}/delete/confirm`・`/clients/{id}/tokens/{token_id}/revoke/confirm`・`/killswitch/release/confirm`・`/lease/revoke/confirm`・`/tasks/{id}/cancel/confirm`）、`POST /requests/{id}/approve`・`/requests/{id}/deny`・`/clients/{id}/tokens`・`/killswitch/trigger`・`/killswitch/release`・`/lease/revoke`（M2）、`PATCH` / `DELETE /clients/{id}`、`DELETE /clients/{id}/tokens/{token_id}`、`PUT /settings`、`/static/*`、M1.5 の起動許可アプリ（`GET /apps`・`/apps/new`・`/apps/{id}/edit`・`/apps/{id}/delete/confirm`、`POST /apps`・`/apps/pick-file`、`PUT` / `DELETE /apps/{id}`）。起動の方式と拒否リスト（#88）: `PUT /apps/mode`・`GET /apps/mode/confirm`・`GET /apps/denied`・`POST /apps/denied`・`GET /apps/denied/{id}/edit`・`PUT /apps/denied/{id}`・`GET /apps/denied/{id}/delete/confirm`・`DELETE /apps/denied/{id}`（ホスト GUI のルーターだけ。リモートルーターには無い）。M3 の監査ログの閲覧（#72）: `GET /audit`・`/audit/{id}`・`/audit/{id}/thumbnail`（読み取りだけ。ホスト GUI のルーターだけ）。M3 の更新（#74）: `GET /update`・`/update/apply/confirm`、`POST /update/check`・`/update/apply`（ホスト GUI のルーターだけ）。M3・M4 で足したルート（`/approvals/*`・`/tasks*`・`/agent*`・`POST /lease/revoke`・`/clients/{id}/approval/reset`）と、強制剥奪・タスク中断の確認モーダル（`GET /lease/revoke/confirm`・`GET /tasks/{id}/cancel/confirm`。ホスト GUI のルーターだけ。リモートの `GET /viewer/lease/revoke/confirm` は §4.2）は、それぞれ表のとおり。確認モーダルの確定（GET 以外）が失敗したときは、応答にモーダルを閉じる OOB を添える（アラートが暗幕の背面に隠れないように。GET の確認モーダルの取得の失敗には添えない。開いている別のモーダルを閉じてしまうため） |
| `PUT /settings` の項目（§7.3） | 13 項目 | `server.port`（1024〜65535）・`killswitch.hotkey`・`screenshot.max_dimension`（256〜4096）・`lease.idle_timeout_sec`（30〜3600）・`autostart` の 5 項目（M1）に、M2 で `viewer.default_quality`（1〜100）・`viewer.default_fps`（1〜30）を足した 7 項目。M3 の #73 で `audit.thumbnails_enabled`・`audit.record_text`（チェックボックス。外れていると値が送られず、off として保存する）・`audit.retention_days`（1〜36500）・`audit.thumbs_max_bytes`（1〜2^53。単位はバイトのまま表示する）・`update.apply_mode`（`confirm` / `auto_idle`。#74 で `service.Updater` が読む）を足した 12 項目。#74 で `update.channel`（`stable` / `nightly`。既定 `stable`。未知の値は 422）を 1 項目足した（左の項目数も 1 つ増える）。ログのレベルは設定項目ではなく環境変数 `PUPPET_REMO_LOG_LEVEL` だけで指定する（`log.level` という設定項目は無い。NFR-O01）。検証エラーは 422 のフラグメントで項目別に出す（`audit.retention_days` と `audit.thumbs_max_bytes` の範囲は `Maintenance` の読み取りと同じ。範囲・単位は所有者の確認待ち）。保存済みの `audit.*` の数値が範囲外のときは、フォームは既定値を表示する（`Maintenance` が実際に使う値）。他は各段階で足す |
| ホスト GUI の更新（§7.4） | SSE | ホスト GUI は **`GET /poll`**（3 秒ごと。表示中の領域が持つ隠し入力 `rev_*` の版が変わったときだけ OOB で差し替える。`toast` は `Bus` の購読を `gui.Handler` が待ち行列にし、`/poll` が取り出す）で更新する。`GET /events`（SSE）は残しているが、GUI のレイアウトは購読しない。`htmx-ext-sse` は `dist/js` に同梱するが読み込まない（未使用） |
| GUI のエラー応答（§2） | `/api/v1`・MCP は problem+json / `isError`。HTML の経路は同じ `code` と HTTP ステータスのフラグメント | GUI の対象なし（クライアント・トークン・起動許可アプリ・拒否リスト）は 404、`data-error-code="not_found"`（§2 のコード表に無い、GUI 内のコード）。`invalid_argument`（入力の不備）は 422 のフラグメント（§2 の表の 400 ではなく、フォーム再描画の 422）。想定外は 500 `internal`（詳細はログにだけ出す） |
| 接続要求の許可（§7.2） | `pending` なら登録して `approved` | 期限切れの `pending` は一覧に出ず、許可もできない（409 `conflict`）。同じ `stable_node_id` の登録済みクライアントがあるとき（ログイン名の変更後の再許可）は、古いクライアントを置き換える（トークンは CASCADE で削除、セッションは切断、リースは解放）。このとき監査に `client.replace` を記録する。古いクライアントの切断（ツール呼び出しの完了待ち）は、他の許可・GUI の操作を止めないよう、許可の直列化のロックの外で行う。同じデバイスの `pending` を 5 秒以内に更新済みなら、DB に書かない |
| Web 入力の監査（§5.3・M2） | Web UI 入力を記録（FR-AU01） | 入力の `kind` は `input`（`actor_type = web`、`session_id = viewer_id`）。`input.mouse` の `move` は連続するため記録せず、`down` / `up` / `wheel` と `input.key`（キーの名前は入れない）・`input.text`（既定は文字数のみ）・クリップボード（既定は文字数のみ）を記録する。設定 `audit.record_text`（FR-S07）が true のときは `input.text` とクリップボードの本文も `detail_json` の `text` に記録する（4,096 文字まで。ER「イベントのカタログ」。M3・#71）。**サムネイル（M3・#71。FR-AU02）**: 設定 `audit.thumbnails_enabled`（既定 true）が有効で、`result = ok` の `down` / `up` / `wheel` / `input.key` / `input.text` は、操作の直後に非同期で縮小スクリーンショットを撮り、同じ監査の行に付ける（`GET /audit/{id}/thumbnail`）。モニターは常にプライマリで、撮影は **Web 入力の全体で 1 秒に 1 枚まで**（ビューアごとではない。間引かれた入力の行はサムネイル無しで記録する）。`move`・クリップボード・拒否や失敗の入力は撮らない。撮影・保存の失敗は運用ログだけで、入力の結果を変えない。MCP の操作系ツールは、クリック・ドラッグ・`scroll`・`key`・`type`・`focus_window`・`launch_app` が成功したときに同様に撮る（間引きなし。モニターは明示した `monitor`、無ければ座標を含むモニター、座標も無ければプライマリ。`mouse_move` だけの移動は撮らない）。エントリは撮影のあとに記録するため、`Audit` の記録の順序は操作の完了順と前後することがある（`ts` は操作の時刻） |
| 監査（§7 の冒頭） | ホスト操作は `actor_type = host` | `client_id` は、クライアントの行がすでに無いとき（`client.delete` の直後など）NULL で記録する（`client_label` は残る） |
| MCP ツールの監査（§3.3） | — | `Control` を通らないツール（`get_screen_info`・`screenshot`・`cursor_position`・`list_windows`・`acquire_control`・`release_control`・`get_control_status`・`run_task`・`get_task`・`cancel_task`）の呼び出しは、`mcp` のツール登録で `kind = tool` として監査する。入力系などは `Control` が記録する。タスクのツールの `detail` は、`run_task` が `prompt_len`（文字数のみ。指示の本文は載せない。FR-AU03）・指定した `max_steps` / `max_duration_sec`・成功時の `task_id`、`get_task` / `cancel_task` が `task_id` で、`task_id` 列は付けない（タスクの詳細のステップには `Agent` が記録する `agent.*` の行だけが出る） |
| HTTP サーバー（§1） | — | tailnet 向けの `http.Server` は `ReadHeaderTimeout` 10 秒、`IdleTimeout` 120 秒、`MaxHeaderBytes` 64 KiB。`WriteTimeout` は付けない。WhoIs の LocalAPI 呼び出しは 5 秒で打ち切り、失敗は 403 `whois_failed`（fail closed） |
| MCP の keepalive（§3.1・NFR-A04） | — | 既定で ping しない（§3.1） |
| Web の承認待ち（§4.2・M3。#67） | `POST /viewer/lease/acquire` は承認待ちなら承認待ちのパネルを 202 で即座に返す | 承認が要るクライアントでは、`LeaseManager.RequestAcquire`（`Acquire` の待たない版）が承認待ちにして待ちを `LeaseManager` の goroutine（リクエストの ctx から独立。上限は承認の失効 + 30 秒。キルスイッチ・切断・シャットダウンで取り下げ）へ渡し、ハンドラは待たずに **202** の承認待ちのパネル（`pending_approval`・本人）を返す（オーナー決定）。結果は WebSocket で届く: 許可は `lease`（`held`）、拒否・タイムアウトは `Bus` の `lease-result`（`service.LeaseResult`）を ws が要求者のビューアだけの接続へ `error`（`approval_denied` / `approval_timeout`）で送る（`static/src/app/app.ts` が日本語のインラインアラートにする）。承認待ちのあいだの再試行（408 に見えた再送など）は、新しい承認の要求も goroutine も作らず同じ 202 を返す（`Approval.Request` は 1 回）。拒否・タイムアウトの直後 30 秒は、同じクライアントの取得を承認なしで 403 `approval_denied`（ダイアログなし。監査は `lease.acquire` の `denied`・`detail.cooldown`）。承認が要らなければ従来どおり 200。承認待ちのあいだ、ほかのビューア（と、WebSocket の `lease` で更新された本人のパネル）は「承認待ち: <名前>（種別）」を見る。WebSocket の切断（セッションの終わり）で承認待ちは取り下げられる |
| 承認ダイアログ（§7.1〜§7.4・M3。#68） | `/approvals/{id}` は専用の Wails ウィンドウ。許可 / 拒否は `Approval.Resolve` | `gui.Deps.Approval`（`Resolve`・`Pending`。`service.Approval` が満たす）。ウィンドウは `app` の `approvalDialogs` が `Bus` の `approval` / `approval-closed` を購読して開閉する（`Approval.Pending` を真実の源にする。`Windows.OpenApproval(id)`）。ダイアログが同時に開くのは 1 つで、重なった要求は到着順（`Approval.Pending` の順）に待たせ、今の要求が終わったら（`approval-closed`）まだ承認待ちの次の要求のダイアログを開く（待たされた要求の 60 秒はその要求自身の到着時刻から数える。待っている間に失効した要求は開かない）。許可も拒否もせずウィンドウを閉じても承認待ちは続き、60 秒の失効で拒否になる（再度は開かない。docs に定めが無いため、承認が勝手に通らない保守的な動き）。その要求が終わるまでは待たされている次の要求のダイアログも開かない。ウィンドウを閉じる `HX-Trigger: closeWindow` は `static/src/app/app.ts` が受け、Wails のランタイム（`/wails/runtime.js`）の `Window.Close` を呼ぶ（`app` 側も承認の終了で閉じるので、これが失敗しても承認の結果に影響しない）。`kind` が `lease` 以外（M4）は開かず 410 |
| 操作中オーバーレイ（M3。#69・#86） | モニターの縁の細い枠と札だけのネイティブウィンドウ（HTTP のページは持たない） | `app` の `overlayController` が `Bus` の `lease` を購読して `Windows.ShowOverlay(monitors, label)`・`HideOverlay()` で出し入れする（`held` → 全モニター、保持者の変更 → `label` の更新、解放・`pending_approval` → 消去。§7.4 の `lease`）。Windows の実装（`wails_overlay_windows.go`）は、モニターごとに縁の枠 4 本と上端中央の札を Win32 のウィンドウで出す（WebView2 の全面ウィンドウは使わない。真ん中は覆わない）。`label` は改行で 2 行まで、各行 80 文字を超えたら末尾を `…` に切り詰める（`overlay_layout.go`。HTML としては解釈しない）。ホスト GUI のルーターに `/overlay` は無い |
| エージェントのタスク画面（§7.1・§7.3・§7.4・M4。FR-H10・H02。Issue #19） | `/tasks`・`/tasks/{id}`・`POST /tasks/{id}/cancel`、ダッシュボードの実行中タスク | `gui.Deps.Tasks`（利用者側のインターフェース `Tasks`。メソッド集合は `service.TaskAdmin` と同じ: `List`・`Detail`・`Running`・`CancelByHost`。`Deps` の必須の依存）。`handler/gui/tasks.go`・`pages.Tasks` / `TaskDetail`（と `*Boosted`）・`organisms.TaskList` / `TaskDetail` / `TaskStatus` / `RunningTasksPanel`・`view/tasks.go`。サイドバーの「タスク」（`view.NavTasks`）。中断のボタンも強制剥奪のボタンも確認モーダルを経る（`GET /tasks/{id}/cancel/confirm`・`GET /lease/revoke/confirm`。確定が `POST` を送る）。`domain.ErrTaskNotFound` は GUI の `not_found`（404）に写す（`errors.go`）。ダッシュボードの `#running-tasks` は `GET /poll` の `rev_tasks`（経過時間を含む版）で差し替える。`guitest.Tasks` は `TaskAdmin` の取り決め（新しい順・`cursor`・`Limit` 0 は 50・無い id は `task_not_found`・中断の冪等）を守る偽実装。デモ（`guidemo`）は `-lease held_agent` で agent のリースと実行中タスク、`-approval safety_check|judge_action` で承認ダイアログを出す。スクリーンショットは `docs/screenshots/m4/`（`tasks-*`・`approval-*`・`overlay-*`・`dashboard-*`） |
| 承認ダイアログの種類・エージェントのオーバーレイ（§7.1・M4。FR-H05・H07） | 承認の種類は `lease` / `safety_check` / `judge_action`。オーバーレイは `agent` のとき「エージェント実行中」と指示の要約を併記する | `handler/gui/approvals.go` の `approvalTexts`（種類ごとの見出し・要求の内容・結果の説明）と `Detail` の表示（`organisms.ApprovalDialog`）。`app` の `approvalDialogs` は 3 つの種類すべてでダイアログを開き、`Windows.OpenApproval(id, kind)` の `kind` で背の高さを選ぶ（`lease` 340、`safety_check`・`judge_action` 560）。オーバーレイは `app` の `overlayController` が `agent` の保持者のとき `taskReader.Detail(Actor.SessionID = task_id)` で指示を読み、2 行目に「エージェント実行中: <指示の要約（空白をたたみ 40 文字）>」を付けた `label` を `ShowOverlay` へ渡す（読めなければ「エージェント実行中」だけ）。TaskAdmin の結線は後続のスライスが行う（それまで `nil` で、要約なし） |
| 更新（§7.1・§7.3・M3。#74） | 「更新」の画面・確認・適用 | `GET /update`・`/update/apply/confirm`、`POST /update/check`・`/update/apply`（`handler/gui/update.go`・`pages.Update`・`organisms.UpdatePanel`）。確認・適用は `service.Updater` が行い、ハンドラは描画と受け付けだけ。取得元は `https://api.github.com/repos/ousiassllc/puppet-remo/releases`（`stable` は `/releases/latest`、`nightly` は直近 30 件）を**認証なし**で呼ぶ（リポジトリは公開が前提。非公開の間は 404 / 401 / 403 で確認が失敗し、運用ログに残るだけでアプリは止まらない）。ダウンロードの URL は応答の値を使わず、タグとファイル名から組み立てる。署名（`<インストーラ>.minisig`。minisign・Ed25519）を埋め込みの公開鍵で検証し、署名の trusted comment が `version=<版> file=<ファイル名>` に一致しなければ拒否する。検証に成功した版だけを画面・トースト（`Bus` の `toast`。同じ版は 1 度）で知らせる。適用できないとき（リース保持中・承認待ち・MCP セッションの接続中・タスク実行中）は 409 `conflict` で、理由を日本語でインラインアラート（`#alert-root`）に出し、確認モーダルを閉じる。`auto_idle` は、署名検証済みの新版があるとき 30 秒ごとに空き（上記の 4 条件が無い）を確認して自動で適用する（`actor_type = system`）。監査は `kind = update`（`update.detected` / `verify_failed` / `downgrade_rejected` / `apply_started` / `apply_failed`。同じ版・理由の繰り返しは記録しない。URL・署名・パスは記録しない） |
| エージェント設定（§7.1・§7.3・M4。#19） | `/agent` と `PUT /agent`・`/agent/api-key`・`/agent/fastpath`・`/agent/fastpath/api-key`、`DELETE` の 2 つ | `GET /agent`（`handler/gui/agent.go`・`pages.AgentSettings` / `AgentSettingsBoosted`）。画面は `#agent-sections`（OpenAI のカードと高速パスのカード）で、キーごとのパネル（`#agent-key`・`#fastpath-key`。登録の有無は `service.AgentSettingsView` の真偽値だけ）とフォーム（`#agent-form`・`#fastpath-form`）に分かれ、それぞれが自身を `outerHTML` で差し替える。`gui.Deps.AgentSettings`（`service.AgentSettings` と同じメソッド集合）が必須の依存。**`PUT /agent`・`PUT /agent/fastpath`**: 検証エラーは 422 のフォーム（入力値のまま・項目別のメッセージ。数値に読めない項目と範囲の不備を同時に示す）。成功は 200 のフォームとトースト（OOB）。**API キー未登録での有効化**は、`PUT /agent` が 409 `agent_disabled`（エラーコード表の `agent_disabled` も 409 で、同じ）、`PUT /agent/fastpath` が 409 `conflict`。インラインアラートのフラグメントで、設定は変わらない。リスト（`deny_processes` など）は GUI が改行で分割し、各行の前後の空白を除いて空行を捨てて渡す。**`PUT /agent/api-key`・`PUT /agent/fastpath/api-key`**: キーは**本文の `api_key` だけ**で受ける（URL・クエリは読まない）。前後の空白・改行は除き、空・4,096 バイト超・空白や制御文字・非 ASCII を含むものは 422（項目のメッセージ。実体を呼ばない）。入力欄は `type="password"`・`autocomplete="off"` で、`value` を描画しない（失敗の再描画でも空）。応答・通知・エラー・運用ログのどこにも値を出さない（保存の失敗は 500 `internal` の汎用のインラインアラートで、運用ログに残すエラー文からもキーを伏せる）。キーに関わる応答（登録・削除の確認・削除）は `Cache-Control: no-store`（GUI ルーターは動的な応答すべてに付ける）。成功は 200 の「登録済み」のパネルとトースト。画面に「資格情報マネージャーにだけ保存し、登録後は表示しない」と明記する。**`DELETE /agent/api-key`・`DELETE /agent/fastpath/api-key`**: 先に確認モーダル（`GET /agent/api-key/delete/confirm`・`GET /agent/fastpath/api-key/delete/confirm`。サーバーが描画。キー未登録なら 409 `conflict`）を経る。確定は 200 で、有効・同意の状態も変わるため `#agent-sections` 全体を返し、モーダルを閉じる・トーストを OOB で添える。 |
| ChatGPT のプラン経路の GUI（§7.1・§7.3・§7.4・§7.6・M4。#49・#247。**実装済み**） | `/agent` の `#chatgpt-card`・`#codex-card`、`/agent/chatgpt/*`、`/agent/codex/*`、`/agent/connection*`、OAuth のコールバック受信口 | 実装の名前: ChatGPT の認証と接続の状態（`signed_out` / `signing_in` / `connected` / `reauth_required` / `usage_limited`。FR-G28〜G30）は `service.ChatGPTAuthService`（`service.ChatGPTAuth` を満たす。認可・コードの交換・ID トークンの検証・更新〔排他〕・失効・使用量の上限の一時停止）、Codex のエンジン・サインイン・接続の状態は `service.CodexAuthService`（`service.CodexAuth` を満たす。`internal/codex` のエンジン・app-server を使う）が持ち、どちらも `service.PlanGate` を満たす。`gui.Deps` の利用者側のインターフェースとして `handler/gui/agent.go` に渡す。接続方式の切り替えとプランのモデルの保存は `service.AgentConnectionSettings`（`AgentSettingsService` が満たす）。ハンドラは描画と受け付けだけで、トークンの値・認可コード・`id_token_hint`・認可 URL を画面・応答・ログに出さない（NFR-S13）。ブラウザの起動（`platform.BrowserOpener`）と `SecretStore` はインターフェースの背後に置き、テストは偽の実装とモックの OpenAI（`httptest`）・偽の app-server だけを使う（NFR-O06。実際の OpenAI・ChatGPT・Codex を呼ばない）。サインインの完了は、公式は受信口（§7.6）の結果を、Codex は app-server の通知を `Bus` へ流し、画面は `/poll` の `rev_chatgpt`・`rev_codex` で更新する（SSE は使わない。§7.4）。サインイン・解除・サインアウト・エンジンの取得と削除・接続方式の変更・使用量の管理の各ルートは GUI ルーターだけで、リモートルーターに作らない（NFR-S21・S23）。リモートルーターの `get_task`・`run_task`・`agent_disabled` には §2・§3.3 のコード・項目だけを足す |
| WebSocket（§5・M2。#61） | 閉じコード・メッセージは §5 | ライブラリは `github.com/coder/websocket` v1.8.15。接続は圧縮しない（JPEG）。クライアントからのメッセージの上限（64 KiB）はライブラリの上限（1009 で閉じる）ではなく自前で検査し、4400 で閉じる。置き換えられた古い接続は 4401（§5.2）。`lease` の `holder` は `idle` のときだけ省く（M3: `pending_approval` は承認待ちの要求者の `holder` と、要求者本人かの `mine`）。`ready` の `monitors[]` の形は §5.3 |
| Web UI（§4・M2。#62） | §4.2 のとおり | ハンドラは `web/handler/remote`（Gin。`router.NewRemote` が `/`・`/viewer`・`/viewer/` のパターンでマウントする）。未登録デバイスのページの選択は `middleware.RemoteConfig.ConnStates`（`service.ConnRequestStates`。読み取り専用。nil なら常に待機）。ページは `pages.Pending` / `Denied` / `Expired`（アクションルートにも同じページを返す）。ミドルウェアの HTML の拒否（`invalid_host` など）は `pages.RemoteError`（ページ）と `atoms.Alert`（アクションルートのフラグメント）。存在しない `monitor` の検証エラーは、ホスト GUI の検証エラーと同じ 422 `invalid_argument` のフォーム再描画（§4.2）。`<remo-screen-viewer>` の `dist/js/screen-viewer.js` はレイアウトが読み込むが、成果物は別の子 Issue（#63）が出す（それまでは 404 で、ライブ画面は出ない） |

### 7.6 ChatGPT のサインインのコールバック受信口

ChatGPT へのサインイン（FR-G28）で、ブラウザが認可のあとに戻る先。**リモートルーターでも GUI ルーターでもない**、サインインの間だけ開く 1 つの小さな HTTP サーバー（NFR-S01 の例外。NFR-S21）。

| 項目 | 内容 |
|------|------|
| 待ち受け | `127.0.0.1` だけ（`localhost`・`0.0.0.0`・tailnet のアドレスでは Listen しない）。**ポートは `1455` → 使えなければ `1457` → どちらも使えなければ OS が選ぶ空きポート**の順に選び、`redirect_uri` は実際に Listen できたポートで組み立てる（`http://127.0.0.1:<ポート>/auth/callback`）。サインインの開始（`POST /agent/chatgpt/signin`）で開き、結果の受理・「中止」・5 分のタイムアウト・アプリの終了のいずれかで閉じる。同時に 1 つだけ |
| 経路 | `GET /auth/callback` だけ。ほかのパス・メソッドは 404 / 405。`Host` が `127.0.0.1:<そのポート>` でなければ 400。リクエストにクッキー・認証ヘッダー・カスタムヘッダーは要らない（ブラウザのリダイレクトなので付けられない） |
| 受け取るクエリ | `code`・`state`・`scope`・`client_id`（新規登録のとき）、または `error`（`access_denied` など）・`error_description`。値は運用ログ・監査・応答に出さない（NFR-S13） |
| 判定 | `state` が、保持しているサインインの `state` と一致する**最初の 1 回**の要求だけを結果として受け取り、閉じる。不一致・`state` が無い・不正な要求は 400 を返して待ちを続ける（5 分で閉じる）。結果の検証（`error`・`client_id`・コードの交換・ID トークン）は FR-G28 (4)〜(6) |
| 応答 | 受け取った 1 回は 200 の静的な HTML（「サインインの結果をアプリに渡しました。このタブを閉じてください」。コード・`state`・アカウント名を含めない。外部のリソースを読み込まない）。400 も静的な短い文言（理由・値を含めない）。`Cache-Control: no-store`、`Content-Security-Policy: default-src 'none'`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff` を付ける |
| 結果の扱い | 受け取った結果はアプリ（`service`）へ渡し、コードの交換・検証・保存はそちらが行う。受信口自身は資格情報を持たず、保存しない。結果は `Bus` で GUI の画面に反映する（`rev_chatgpt`。§7.4） |

### 7.7 ライブ操作（`/live`。#313。FR-LV01〜LV12）

GUI ルーターのライブ操作。操作主体は常にホスト（ホスト所有のエージェント主体。FR-LV02 (1)）で、監査は `actor_type = host`（声のセッション・同意）と、タスクの既存のイベント（FR-LV11）。リモートルーターの `/live`（文字だけ）は §4.3。**声のルートはこの GUI ルーターだけにあり、リモートルーターには存在しない**（FR-LV08・NFR-S24）。

| メソッド | パス | リクエスト | 応答 |
|---------|------|-----------|------|
| GET | `/live` | なし | 200 HTML（§7.1）。`HX-Request` でフルページとフラグメントを出し分ける |
| GET | `/live/panel` | クエリ `panel_rev`・`ctl_rev`（クライアントが持つ版） | 200 HTML のフラグメント（タスクの様子。HTMX が 1 秒ごとにポーリング）。変化がなければ 204。実行の有無が変わったときは入力欄も OOB で添える |
| POST | `/live/start` | フォーム `mode`（`act` / `guide`。省略は `act`）、`text`（1〜10,000 文字） | 200 入力欄と状態（OOB）。失敗はインラインアラート（`agent_disabled`・`kill_switch_active`・`lease_held_by_other`・`invalid_argument`。入力の不備は 422）。`window_id` は受け付けない（FR-LV02） |
| POST | `/live/say` | フォーム `task_id`・`text` | 200 入力欄と状態（OOB）。停止の言葉はタスクを中断（理由 `live_stop`。FR-LV06）しトーストを添える。ホスト所有のタスクと、すべてのクライアントのタスクに足せる。実行中でない・無いタスクは 404 `task_not_found` |
| POST | `/live/stop` | フォーム `task_id` | 200 入力欄と状態（OOB）とトースト。確認なし・1 操作（FR-LV06）。ホストの中断（`CancelByHost`）と同じ（リースの解放・押下中の入力の解放・印の消去）。終了済みなら何もせず 200 |
| PUT | `/live/voice/consent` | フォーム `consent`（チェックあり = 同意、なし = 取り消し） | 200 声のカード（OOB のトースト）。記録・取り消しは `live.voice.consent_at`（FR-S26）と監査 `live.voice_consent`（`{ granted }`。fail-closed: 監査に書けなければ戻して `audit_unavailable` 503）。**取り消すと開いている声のセッションを閉じる**。保存に失敗したときは、アラート（`HX-Retarget: #alert-root`）に加えて、保存されている状態の声のカードを OOB で描き直す（ブラウザーのチェックの表示を実際の状態に戻す） |
| POST | `/live/voice` | フォーム `mode`（`act` / `guide`。この声から始めるタスクの方式） | 200 JSON `{"id": "<セッション ID>"}`。使えないときは problem+json の 409 `agent_disabled`（`detail.reason`: `agent_disabled` / `voice_consent_missing` / `openai_key_missing` / `kill_switch` / `voice_session_in_use` / `openai_error` / `openai_unauthorized`。§2。キルスイッチ中も 503 ではなく `kill_switch` の理由つきの 409）。応答の `detail` は理由ごとの固定文で、`reason` はそのコード（`<remo-live-voice>` は `detail` だけを読み、`code`・`reason` は読まない）。同時に 1 セッション。監査 `live.voice_start` |
| POST | `/live/voice/:id/audio` | 本文: 16 bit PCM・24 kHz・モノラル・リトルエンディアンの音声（`Content-Type: application/octet-stream`、1 回 **1 MiB まで**） | 204（本文なし）。`Content-Type` が違えば 415、1 MiB を超える本文は、ルーターの本文の上限（GUI は 1 MiB）が problem+json を作る前に断り、**413（`text/plain`。problem+json ではない）**、空・不正は 400 `invalid_argument`、セッションが無い（終わっている・閉じた）は 404 `not_found`（`detail`: 「声の入力が見つかりません。すでに終わっています。」）、キルスイッチ中は 503 `kill_switch_active`（セッションも閉じる）。**音声は応答・ログ・監査のどこにも出さない**（NFR-PR06）。アプリが OpenAI の Realtime へ中継する（FR-LV09）。5 分間届かないとセッションを閉じる |
| GET | `/live/voice/:id` | なし（ページが約 300 ms ごとにポーリング） | 200 JSON `VoiceSnapshot`: `{"seq", "state", "partial", "heard", "task_id", "error", "error_message"?}`。`seq` は変化のたびに増える。`state` は `listening` / `speaking` / `closed`。`partial` は話している途中の文字（まだ確定していない）、`heard` は確定した発話（届いた順。最大 20 件）、`task_id` はこの声から始めたタスク（まだ無ければ空）、`error` は終わった理由のコード（`openai_error` / `openai_unauthorized` / `idle_timeout`〔音声が一定時間届かない〕/ `agent_disabled` / `voice_consent_missing`〔同意の取り消し〕/ `kill_switch`。サービスの `VoiceError*`・`VoiceReason*`。本文・キーは含まない。FR-LV10）、`error_message` はそのコードの固定の説明（未知のコードは「声の入力を終えました。」で、コードは見せない）。閉じたあとも 60 秒は最後の様子を返す。セッションが無ければ 404 `not_found` |
| DELETE | `/live/voice/:id` | なし | 204。声のセッションを終える（実行中のタスクは止めない。止めるのは `POST /live/stop`・停止の言葉・キルスイッチ）。すでに終わっていても 204。監査 `live.voice_stop`（`{ mode, reason }`） |

- 状態を変更するルート（POST・PUT・DELETE）はプロセス内到達のみのため `X-Puppet-Remo` を要しない（§7 の冒頭）。声の 4 ルートは JSON か 204 で、`<remo-live-voice>`（Lit。`fetch`）だけが呼ぶ（HTMX ではない）
- 声のルートの失敗は problem+json（§2）。`detail` は利用者向けの固定の文で、音声・文字起こし・キーを含めない
- 声は、エージェントが有効・同意済みで、声の同意があり、OpenAI API キーが登録済みで、キルスイッチが解除されているときだけ使える（FR-LV10）。理由コードの画面の文言はホスト GUI が描く
- 声のセッションは、停止（`DELETE`）・キルスイッチ・声の同意の取り消し・5 分間の無音（音声が届かない）で閉じる。閉じても実行中のタスクは続く
- ホスト GUI の応答の `Permissions-Policy` は `microphone=(self)`（§1。NFR-S24）。Wails の WebView2 でのマイクの許可は Windows 実機で未確認（FR-LV12）

## 8. 決定事項と実装時の検証事項

### 8.1 決定事項

| 項目 | 決定 |
|------|------|
| MCP Go SDK（v1.8.0）の設定 | `DisableLocalhostProtection` は loopback で届くリクエストにしか効かず、tailnet IP への接続には無関係。保護は自前の Host / Origin ミドルウェア（NFR-S02）が担う。`CrossOriginProtection` は非推奨のため使わない。`SessionTimeout` は既定（0）だと閉じないため**アイドル 30 分**に明示する（リースのアイドル 5 分とは独立）。`KeepAlive` は**既定の 0（ping しない）**のまま（NFR-A04。理由は §3.1）。`EventStore` は v1 では使わず、ストリームの再開は無い（切断後はクライアントが再初期化する）。`MaxRequestBodyBytes` は **1 MiB** に明示する（NFR-S09）。`Stateless = false`（リース保持者はセッションに束縛）。応答は既定の `JSONResponse` |
| OpenAPI の範囲 | Huma が公開するのは §6 の JSON API（`/api/v1`）のみ。MCP のツール定義は MCP の `tools/list` が正とする。高速パスは内部機構で API ではなく、OpenAPI にも MCP のツールにも現れない |
| WebSocket の高解像度 | v1 では 4K 以上でも縮小配信せず、物理解像度のまま配信する。`ready` / `config` に後から `scale` を足せる形にしてあるが、v1 では送らない |
| ホイールの単位 | §5.3 のとおり、WebSocket の `wheel` の `dx` / `dy` と MCP `scroll` の `amount` はノッチ数。サーバーが `×120` に変換する |
| 静的ファイルのキャッシュ | `Cache-Control: no-cache` + `ETag`（ビルド ID）（§1） |
| ChatGPT のプラン経路の GUI・受信口（#49・#247） | サインイン・解除・サインアウト・エンジンの取得と削除・接続方式の変更・使用量の管理は GUI ルーターだけで、リモートルーターに同名の経路を作らない。サインインの完了の反映は `/poll`（SSE は使わない）。使用量の管理先は `POST /agent/chatgpt/open-usage`（開く URL を実装が固定。`POST /logs/open-folder` と同じ作り）。API キー経路への切り替えは確認モーダルの確定（`confirmed=1`）だけ（自動で切り替えない。NFR-S22）。`chatgpt` ↔ `chatgpt-codex` は確認なしの明示操作（`PUT /agent/connection`）。受信口（§7.6）は `127.0.0.1` だけ。Codex のサインインのコールバックは Codex の子プロセスが開くもの（アプリの受信口ではない）。MCP の `get_task` の `error_code`・`connection`・`agent_disabled` の `detail.reason` を足す（高速パスと同様、エラーコード表のコードは増やさない） |

### 8.2 実機・実 API で検証する事項

設計は決定済みで、実装時に実機で確かめるもの。

| 項目 | 確認内容 |
|------|---------|
| GUI ルーターの CSP | Wails の WebView のオリジン（開発時は WebView の URL のポートが開発用ポートになる）で §1 の CSP のまま動作すること、Wails がインラインスクリプトを注入しないこと（runtime.js は同一オリジン） |
| 実機の `CreateProcess` による起動（M1.5） | 登録した `.exe`（引数・作業ディレクトリ付き）が、シェルを経由せず標準権限で起動し、`pid` が返ること。パスや引数に空白・日本語・引用符を含むときに、登録どおりに渡ること。`requireAdministrator` のアプリが `launch_failed`（`elevation_required`）になること |
| ファイル選択ダイアログ（M1.5） | `POST /apps/pick-file` が、ダイアログを開いている間（長時間を含む）WebView で応答待ちのままタイムアウトせず、選択後に入力欄へパスが入ること。キャンセルで 204 になること。ダイアログが MCP の入力（`key` / `type`）を受けないこと（NFR-S06） |
| 固定ディスクの判定と実体のパスの解決（#88。ブラックリスト方式の `path` 指定の起動） | 固定ディスク（`DRIVE_FIXED`）上の `.exe` だけが起動でき、UNC・ネットワークドライブ・リムーバブルドライブは `launch_failed`（`access_denied`）、存在しなければ `file_missing` になること。シンボリックリンク・ジャンクション・8.3 短縮名を経由したパスが実体のパスに解決され、拒否リストの照合が実体のパスで効くこと。拒否リストの項目に当たると `app_denied` で起動しないこと（`app_id` で起動する許可リストのアプリも同じ）。`\\?\` の接頭辞が付かないドライブ文字の実体のパスで起動すること |
| ライブ操作の声（#313。FR-LV12。[非機能要件「ライブ操作: 未確認」](../requirements/non-functional.md)・[実機スモーク](../operations/smoke-windows.md)） | Wails の WebView2 でホスト GUI の `/live` がマイクを使えること（`Permissions-Policy: microphone=(self)`・許可のプロンプト）、AudioWorklet の読み込み、音声の中継（`POST /live/voice/:id/audio`）と OpenAI Realtime との実際の通信（イベントの形）。`/live/panel` が WebView の中で 1 秒ごとに動くこと |
| ChatGPT のプラン経路（#49・#247。未確認の点は [非機能要件](../requirements/non-functional.md)「ChatGPT プラン経路: 未確認」「Codex 経路: 未確認」） | 既定のブラウザからの戻りがループバックの受信口に届くこと（ブラウザ・セキュリティソフトの影響）、受信口のポート（`1455`・`1457`・空きポート）が認可の `redirect_uri` として受理されること、サインインの完了が `/poll` で GUI に反映されること、`POST /agent/chatgpt/open-usage` が既定のブラウザで使用量の設定を開くこと、確認モーダルの確定（`confirmed=1`）が WebView でだけ送られること、公式のポリシー拒否のコールバックの `error` の形、Codex の子プロセスのコールバックのポートと受信口の衝突、Codex のエンジンの取得（約 88 MB）・サインイン・モデル一覧・`/poll` の `rev_codex` による反映 |

## 改訂履歴

| 版 | 日付 | 変更内容 | 変更理由 |
|---|------|---------|---------|
| 1.0 | 2026-10-29 | 初版作成 | — |
| 1.1 | 2026-10-29 | ページ・アクションルートは常に HTML、JSON は `/api/v1` と MCP のみとし、エラー形式を経路別に整理。`/api/v1` を参照専用に | HALT の規約（[フロントエンド設計](../architecture/frontend.md)）との整合 |
| 1.2 | 2026-10-29 | MCP `get_task` に `fast_steps` / `openai_steps` / `handoff_reason` を追加し、`run_task` で高速パスが透過であることを明記。WebSocket `wheel` と MCP `scroll` の単位をノッチに統一（変換規則を追記）。共通規約に CSP ヘッダーと静的ファイルのキャッシュ（`no-cache` + ETag）を追加。GUI ルーターに高速パスの設定ルート（`/agent/fastpath`、`/agent/fastpath/api-key`）と `keep_screenshots` を追加し、タスク詳細・SSE にステップの経路と引き継ぎ理由を追加。§8 を決定事項と実機検証事項に改め、MCP SDK の設定値・OpenAPI の範囲・高解像度の扱いを決定。Jev による外部 Judge の項は削除（高速パスは内部機構） | 未決事項の決定 |
| 1.3 | 2026-10-29 | PR #2 のレビュー対応: ミドルウェア連鎖でキルスイッチ（3）を WhoIs・許可リスト・接続要求の作成より前に移動（キルスイッチ中は接続要求を作らない）。Bearer の参照先を NFR-S04 に統一。M1 のリース（`state` は `idle` / `held`、`holder.kind` は `mcp` のみ、承認なし）と、ダッシュボードの段階（強制剥奪ボタンは M2、実行中タスクと中断ボタンは M4）を明記 | M1 の実装者が迷わない仕様にするためのレビュー指摘の解消 |
| 1.4 | 2026-10-30 | GUI の実装（#12）に合わせて §7.3 に `GET /killswitch` と確認モーダルのルートを追加し、§7.4 の `connection-requests` / `killswitch` の data を「バッジ・ヘッダーのフラグメント + 一覧・パネルは `sse:` トリガーで再取得」に具体化 | SSE の 1 イベントを複数の要素が受けると同じ HTML が差し込まれる htmx の仕様への対応 |
| 1.5 | 2026-10-30 | §7.1・§7.4 に `GET /poll`（OOB のフラグメントを返すホスト GUI のポーリング）を追加し、ホスト GUI のレイアウトは SSE を購読しないことを明記。`GET /events` は残し、`connection-requests` / `killswitch` の data を「バッジ・ヘッダーのフラグメント」に戻した（一覧・パネルの再取得は `/poll` が担う）。§7.3 の `GET /killswitch` から SSE の記述を削除 | Wails v3.0.0 の Windows の AssetServer が応答をバッファし、SSE が WebView に届かないため（#12） |
| 1.6 | 2026-10-30 | §3.1 のセッションの行を、MCP の keepalive ping を無効にする（POST だけのクライアントが ping に応えられずセッションを失うため）内容に改め、§3.3 `get_ui_tree` に `max_depth` ≤ 20・`max_nodes` ≤ 5000 の上限を追記した | SDK v1.8.0 は server→client の ping を standalone の GET ストリームにしか流さない |
| 1.7 | 2026-10-30 | §3.1 のセッションの行に NFR-A04 との対応（MCP の keepalive は既定で無効、WebSocket は 15 秒 / 45 秒）と、切断の検知手段（DELETE・トランスポートの切断・`SessionTimeout`・リースのアイドル解放）を明記し、§8.1 の SDK 設定に `KeepAlive` を既定の 0 とする行を追加した | MCP の keepalive を既定で無効にした実装との整合（オーナー決定） |
| 1.8 | 2026-10-30 | §7.2 の `agent_enabled` を、M1 でも許可フォームと `PATCH /clients/{id}` で保存・編集できるが効果は M4 から、と明記。PATCH の応答説明を Web / MCP の無効化でセッションを切断すると正した | M1 の実装と FR-A09 の食い違いの解消（オーナー決定） |
| 1.9 | 2026-10-30 | §7.5「M1 実装での差分」を新設（M1 のリモートルーターは `/mcp` だけ、M1 の GUI ルートと `PUT /settings` の 5 項目、`/poll`・SSE の扱い、GUI の `not_found` と 422、接続要求の許可（期限切れは許可不可・再許可での置き換えと `client.replace`・5 秒以内は DB に書かない）、`client_id` の NULL、MCP ツールの監査、`http.Server` の `IdleTimeout` 120 秒・`MaxHeaderBytes` 64 KiB・WhoIs の 5 秒）。§1 に参照を追加 | M1 の実装との差分の文書化（オーナー決定） |
| 1.10 | 2026-10-30 | 起動許可リストと MCP の `launch_app` / `list_launchable_apps` を追加（M1.5）: §1 の GUI ルーターの提供物と隔離の対象、§2 のエラー（`app_not_found` 404・`launch_failed` 409）、§3.1 の `instructions`、§3.3 のツール表と「アプリ起動」節、§7.1 の `/apps`、§7.2 の「起動許可アプリ」（`POST /apps`・`PUT` / `DELETE /apps/{id}`・削除の確認・`POST /apps/pick-file`）、§8.2 の実機検証事項 | M1.5 の仕様追記（#16。オーナー決定 8 件） |
| 1.11 | 2026-10-30 | §7.2 の起動許可アプリに注意書きの表示を追記 | #16 のレビュー指摘（FR-H12・NFR-S20 との整合） |
| 1.12 | 2026-10-30 | §3.4 の引数のスキーマ違反を、実装（go-sdk）の挙動に合わせて訂正（JSON-RPC の `invalid params` ではなく `isError` のツール結果）。§3.3 の `launch_app` の引数検査の記述も同様に揃えた | #22（`launch_app` の入力検査の実測との食い違い） |
| 1.13 | 2026-10-30 | §7.1・§7.2 の起動許可アプリを実装（#23）に合わせて具体化（各ルートのフラグメントと OOB、`pick-file` の `form_id`、`args` の改行）。§7.5 の GUI ルートに `/apps` 系を追加 | #23 の実装との整合 |
| 1.14 | 2026-10-30 | §3.3 の `list_launchable_apps` が起動できない行を返さないことを追記 | #16 の再レビュー指摘 |
| 1.15 | 2026-11-01 | §7.1 に `GET /requests/history`（接続要求の履歴。1 ページ 20 件・`page` クエリ・フラグメントの応答）を追加し、`/requests` のタブに触れた | #44 |
| 1.16 | 2026-11-01 | §7.1 に `GET /logs`（アプリのログ。`level`・`page` クエリ、1 ページ 50 件、フラグメントの応答）を追加 | #45 |
| 1.17 | 2026-11-01 | §3.3 の `launch_app` の出力に `window`・`reused_existing_window` を追加（起動後に前面にあったウィンドウの観測と、既存のウィンドウが前に出ただけのときの印）、§3.1 の `instructions` に入力の前に確かめる旨を追記 | #46 |
| 1.18 | 2026-11-01 | §3.4 に `own_window` の `detail.own_windows`（モニターと縮小座標の `rect`）を追加し、§3.3 の `screenshot` に `own_windows`、`list_windows` に `blocked`・`blocked_reason` を追加。§2 の `input_blocked` の行と §3.1 の `instructions` を更新 | #47（FR-M20） |
| 1.19 | 2026-11-01 | §2 の `lease_revoked` に「次の `acquire` まで返し続ける」、§3.3 の `get_control_status` の `holder.kind` に `web`（M2）、§7.1 のダッシュボードと §7.3 の `POST /lease/revoke`（冪等・`host` で監査・`agent` は M4）、§7.5 の GUI ルートに `/lease/revoke` を反映 | #58（M2 の強制剥奪の実装） |
| 1.20 | 2026-11-01 | §7.3 の `PUT /settings` に `viewer.default_quality`（1〜100）・`viewer.default_fps`（1〜30）を M2 で扱う旨を追記（§7.5） | #59 |
| 1.21 | 2026-11-01 | §4.1 に切断後 5 分の有効期間・同時接続 1 本（置き換え）・切断以外の終わり方でのリース解放、§5.3 に `input.mouse` の `down` / `up`（移動してから押す・離す）・`input.key` の監査・SAS の `input_blocked`、§7.5 に Web 入力の監査を追記 | #60 |
| 1.22 | 2026-11-01 | §5.1 にハンドシェイク前後の拒否の分け方・既定の配信・終了時の 1001、§5.2 の 4400 / 4401 の範囲、§5.3 の `ready` の `monitors[]`・`lease` の `holder`・`error` の `code` の一覧・メッセージの上限、§7.5 に WebSocket の差分とリモートルーターの提供物（`GET /ws/screen`）を追記 | #61 |
| 1.23 | 2026-11-01 | §5.3 の押下中のボタン・キーを、WebSocket の終わり（切断・置き換え・クライアントの削除・無効化）でも、リースの解放の前に `up` で離すと改めた（「切断では離さない」を撤回） | #61 |
| 1.24 | 2026-11-01 | §4.2 に待機ページの出し分け（接続要求の状態を読み取り専用で引く）・Web UI の入力とエラー（`X-Viewer-Id`・本文 1 MiB・検証エラーの 422・トースト）・ショートカット送信メニューの一覧を、§7.5 に Web UI の実装と `/`・`/viewer*`・`/static/*` を追記 | #62 |
| 1.25 | 2026-11-02 | §7.5 の「Web 入力の監査」に `audit.record_text` が true のときの本文の記録（`text`）を追記 | #71 |
| 1.26 | 2026-11-02 | §7.1 の `/audit`・§7.3 の `GET /audit`・`/audit/{id}`・`/audit/{id}/thumbnail` に M3 の実装（フラグメントとフルページの出し分け、不正な値の 422、日時の入力形式、サムネイルの 404）、§7.5 の「未実装」から `/audit*` を除いた | #72 |
| 1.27 | 2026-11-02 | §7.5 の `PUT /settings` の項目に M3 の 5 項目（`audit.thumbnails_enabled`・`audit.record_text`・`audit.retention_days`・`audit.thumbs_max_bytes`・`update.apply_mode`）と検証・保存の扱いを追記 | #73 |
| 1.28 | 2026-11-02 | §3.3 の `acquire_control`・`get_control_status` に承認待ち（`pending_approval`・`approval_denied` 403・`approval_timeout` 408・`holder` は `held` のときだけ・`mine`）、§4.2 の `POST /viewer/lease/acquire` の承認待ち・拒否・タイムアウト、§5.3 の `lease` の `pending_approval`（`holder` は `idle` のときだけ省く）と承認待ち中の入力の拒否、§7.5 に Web の承認待ちの実装を追記 | #67 |
| 1.29 | 2026-11-02 | §7.1 の `/approvals/{id}`（レイアウト・表示内容・残り時間の再取得・410）、§7.2 の許可フォームと `PATCH /clients/{id}` の承認モード（`approval_mode` の検証・`client.update` の `detail`）と `POST /clients/{id}/approval/reset`（409・監査は未決）、§7.3 の `allow` / `deny`、§7.4 の `approval-closed`、§7.5 に承認ダイアログの実装を追記 | #68 |
| 1.30 | 2026-11-02 | §7.5 の「Web 入力の監査」に、サムネイルの結線（撮る入力・プライマリ・全体で 1 秒 1 枚・MCP の操作の撮影）を追記し、「未実装」を除いた | #71 |
| 1.31 | 2026-11-02 | §7.1 に `/overlay`（操作中オーバーレイの中身。`label` の HTML エスケープと切り詰め）、§7.5 に操作中オーバーレイ（#69）を追加し、承認ダイアログの行の「複数の要求の扱いは未決」を到着順の待ち行列に更新 | #69・#68 |
| 1.32 | 2026-11-02 | §4.2 の `POST /viewer/lease/acquire` を、承認が要るとき 202 と承認待ちのパネルを即座に返し、結果（許可は `lease`、拒否・タイムアウトは `error` の `approval_denied` / `approval_timeout`）を WebSocket で届ける形に更新。§5.3 の `error` に `approval_denied` / `approval_timeout`、§3.3 の承認待ちのツールのタイムアウト（90 秒）と拒否直後の 30 秒のクールダウン、§7.3 の承認のリセットの監査（`approval.reset`）、§7.5 の該当行の「未決・未実装」を解消 | #67・#66・#68 |
| 1.33 | 2026-11-02 | §7.1 の `/update`、§7.3 の `GET /update/apply/confirm`・`POST /update/check`・`POST /update/apply`（200・409 の理由・500）、`PUT /settings` の `update.channel` を追記し、§7.5 に更新の実装（#74。認証なしの取得・署名の検証・版の束縛・適用の可否・監査）を追加。「未実装」から `/update*` を外した | #74 |
| 1.34 | 2026-11-02 | §3.3 の `get_control_status` の `holder.kind` に `agent`・`task_id`、`run_task` の `invalid_argument`、`instructions` のタスクの記述、MCP ツールの監査（`run_task` / `get_task` / `cancel_task`。`prompt` は文字数のみ）を実装に合わせて追記 | #19（mcp の `run_task` / `get_task` / `cancel_task`） |
| 1.35 | 2026-11-02 | §7.5 にエージェント設定の GUI（#19）: キーの受け付け方（本文のみ・形式の検査・`no-store`・値を出さない）、確認モーダルを経る `DELETE`、`PUT /agent` の 409 `agent_disabled` が §2 のエラーコード表（403）と食い違うことを記載 | #19 |
| 1.36 | 2026-11-02 | §7.1 の `/`（実行中タスクのパネル・強制剥奪は `mcp` / `web` / `agent`）・`/approvals/{id}`（`safety_check`・`judge_action` の表示）・`/overlay`（2 行目の補足）・`/tasks`（一覧・詳細）、§7.3 の `POST /lease/revoke`（`agent` の剥奪）・`POST /tasks/{id}/cancel`（応答・冪等・404）、§7.4 の `tasks`（`rev_tasks`）、§7.5 にタスク画面・承認の種類・エージェントのオーバーレイの実装を追記し、「`kind` が `lease` 以外は 410（M4）」を未知の `kind` に更新 | #19（M4 ホスト GUI・タスク） |
| 1.37 | 2026-11-02 | §3.3 の `get_task` の `error_code` に `invalid_coordinates`、リース喪失は `cancelled`、`cancel_task` の待ちは 0.5 秒、§4.2 の `GET /viewer/lease` に保持者 `agent` のときのタスクの要約（指示・最終回答は出さない）、§7.2 の `agent_enabled` の効果（M4）と中断 | #19 のレビュー指摘 |
| 1.38 | 2026-11-02 | 資格情報のターゲット名を実装の実名（OpenAI は `puppet-remo/openai:puppet-remo`、TypeSafe は `puppet-remo/typesafe:puppet-remo`。go-keyring の `service:user`）に統一した。要件・実装は変えない | #19 |
| 1.39 | 2026-11-02 | §2 のエラーコード表の `agent_disabled` を 403 から 409 に改め、§7.5 の「表と食い違う」の注記を除いた（`PUT /agent` の 409 と統一） | #19 |
| 1.40 | 2026-11-02 | §7.1 の `/logs` に「ログフォルダーを開く」ボタン、§7.3 に `POST /logs/open-folder`（開く場所を実装が固定。パスを受け取らない）を追加 | #54 |
| 1.41 | 2026-11-02 | §3.3 の `launch_app` の `reused_existing_window` を、起動前後のウィンドウ一覧の差で判定する（新しいウィンドウがあれば `false`）に改めた | #55 |
| 1.42 | 2026-11-02 | §2 に `audit_unavailable`（503。`launch_app` の起動の「試行」を監査に書けないと起動しない）、§3.3 の `launch_app` に fail-closed の 2 行の監査を追記。§3.4 に、監査に残すスキーマ違反は `launch_app` だけであることを明記 | #37・#38 |
| 1.43 | 2026-11-02 | 内蔵エージェントの接続方式（ChatGPT のプラン〔既定〕/ OpenAI API キー）に対応: §1 のホスト専用の操作・§2 の `agent_disabled`（`detail.reason`）と `chatgpt_*` の失敗理由・§3.3 の `run_task`・`get_task`（`connection`、`error_code`、`openai_steps` の数え方）、§7.1 の `/agent`、§7.3 の `PUT /agent` の更新と `PUT /agent/connection`・API キーへの切り替えの確認モーダル・`/agent/chatgpt/*`（サインイン・中止・解除・再開・使用量の管理・モデル・初回の確認）、§7.4 の `rev_chatgpt`・`#chatgpt-card`、§7.5 の方針、§7.6（コールバック受信口）、§8 の決定事項・検証事項 | #49 |
| 1.44 | 2026-11-02 | §1・§2・§3.4 に `data-error-reason` と `agent_disabled` の `detail.reason`、`POST /agent/chatgpt/signin` の 409 の条件（`signed_out`・`reauth_required` 以外）、`signin/cancel` の監査を `detail.reason = cancelled` に統一 | #49（レビュー指摘） |
| 1.45 | 2026-11-05 | デザインガイド準拠（#90〜#95）: アクションの失敗を、トースト（`#toast-root`）からインラインアラート（`HX-Retarget: #alert-root`）へ。`GET /lease/revoke/confirm`・`GET /viewer/lease/revoke/confirm`（強制剥奪の確認モーダル）を追加。`GET /poll` のエラーの通知は `#alert-root` へ | #90〜#95 |
| 1.46 | 2026-11-05 | デザインガイド準拠（#105）: `GET /tasks/{id}/cancel/confirm`（タスクの中断の確認モーダル）を追加。中断のボタンは確認モーダルを経て `POST /tasks/{id}/cancel` を送り、応答は `#modal-root` も OOB で空にする | #105 |
| 1.47 | 2026-11-05 | 失敗の応答（インラインアラート）に、確認モーダルを閉じる OOB（`#modal-root` を空にする）を添える（§7.1 の確認モーダルの確定が失敗しても、アラートが暗幕の背面に隠れない）。`POST /update/check` の通知（`LastError`・署名を確認できない新版はインラインアラート、それ以外は info のトースト）、承認の拒否・クールダウン・`/approvals/{id}` の HTMX の応答、`/logs/open-folder` などの失敗の記述を、トーストからインラインアラートに直す。§7.1 の経路表に `GET /lease/revoke/confirm`・`GET /tasks/{id}/cancel/confirm` を明記し、中断も確認モーダルを経ることを直す。ミドルウェアの拒否のフラグメントにも `HX-Retarget: #alert-root` を付ける | #128 |
| 1.48 | 2026-11-05 | レビューの指摘の反映（#128）: 確認モーダルを閉じる OOB は確定（GET 以外）の失敗の応答にだけ添える（GET の確認モーダルの取得の失敗には添えない）。§7.4 の `toast` に `Level`（`info` はトースト、`error` はインラインアラート）、§7.5 の更新・エージェント設定の失敗の記述を、トーストからインラインアラートに直す | #128（レビュー指摘） |
| 1.49 | 2026-11-03 | §7.1 の `/overlay`（操作中オーバーレイの中身のページ）を削除し、§7.5 のオーバーレイの行を、モニターごとの枠 4 本と札のネイティブウィンドウ（真ん中は覆わない）に改めた。§3.3 の `launch_app` の `window` は、起動したアプリのウィンドウだけを返す（前面の別アプリのウィンドウは返さない） | #86・#85 |
| 1.50 | 2026-11-03 | 起動の方式（ホワイトリスト〔既定〕/ ブラックリスト）を追加: §1 のホスト専用の操作、§2 に `app_denied`（403）と `invalid_argument`・`app_not_found`・`launch_failed` の `launch_app` での扱い、§3.1 の `instructions`、§3.3 のツール表・`list_launchable_apps`（`mode`）・`launch_app`（`path`。`app_id` を省いた結果・検査の順序・エラー・監査の `detail`〔`path` / `launch_mode`〕・スキーマ違反と形の不備の扱い）、§3.4、§7.1 の `/apps`（起動の方式のパネルと拒否リスト）、§7.2 の `PUT /apps/mode`・`/apps/denied*`（リモートルーターには無い）と監査（`settings.launch_mode.update`・`settings.launch_denylist.*`）、§7.5 のルート、§8.2 の実機検証事項 | #88 |
| 1.51 | 2026-11-08 | §2 の `input_blocked` と §3.4 に、スコープ付きのリース（FR-L09〜L14）の `detail.reason`（`target_closed` / `target_replaced` / `target_unsupported` / `target_minimized` / `target_not_foreground` / `unrelated_same_process` / `related_cross_process` / `related_unverifiable` / `outside_target_group` / `target_obscured` / `capture_unavailable` / `capture_member_unavailable` / `target_halted` / `key_out_of_scope` / `clipboard_out_of_scope`）と `detail.blocked_by` の表を追加。入口（HTTP / WebSocket / MCP）の追加は #157・#158 | #156（A-1） |
| 1.52 | 2026-11-09 | §3.3 の `run_task` に `window_id`（#158。開始時の選択検査・失敗・中断・高速パスのスキップ。実機未確認）、`get_task` に `target` を追加。§3.4 の `reason` に `target_moved`・`denied_process` を追加 | #158 |
| 1.53 | 2026-11-09 | ビューアのウィンドウ選択（#157）: §4.2 に `GET /viewer/windows`・`POST /viewer/target`・`POST /viewer/target/release`、§5.3 に `ready` / `config` の `source`・`origin`、サーバー → クライアントの `target`、クライアント → サーバーの `target.resume`、`error` の `reason`、`config` の `source`（モニター表示・ウィンドウ表示の切り替え）、`input.mouse` の `ox`・`oy`・`w`・`h`（`stale_frame`）、§5.4 にグループ源のフレーム（フラグ bit1・モニター index `0xFFFF`・原点 `i32` ×2）。実機未確認（成立性ゲート待ち。docs/operations/smoke-windows.md §3.10） | #157 |
| 1.54 | 2026-11-09 | §5.3 に WebSocket の `clipboard.read`（拒否専用。スコープ付きのリースの保持者に `input_blocked` / `clipboard_out_of_scope` を返し、接続は維持。保持者でないセッションと他の未知の `type` は 4400 のまま）を追加（#157）。 |
| 1.55 | 2026-11-14 | `launch_app` の監査の `detail` に `resolved_path` / `resolve_failed`（ブラックリスト方式の `path` 指定の起動。#173）。`PUT /apps/mode` を fail-closed に: 監査の行を書けなければ切り替えを戻して 503 `audit_unavailable`（#174） | #173・#174 |
| 1.56 | 2026-11-18 | 製品名を Nefos Remote に改めた（旧名 puppet-remo）。本文の製品名だけを差し替え、ヘッダー `X-Puppet-Remo`・MCP のサーバー名・サブプロトコル名・エラー型の URN・資格情報のターゲット名は変えない | #188 |
| 1.57 | 2026-11-23 | §7.3 の `PUT /settings` から `log.level` を外し、ログのレベルは環境変数 `PUPPET_REMO_LOG_LEVEL` だけで指定すると明記（実装に合わせた。§7.5 の項目数も 14 → 13 に直した） | #230 |
| 1.58 | 2026-11-26 | §6 の JSON API（`/api/v1/status`・`monitors`・`lease`・`openapi.json`）を実装した旨に改め、`openapi.json` を表に加えた。§7.5 の M1 の差分から `/api/v1` の「M2 以降」を外した | #232 |
| 1.59 | 2026-11-27 | §2 の `audit_unavailable` に GUI の設定変更を追記。§7.3 の冒頭に、設定変更（`PUT /settings`・`/agent*`・`/apps*`）の fail-closed（監査に書けなければ変更を戻して 503。戻せなければ警告文）を追記（#182） | #182 |
| 1.60 | 2026-11-27 | 内蔵エージェントの接続方式に `chatgpt-codex` を追加（#247）: §1 のホスト専用の操作、§2 の `agent_disabled` の `detail.reason`（`openai_key_missing` と `codex_*` の 6 種）と失敗コード（`codex_usage_limit` / `codex_unauthorized` / `codex_engine_unavailable` / `codex_error`）、§3.3 の `run_task`・`get_task`（`connection` の値・`openai_steps` の数え方・`error_code`）、§3.4、§7.1 の `/agent`、§7.3 の `PUT /agent`・`PUT /agent/connection`（`chatgpt` ↔ `chatgpt-codex` は確認なし）と `/agent/codex/*` のルート（取得・中止・サインイン・中止・サインアウトの確認・`DELETE /agent/codex`〔`remove_engine`〕・再開・モデル・`PUT /agent/codex`）、§7.4 の `rev_codex`・`#codex-card`。公式経路: §7.6 のポートを `1455` → `1457` → 空きポートに、`POST /agent/chatgpt/signin` のポリシー拒否（`policy_denied`・Codex への案内）、§7.5 の ChatGPT のプラン経路を実装済みの記述に（実装の名前） | #247 |
| 1.61 | 2026-11-28 | §3.3 の `screenshot` に `window_id`（ウィンドウ単位の撮影。PrintWindow・前面にしない・モニター撮影へ切り替えない）と `include_owned` を追加し、出力に `window_id`・`rect`（対象が最も重なるモニターの縮小座標）・`windows`・`omitted`、拒否（`window_not_found`・自ウィンドウ `own_window` / `elevated_window` / `target_minimized` / `target_unsupported` / `capture_unavailable` の `input_blocked`）を追記。`window_id` を省略したときの動作は変更なし | #269（FR-M26） |
| 1.62 | 2026-11-28 | §3.3 に `find_ui_element`（UI 要素を名前・AutomationId・ControlType で探す。FR-M28。#267）と `wait_for`（ウィンドウ・UI 要素が現れる・消えるまで待つ。タイムアウトは結果で候補を返す。FR-M29。#266）を追加し、`get_ui_tree` の各ノードに `control_type`・`automation_id`・`class_name`・`patterns`・`offscreen` と要素 ID を出すようにした。§2 に `stale_element`（409）を追加 | #266・#267 |
| 1.63 | 2026-11-28 | ホストの実入力による一時停止（FR-M30。#270）: §2 に `input_paused`（409）、§3 の `get_control_status` に `paused`・`resumes_at` など、WebSocket の `error` に `input_paused`、§7.3 の設定項目に `hostinput.pause_enabled`・`hostinput.pause_idle_sec` | ホストの人の操作とリモートの入力の取り合いを避けるため |
| 1.64 | 2026-11-28 | ファイル転送の MCP ツール `put_file` / `get_file` / `list_files` / `delete_file`（FR-M27。#264）を追加: §2 に `file_not_found`（404）・`file_too_large`（413）・`file_store_full`（507）、§3.1 の `instructions`、§3.3 のツール表と「ファイル転送」節（パスの規則・リンクの拒否・1 回 512 KiB と `offset` での分割・SHA-256 と大きさ・検査の順序・監査）、§7.3 の `PUT /settings` に `file_transfer.*` | #264 |
| 1.65 | 2026-11-28 | §3.3 に `ui_action`（UI 要素を UI Automation のパターンで操作する。カーソル・フォーカスを動かさない。FR-M31。#268）を追加。§2 に `pattern_unsupported`・`element_disabled`・`element_read_only`・`ui_action_failed`（いずれも 409）を追加 | #268 |
| 1.66 | 2026-11-28 | コマンド実行の MCP ツール `run_command` / `list_commands`（FR-M32。#265）を追加: §2 に `command_disabled`（403）・`command_not_found`（404）・`command_allowlist_invalid`（503）・`command_start_failed`（502）、§3.1 の `instructions`、§3.3 のツール表と「コマンド実行」節（既定オフ・許可リストの項目だけ・名前と型つきの引数だけ・シェルを使わない・型・タイムアウトと出力の上限・文字コード・検査の順序・監査）、§7.3 の `PUT /settings` に `command.*` | #265 |
| 1.67 | 2026-11-28 | §3.3 の `ui_action` に `scroll_into_view`（ScrollItem の ScrollIntoView）と `set_range_value`（RangeValue の SetValue。`number` 引数。範囲外は丸めず `invalid_argument`）を追加。`element_read_only` の対象に `set_range_value` を追加（FR-M31。#278） | #278 |
| 1.68 | 2026-12-12 | ネイティブアプリの QA 向けの拡張（#310）: §3.3 のツール表に `close_window`（WM_CLOSE 相当の穏やかな終了。FR-M33）を追加。`get_ui_tree` に `element_id`（部分木）、`find_ui_element` に `within`・`nth`・`value`／`value_redacted`（パスワード欄は値を伏せて矩形だけ返す）、`acquire_control` に `window_id`、`resume_target` ツール、`get_control_status` に `scope`、initialize の `capabilities.experimental["puppet-remo"]`（`scoped_lease` ほか）を追加。`scoped_lease_unsupported`（`invalid_argument` の `detail.reason`）を追加 | #310 |
| 1.69 | 2026-12-14 | 製品名の残りを Nefos Remote に改めた: MCP の `instructions` の説明文（§3.1）と、`own_window` の `input_blocked` のメッセージ例（`the target is a Nefos Remote window`）。MCP のサーバー名 `puppet-remo`・ツール名・エラーコードは変えない | #192 |
| 1.70 | 2026-12-16 | ライブ操作（#313。FR-LV）を追加: §4.3（リモートルーターの `/live`・`/live/panel`・`/live/start|say|stop`。文字だけ。声のルートは無い〔404〕）、§7.1 の `/live`、§7.7（GUI ルーターの `/live*` と声の `PUT /live/voice/consent`・`POST /live/voice`・`POST /live/voice/:id/audio`・`GET`・`DELETE /live/voice/:id`）、§1 の共通規約に `Permissions-Policy`（GUI は `microphone=(self)`、リモートは `microphone=(), camera=(), geolocation=()`）と声の JSON ルートの注記、§2 のエラーコード（`agent_disabled` の声の `detail.reason`・`task_not_found`）、§8.2 の実機の確認項目 | #313 |
