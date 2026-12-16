# フロントエンドアーキテクチャ設計（HALT）

全体構成は [アーキテクチャ設計](overview.md)、ルートとプロトコルは [API 仕様](../api/endpoints.md)、パッケージの責務は [コンポーネント設計](../components/overview.md) を参照。本書はフロントエンドを **HALT（HTMX + Atomic Design + Lit + Templ）** で作るための規約を定める。HALT 標準のリファレンスをベースにし、本プロジェクト固有の差分は §2 にまとめる。

## 1. 概要

### 1.1 設計思想

バックエンドファースト。判断に迷ったらサーバー側に寄せる。

- フロントエンドはアプリ（Go のプロセス）の中で動く。**SPA は作らない**
- サーバーが UI を制御し、HTMX がハイパーメディア駆動のインタラクションを担う
- リッチな操作が必要な箇所（ライブ画面）だけ Lit の Web Component で拡張する
- テンプレートは Atomic Design で構造化する
- クライアント側の状態とロジックは最小限にする。状態はサーバーが持つ
- **状態駆動レンダリング（HATEOAS）**: サーバーが現在の状態と権限に基づいて、利用可能なアクションだけを HTML に含める。ボタンが見えるなら押せる。見えないなら存在しない。`hidden` / `disabled` で隠さず、レンダリングしない。判定は Go 側で行う

### 1.2 技術スタック

| レイヤー | 技術 | 役割 |
|---------|------|------|
| サーバー | Go + Gin | ルーティングと SSR |
| JSON API | Huma | `/api/v1` の OpenAPI 3.1 生成と入出力検証（読み取り専用の小さな API のみ） |
| テンプレート | Templ | 型安全な Go の HTML テンプレート |
| インタラクション | HTMX 2.x + 拡張 `response-targets`（両 UI）。ホスト GUI の状態の更新は `GET /poll` のポーリング（§5.3） | サーバー駆動の DOM 更新 |
| リッチ UI | Lit（Web Components） | ライブ画面ビューア `<remo-screen-viewer>` と、ライブ操作の声のカード `<remo-live-voice>`（ホスト GUI だけ。#313） |
| スタイル | Tailwind CSS | Templ にはユーティリティクラス、Lit には Shadow DOM 内の `css` |
| ビルド | esbuild（TypeScript）、Tailwind CLI | 成果物を `static/dist/` に出力し、本番は `go:embed` で同梱 |
| シェル | Wails v3 | ホスト GUI の WebView。GUI ルーターを `AssetOptions.Handler` に渡す |

### 1.3 2 つの UI

同じ Templ の atoms / molecules を共有するが、**ハンドラと配信経路は共有しない**（ホスト専用の操作がリモートに露出しないことを構造で保証する）。

| UI | 利用者 | 配信経路 | 認可 | HTMX 拡張 |
|----|-------|---------|------|-----------|
| **ホスト GUI** | ホスト所有者（ホスト PC の Wails WebView） | GUI ルーター（プロセス内。ソケットなし） | プロセス内到達のみ | `response-targets` |
| **Web UI（ビューア）** | tailnet 上の別端末のブラウザ | リモートルーター（tailnet IP） | WhoIs + 許可リスト（API 仕様 §1） | `response-targets` |

```mermaid
graph TD
    subgraph GUI["ホスト GUI (Wails WebView)"]
        GP["Templ ページ + HTMX"]
        SSE["ポーリング GET /poll<br/>(3 秒ごと。OOB で状態を更新)"]
    end
    subgraph WEB["Web UI (ブラウザ)"]
        WP["Templ ページ + HTMX"]
        LIT["Lit アイランド<br/>remo-screen-viewer"]
    end
    subgraph SH["共有 (internal/web)"]
        TPL["Templ: atoms / molecules<br/>(organisms / pages は UI ごと)"]
        VM["view (表示用モデル)"]
    end
    GP --> SSE
    GP -- "HTML フラグメント" --> GR["GUI ルーター"]
    WP -- "HTML フラグメント" --> RR["リモートルーター"]
    LIT -- "WebSocket (JSON + バイナリ)" --> RR
    WP -- "HTMX の外側に配置" --- LIT
    GR --> TPL
    RR --> TPL
    TPL --> VM
```

## 2. HALT 標準からの差分

| HALT 標準 | 本プロジェクト | 理由 |
|-----------|--------------|------|
| Cookie セッション + CSRF トークン（meta タグ） | **Cookie を使わない**。識別は WhoIs、CSRF 対策は Host / Origin 検証 + カスタムヘッダー `X-Puppet-Remo: 1`（`<body hx-headers>` で全 HTMX リクエストに付与） | tailnet 上の ID が真実の源で、Cookie の認証が無い（NFR-S03） |
| 単一の HTTP サーバー | **GUI ルーター（プロセス内）とリモートルーター（tailnet）に分離** | ホスト専用の操作を構造でネットワークから隔離する |
| HTMX 拡張は最小限 | ホスト GUI は拡張を `response-targets` だけにし、状態の更新は `GET /poll` のポーリング（`hx-trigger="every 3s"` + OOB）にする。`sse` 拡張は読み込まない | 承認要求・リース・接続要求を GUI へ反映する（NFR-P06）。Wails v3.0.0 の Windows の AssetServer は応答をバッファして SSE が届かないため（§5.3）。Web UI は WebSocket で足りる |
| Lit は編集系のリッチ UI | ライブ画面ビューア `<remo-screen-viewer>`（リモートの Web UI）と、ライブ操作の声 `<remo-live-voice>`（ホスト GUI だけ。マイク・AudioWorklet・音声のチャンク送信がブラウザの API でしか書けないため。#313）の 2 つ | 要件が 2 画面に限られる |
| Huma で JSON API（アクションも含む） | `/api/v1/*` は読み取り専用（状態・モニター・リース）のみ。**アクションはすべて HTML を返す HTMX のルート**。MCP と WebSocket は Huma の対象外 | 状態を変更する操作の利用者は HTMX だけ。JSON の変更 API は不要 |
| 静的ファイルは Gin の `Static`、本番は `max-age=31536000` | `go:embed` した `dist/` を両ルーターで配信し、**`Cache-Control: no-cache` + `ETag`（ビルド ID）**。開発は `!production` ビルドでディスクから配信（**ユーザー承認済み**） | 単一バイナリ配布。ファイル名にハッシュを付けないため、アプリの更新後に利用者のブラウザが古い JS を長期保持する事故を避ける |
| 開発は `air` + `templ generate --watch` + `bun run dev` | **`wails3 dev`**（Go の再ビルドと再起動は Wails が行う）+ `templ generate --watch` + `frontend:dev`（esbuild のウォッチ + `WAILS_VITE_PORT` での待ち受け、Tailwind のウォッチ。§8.3） | Wails の開発サーバーとホットリロードが二重にならないようにする。`wails3 dev` は `frontend:dev` が待ち受けることを前提にする（§8.3） |
| `lib/api.ts` を共通ライブラリに含める | **初版では作らない**（**ユーザー承認済み**）。Lit から HTTP を呼ぶ箇所が無いため。必要になった時点で追加する（§6.1） | 呼び出し元が無い共通コードは持たない |
| CSP は任意（HALT 標準は規定なし） | **両ルーターの全 HTML レスポンスに CSP ヘッダーを付ける**（`script-src 'self'` / `style-src 'self'`。インラインのスクリプト・スタイル・イベント属性は禁止。§7.1。NFR-S19） | API キーの入力画面を持つホスト GUI が主な対象。共有テンプレートなので Web UI も同じ規約にする |
| `lib/ws.ts` は JSON メッセージ前提 | **バイナリフレーム（画面）と JSON テキストフレーム（制御・入力）の両方を扱う**（§6.2） | `/ws/screen` の形式（API 仕様 §5） |

## 3. ディレクトリ構成

```
internal/web/
├── view/                     # Templ に渡す表示用モデル（domain から handler が組み立てる）
├── handler/
│   ├── gui/                  # GUI ルーター用: dashboard, requests, clients, tokens, approvals,
│   │                         #   apps, tasks, agent, live（ライブ操作と声。#313）, audit, settings, update, poll(OOB), events(SSE)
│   └── remote/               # リモートルーター用: viewer, lease, clipboard, keys, live（ライブ操作。文字だけ。#313）
├── middleware/               # csp, permissions（Permissions-Policy）, hostcheck, csrfheader, whois, allowlist, bearer, killswitch
├── atoms/                    # 共有: button, input, textarea, select, checkbox, badge, spinner, toast, icon, kbd, range
├── molecules/                # 共有: card, modal, form_field, lease_badge, status_pill, token_reveal, empty_state
├── organisms/
│   ├── gui/                  # server_status_panel, session_list, lease_panel, task_panel,
│   │                         #   killswitch_button, connection_request_list, client_list, client_detail,
│   │                         #   token_list, approval_body, audit_table, audit_filter_form, settings_form,
│   │                         #   agent_settings_form, update_panel, app_list, app_form, header, sidebar
│   └── remote/               # viewer_toolbar, lease_panel, clipboard_panel, key_menu
├── pages/
│   ├── gui/                  # dashboard, requests, clients, client_detail, approval, audit, audit_detail,
│   │                         #   settings, update, tasks, task_detail, agent, apps
│   └── remote/               # viewer, pending (接続要求待ち), denied, error
└── layout/                   # gui, remote（<head>・ヘッダー・`hx-headers`・スクリプトの読み込み）

static/
├── package.json              # esbuild, tailwindcss, lit, htmx.org, htmx-ext-*, @fontsource-variable/{jetbrains-mono,noto-sans-jp,sora}, subset-font, @open-wc/testing, @web/test-runner, @playwright/test
├── playwright.config.ts      # E2E の設定（Chromium のみ。テスト専用サーバーをビルドして起動する webServer。§9）
├── esbuild.config.mjs
├── src/
│   ├── components/
│   │   ├── screen-viewer/    # remo-screen-viewer.ts（+ テスト）
│   │   ├── live-voice/       # remo-live-voice.ts（声のカード。#313）、capture.ts（getUserMedia・AudioContext・AudioWorklet）、audio.ts（16 bit PCM・24 kHz・モノラルへの変換。純粋な関数）、protocol.ts（`/live/voice*` の応答の読み取り）、pcm-worklet.ts（AudioWorklet のプロセッサ。別のエントリー）（+ テスト）
│   │   └── lib/              # ws.ts, logger.ts
│   ├── app/                  # htmx-config.ts（classic スクリプト）, app.ts（グローバルのエラーリスナー・トークンのコピー）
│   └── css/app.css           # Tailwind のエントリーポイント
├── dist/                     # ビルド成果物（go:embed。.gitignore）
└── e2e/                      # Playwright の E2E（§9。*.spec.ts・制御エンドポイントのクライアントと CSP 監視の helpers.ts）
```

- `atoms` / `molecules` は 2 つの UI で**共有**し、`organisms` / `pages` は UI ごとに分ける。共有側は UI 固有の URL を持たない（URL は props で受ける）
- `handler/gui` と `handler/remote` は互いを import しない。ハンドラが使えるのは `service` と `domain`（`repository` / `platform` / `tailnet` は不可。`scripts/check-imports.sh` が検査する。[コンポーネント設計](../components/overview.md) §6・§13.1）
- `view` は Templ 用の表示モデル（例: `LeasePanelView`、`ClientRowView`）。Templ は `domain` / `service` を import せず、`view` だけを受け取る
- `go:embed` は `static/dist` を対象にする。開発ビルド（`!production`）はディスクから読む（§8.3）

## 4. Templ（Atomic Design）

### 4.1 層

| 層 | 責務 | 例 |
|----|------|----|
| atoms | 最小の UI 要素。単一の責務 | button, input, badge, spinner, toast |
| molecules | atoms の組み合わせ | form_field, modal, lease_badge, token_reveal |
| organisms | 機能単位。HTMX の `hx-*` を持つ | lease_panel, client_list, viewer_toolbar |
| pages | ページ全体 | viewer, dashboard, clients |
| layout | `<html>`・`<head>`・共通ヘッダー・スクリプト | gui, remote |

### 4.2 コンポーネントの規約

- 単純なコンポーネント（引数 3 個以下）は直接パラメータ、複雑なものは `Props` 構造体にする
- バリエーションは `const` + 独自型で型安全にする（`ButtonVariant` など）
- 子要素は `templ.Component` のスロット（`{ children... }`）で受ける
- HTML 属性のパススルーは `Attrs templ.Attributes`
- スクロールする領域（`overflow-auto` / `overflow-x-auto` の要素。表の横スクロール・`max-h` の `<pre>` など）には `{ atoms.ScrollRegion("名前")... }` を付ける（B6）。`tabindex="0"`・`role="region"`・`aria-label` を 1 か所で付ける属性で、中にフォーカスできる要素が無くても Tab で領域に入れ、矢印・PageUp/PageDown・Space・Home/End でスクロールできる。リングは `app.css` の `:focus-visible`。行にリンクがある一覧表（監査ログ・タスク一覧）でも付ける（付けないと Tab で枠に止まれず、領域名が読み上げに出ない。#299）。`internal/web/scroll_region_test.go` が templ 全体の付け忘れを検査する
- 状態の分岐・権限の判定は**ハンドラが行い、`view` に結果として渡す**。テンプレートは `if` で描画の有無を決めるだけで、権限のロジックを持たない

### 4.3 状態駆動レンダリングの例（リースパネル）

```go
// internal/web/organisms/remote/lease_panel.templ
type LeasePanelView struct {
    State     string // "idle" | "pending_approval" | "held"
    Holder    *HolderView // 種別（mcp / web / agent）・名前・タスクの要約（agent のときだけ。状態・ステップ数 / 上限・経過時間と上限・開始時刻・依頼元。指示と最終回答は出さない。FR-W08）
    Mine      bool
    CanAcquire, CanRelease, CanRevoke bool // ハンドラが LeaseManager の状態から決める。pending_approval（M3）はすべて false（承認待ちの表示だけ。操作を持たない）
}

templ LeasePanel(v LeasePanelView) {
    <section id="lease-panel"
             hx-get="/viewer/lease"
             hx-trigger="remo:lease-changed from:#viewer-root"
             hx-swap="outerHTML">
        @molecules.LeaseBadge(v.State, v.Holder)
        if v.CanAcquire {
            @atoms.Button("操作権を取得", atoms.ButtonPrimary, hx.Post("/viewer/lease/acquire"), hx.Target("#lease-panel"))
        }
        if v.CanRelease {
            @atoms.Button("解放", atoms.ButtonSecondary, hx.Post("/viewer/lease/release"), hx.Target("#lease-panel"))
        }
        if v.CanRevoke {
            @atoms.Button("強制剥奪", atoms.ButtonDanger, hx.Post("/viewer/lease/revoke"), hx.Target("#lease-panel"))
        }
    </section>
}
```

- リースが `idle` なら「取得」だけ、他者の保持中なら「強制剥奪」だけ、自分が保持なら「解放」だけを描画する
- 保持者が `agent` のとき（M4）は、実行中のタスクの要約（`[data-lease-task]`）を添える。`handler/remote` は狭い読み取りのインターフェース `TaskSummaries`（`Running(ctx)`。実体は `service.TaskAdmin`）から取り、`view.ViewerTask` に写す。ビューアはタスクの依頼元とは別のクライアントなので、写すのは状態・ステップ数と上限・経過時間と上限・開始時刻・依頼元の表示名だけで、`prompt`・`result_text` は `view` に持たない
- キルスイッチ中は操作系を一切描画しない（そもそもリモートのページは 503 になる。ホスト GUI は解除ボタンだけを描画する）
- `hx.Post(...)` などは `hx-*` 属性を組み立てる補助関数（`atoms` に置く）。URL はハンドラ側（または view）が持つ文字列で、JS には書かない

## 5. HTMX パターン

### 5.1 ルートの 3 パターン

| パターン | 例 | `HX-Request` | 返却 | 登録先 |
|---------|----|-------------|------|--------|
| ページルート | `GET /viewer`、GUI の `GET /clients` | で分岐する | フルページ（`layout` 込み）またはフラグメント | Gin |
| アクションルート | `POST /viewer/lease/acquire`、`PATCH /clients/{id}`、`GET /viewer/lease` | しない | **常にフラグメント** | Gin |
| API ルート | `GET /api/v1/status` | しない | JSON（problem+json のエラー） | Huma |

- **Web UI・GUI のルートは常に HTML**。`HX-Request` の有無で JSON に切り替えない（JSON を返すのは `/api/v1` と MCP のみ。API 仕様 §1）
- 同じ URL をブラウザが直接開いても、HTMX が部分更新しても動く（ページルート）。ページルートの分岐の実装は次のとおり。

```go
func (h *Handler) Clients(c *gin.Context) {
    v := h.clientsView(c.Request.Context())
    if c.GetHeader("HX-Request") != "" {
        organisms.ClientList(v).Render(c.Request.Context(), c.Writer)
    } else {
        pages.Clients(v).Render(c.Request.Context(), c.Writer)
    }
}
```

- 状態変更のルートは `X-Puppet-Remo: 1` を必須にする（リモートのみ。API 仕様 §1 の連鎖の 2。ホスト GUI のルーターには付けない — ソケットを開かずプロセス内の WebView だけが到達できるため。前提は API 仕様 §7 の冒頭）。`<body hx-headers='{"X-Puppet-Remo":"1"}'>` で全リクエストに付与する
- ビューアのページには `X-Viewer-Id` も付ける: `<main id="viewer-root" hx-headers={ templ.JSONString(map[string]string{"X-Viewer-Id": id}) }>`（`hx-headers` は子孫へ継承され、親の値とマージされる）

### 5.2 OOB（Out of Band）スワップ

1 レスポンスで複数の DOM を更新する。**副作用の反映だけ**に使い、メインの更新には使わない。3 箇所以上の同時更新は設計の見直しのサインとする。

| 場面 | メイン（`hx-target`） | OOB |
|------|---------------------|-----|
| 接続要求を許可・拒否（GUI） | 要求の一覧 | ヘッダーの件数バッジ、トースト |
| トークンを失効（GUI） | トークン一覧 | トースト |
| キルスイッチを発動・解除（GUI） | ダッシュボード | ヘッダーの状態バッジ |
| 設定を保存（GUI） | フォーム | トースト |
| 強制剥奪（GUI）の確定 | リースの表示 | モーダルを閉じる、トースト |
| 強制剥奪（Web）の確定 | リースパネル | モーダルを閉じる、ビューアの操作部（`#viewer-ops`）。トーストは返さない |

### 5.3 状態の更新: ポーリング `GET /poll`（ホスト GUI のみ）

**決定**: ホスト GUI の状態（サーバー状態・セッション・リース・キルスイッチ・接続要求の件数と一覧・トースト）は、レイアウトが `GET /poll` を 3 秒ごとに呼び、応答の OOB（`hx-swap-oob`）で差し替える。SSE（`GET /events`）は GUI のレイアウトから購読しない。

理由: Wails v3.0.0 の Windows の AssetServer は、`AssetOptions.Handler` の応答をハンドラが返るまでバッファし、`http.Flusher` を持たない（`internal/assetserver/webview/responsewriter_windows.go`）。ホスト GUI は `AssetOptions.Handler` でしか配信しないため、開いたままの SSE の応答は WebView に届かない。

```html
<body hx-ext="response-targets" hx-headers=...>
  <section id="server-status">…</section>
  <section id="sessions">…</section>
  <section id="lease">…</section>
  ...
  <div id="live-poll" hx-get="/poll" hx-trigger="every 3s" hx-swap="none" hx-include="[data-poll-rev]"></div>
</body>
```

- `GET /poll` は 1 回の応答に、いま更新すべき領域の OOB のフラグメントを並べる。API 仕様 §7.4 の対応表と同じ領域・同じ描画（`ServerStatusBody` など、SSE の `data` と共通のコンポーネント）を使い、描画のロジックを二重に持たない
- `hx-swap="none"` でも OOB の差し替えは行われる。`#live-poll` は `#main` の外にあるため、ページ遷移（`hx-boost`）で消えない
- **表示中の領域だけを更新する**: 一覧・パネルのように作り直す領域（接続要求の一覧、キルスイッチのパネル）は、描画した状態の版を隠し入力（`<input type="hidden" name="rev_…" data-poll-rev>`）に持つ。`hx-include="[data-poll-rev]"` がそれを `/poll` のクエリで送り返し、サーバーは**版が変わった領域だけ**を差し替える。そのページに無い領域は版が送られないため、差し込み先の無い OOB を返さない。入力中の許可フォームなどを、ポーリングで消さないための仕組み
- ヘッダーのキルスイッチのバッジとサイドバーの件数バッジは、軽い差し替え（中身だけ）で常に返す
- トーストは、`Bus` の `toast` を `gui.Handler` が `New` で購読して溜めておき、`GET /poll` が取り出して、完了の通知（`info`）は `#toast-root` に追加する OOB に、エラー（`error`）は `#alert-root` を置き換えるインラインアラートの OOB（`organisms.AlertOOB`）にする（取り出したものは次の応答に出ない。バッファは `Bus` の購読者ごとの上限 16 件で、超えた分は古いものから捨てる）
- `approval` のイベントは DOM を更新しない。承認ダイアログのウィンドウは Go 側（`app` の `approvalDialogs` が `Bus` から購読）が開き、`approval-closed`（承認待ちの終了）で閉じる（ポーリングの対象外。M3・#68）。ダイアログの残り時間（60 秒のカウントダウン）だけは、ダイアログのページ自身が HTMX の `hx-trigger="every 1s"` で `GET /approvals/{id}` を呼んで `#approval-remaining` を差し替える（`#live-poll` は使わない。専用ウィンドウにレイアウトのポーリングは無い。Lit は使わない。§6 の基準）。許可・拒否の応答の `HX-Trigger: closeWindow` は `static/src/app/app.ts` が受け、Wails のランタイム（`/wails/runtime.js`。同一オリジンの外部スクリプト）の `Window.Close` でウィンドウを閉じる（CSP を守る。インラインスクリプト・ハンドラ属性は使わない）
- `GET /events`（SSE）は仕様のまま残す。ストリームを流せる経路で GUI を配信するとき・テストのために使える。`sse` 拡張の JS（`dist/js/sse.min.js`）も配信物に残すが、レイアウトは読み込まない
- ポーリングの間隔は 3 秒。画面が隠れている間の停止は行わない（`hx-trigger` のフィルターは eval が要るため CSP の都合で使えない。§7）

### 5.4 ローディングと遷移

サーバーが真実。応答を待つのが正しい姿勢で、Optimistic UI は使わない。スケルトンスクリーンも使わない。

| 場面 | 手法 |
|------|------|
| 部分更新 | `hx-indicator` で対象にスピナー atom を表示 |
| ページ遷移（ホスト GUI のサイドバーのみ） | `hx-boost` + `#main` への差し替え。グローバルに有効化しない |
| 狭い幅のレイアウト（ホスト GUI。#51・#100） | `md`（768px）未満のサイドバーは、本文の外に出る左のドロワー（`fixed`・幅 78vw・上限 320px（`w-[78%] max-w-[320px]`。デスクトップの常設ナビは `md:w-60` = 240）・`--z-drawer`）で、ヘッダーのハンバーガー（`data-nav-toggle`）で開く。スクラム（`#nav-scrim`。ナビの外に置く）・ナビのリンク・Esc で閉じ、開いたら先頭のリンクへ、Esc で閉じたらハンバーガーへフォーカスを移す。開いている間は、ナビに `role="dialog"`・`aria-modal="true"`・`aria-labelledby="sidebar-nav-title"`（見出しは先頭の「メニュー」。見た目は変えない）を `app.ts` の `setNavOpen` が付け、閉じたら外す（`md` 以上は常設のナビゲーション（landmark）、閉じている間は `visibility: hidden` なので、マークアップには静的に書かない。ナビの枠（`#sidebar-nav`）は遷移で差し替えない。#202）。 トーストの扱い（#170）は、下の「モバイルナビのドロワーの inert とフォーカスの閉じ込め」に書く開閉の状態は `body[data-nav-open]`（`app.ts`。ナビの枠は差し替えないが、状態はナビの外に置く）で、見た目は `app.css` の `.nav-drawer`・`.nav-scrim`（出入りは fade + 8px の移動（`--motion-slow`・`--motion-shift`）。`reduced-motion` では移動せずフェードだけ）。`md` 以上は従来どおり左に常時見える（`md:static`）。本文の余白は `p-4`（`md` 以上は `p-6`）。360px 幅でもページ全体が横に広がらない |
| 二重送信の防止 | `hx-disabled-elt="this"` |
| 確認が要る操作（クライアント削除、トークン失効、キルスイッチ解除など） | サーバーが描画した確認のモーダル（molecule）を `hx-get` で開き、確定のボタンだけが実際のアクションを送る |
| ファイル選択（起動許可アプリの実行ファイル。M1.5） | 「参照…」のボタンが `hx-post="/apps/pick-file"`、`hx-target="closest [data-field=exe_path]"`（`exe_path` の入力欄を包む要素。`form_field`）、`hx-swap="outerHTML"` で送る（フォームの `hx-target` などの継承を上書きする）。`hx-vals` の `form_id`（フォームの要素 id。追加は `app-form-new`、編集は `app-form-{id}`）で、応答の入力欄の `id` を追加・編集のフォームごとに重ならない値にする。サーバーは `app-form-` で始まる安全な文字だけの値以外を `app-form-new` に置き換える。サーバーがネイティブのダイアログを開き、選ばれたパスを入れた入力欄を返す（キャンセルは 204 で差し替えない）。入力欄は手入力のままでも使える（ダイアログは補助）。ダイアログの表示中はボタンを `hx-disabled-elt` で無効にし、`hx-indicator` を出す。JS（Wails の `runtime.js` の `Dialogs`）は使わない |

**起動許可アプリ画面（M1.5。`/apps`）**: 一覧（`app_list` organism。表示名・実行ファイル・引数・作業ディレクトリ・編集・削除）と追加・編集のフォーム（`app_form` organism）をホスト GUI のサイドバーに加える。追加・編集のフォームは、実行ファイル・表示名・引数（`textarea`。1 行 1 引数）・作業ディレクトリの項目と、各項目の検証メッセージ（422 のフラグメントが入力値を残して再描画する。`hx-target-422`）を持つ。常時表示の注意書き（`cmd.exe`・`powershell.exe` などの登録は任意コードの実行を許す。NFR-S20）を置く。削除は確認モーダルを経る（上の表）。許可リストの変更はホスト所有者の操作でだけ起きるため `GET /poll` の対象にしない（操作の応答のフラグメントで一覧を更新する）。パスと引数は、ホスト GUI の HTML にだけ出し、リモートの UI（`organisms/remote`・`pages/remote`）と MCP には出さない（M2 の Web UI にも許可リストの画面は作らない。起動の方式の切り替えと拒否リストも同じ）。

- ルートの応答（`handler/gui/apps.go`）: `GET /apps` は `HX-Request` なら一覧（`#app-list`）、`GET /apps/new` は追加フォーム、`GET /apps/{id}/edit` は編集フォームのフラグメント（`HX-Boosted` とそれ以外はフルページ。`/apps/{id}/edit` のフルページは一覧の該当行が編集フォームになる。対象が無ければ 404）。`POST /apps` の 200 は一覧（`#app-list` を差し替え）に、追加フォームを空に戻す OOB（`#app-form-new`）とトーストを添える。`PUT /apps/{id}` の 200 は行のカード（編集フォームを差し替え）とトースト。422 はどちらもフォーム自身（`hx-target-422="this"`）を、入力値（引数は入力どおりの複数行）と項目別のメッセージ付きで再描画する。50 件到達の 409 `conflict` と、想定外のエラーはインラインアラートのフラグメント（`HX-Retarget: #alert-root`）。`DELETE /apps/{id}` の 200 は一覧に、モーダルを閉じる OOB とトーストを添える
- 引数は、入力欄の文字列をそのまま（LF・CRLF どちらも）`domain.ParseArgsLines` で 1 行 1 引数に分け、空行は捨てる。編集フォームは保存済みの引数を改行でつないで出す
- 実装は `organisms/app_list.templ`（`AppList`・`AppCard`）・`organisms/app_form.templ`（`AppForm`・`AppExePathField`）・`pages/apps.templ`・アトム `textarea`。ハンドラは `service.AppRegistry` を `gui.Deps.Apps`（利用者側のインターフェース `gui.Apps`）で受け、`platform` を import しない

**起動の方式と拒否リスト（`/apps`。#88。FR-H12）**: 同じ画面の許可リストの一覧の前後に、**起動の方式**のパネルと**拒否リスト**のセクションを加える。どちらもホスト GUI のルーターだけで、リモートの UI・MCP には作らない（切り替えはホスト GUI でだけできる。NFR-S20）。

- 「起動の方式」のパネル（`organisms/app_launch_mode.templ` の `LaunchModePanel`。`#launch-mode`）: 現在の方式を示す。ホワイトリスト方式（既定）は「一覧に登録したアプリだけが起動でき、ほかはすべて拒否する」と、**「ブラックリスト方式に切り替える…」**のボタン（`GET /apps/mode/confirm?mode=denylist` で確認モーダルを開く）。ブラックリスト方式は、拒否リストに載せたアプリ以外はリモートの AI が `launch_app` にパスを渡して何でも起動できること（登録済みのアプリも `app_id` で起動でき、拒否リストに当たるものは起動できないこと）を警告（`role="alert"`）で常時表示し、**「ホワイトリスト方式に戻す」**のボタン（`PUT /apps/mode`、`mode=allowlist`。確認モーダルは挟まない）を出す。確認モーダルは、`cmd.exe`・`powershell.exe` などのコマンドインタープリタも拒否リストに載せない限り起動できること、引数・作業ディレクトリは渡せないこと、いつでも戻せることを書き、確定ボタンが `PUT /apps/mode`（`mode=denylist`）を送る
- 「拒否リスト」のセクション（`DeniedSection`。`#denied-section`。許可リストの下）: 項目を種別（`パス` / `実行ファイル名`）と値で並べ、編集・削除（確認モーダル `GET /apps/denied/{id}/delete/confirm` を経る）と、1 つの入力欄「パスまたは実行ファイル名」の追加フォームを持つ（`\` `/` `:` を含めばパス、含まなければ実行ファイル名として扱う）。登録済みの件数 / 上限 200 件を出す。常時表示の説明: 拒否リストはブラックリスト方式のときだけ効くこと（ホワイトリスト方式のときは「いまは使われていません」を添える）、パスは実体のパス（リンク・8.3 の短い名前を解決したもの）、実行ファイル名はどのフォルダーにあっても名前で照合すること、大文字小文字は区別しないこと、ファイルを**コピーして別の名前にしたものは名前では見分けられない**こと、`cmd.exe`・`powershell.exe` などのインタープリタを載せないと任意コードの実行を許すこと
- ルートの応答（`handler/gui/apps_launchmode.go`。すべてホスト GUI のルーターだけ。リモートのルーターには無い）: `PUT /apps/mode` の 200 は方式のパネルに、拒否リストのセクションの OOB（有効・無効の表示が変わる）・確認モーダルを閉じる OOB・トーストを添える。定義外の `mode` は 422。監査に書けず方式を元に戻せなかったとき（`audit_unavailable` の Detail `subject = launch_mode`・`restored = false`）は 503 のアラート（「監査ログに書き込めず、起動の方式を元に戻すこともできませんでした。現在の状態を確認してください。」）に、保存された実際の方式の `LaunchModePanel`（`LaunchModePanel.OOB`）と拒否リストのセクションの OOB を添える。戻せたときの 503 は「変更しませんでした」のアラートだけ。ほかの設定変更（設定・起動許可リスト・拒否リスト・エージェントの設定・高速パスの設定・API キー。#182）の `audit_unavailable` も同じ文型のアラート（`handler/gui/errors.go` の `auditChangeFailure`。対象の呼び名は `Detail.subject` で選ぶ）だけで、画面は再描画しない。`GET /apps/denied` は拒否リストのセクションのフラグメント（編集のキャンセルが使う）、`GET /apps/denied/{id}/edit` はその行が編集フォームのセクション（対象が無ければ 404）。`POST /apps/denied`（フォーム `value`）・`PUT /apps/denied/{id}`（フォーム `value`）・`DELETE /apps/denied/{id}` の 200 は拒否リストのセクション全体（成功も検証エラーも `#denied-section` を差し替える。422 は入力値とメッセージ付きで再描画。`hx-target-422="#denied-section"`）。200 件到達の 409 `conflict` と想定外のエラーはトーストのフラグメント
- 方式・拒否リストの変更は、許可リストと同じくホスト所有者の操作でだけ起きるため `GET /poll` の対象にしない。監査は `settings.launch_mode.update`（方式が変わったときだけ）・`settings.launch_denylist.create` / `.update` / `.delete`（API 仕様 §7.2）

**接続要求の履歴（`/requests/history`。FR-H03）**: 「接続要求」画面の「未処理」と「履歴」を `RequestsTabs` organism のタブで切り替える（どちらも `hx-boost`・`hx-target="#main"`・`hx-target-error="#main"`。サイドバーの強調は「接続要求」のまま）。履歴は `ConnectionRequestHistory` organism（`#request-history`）で、届いた日時・デバイス名・tailnet IP・ユーザー・結果（許可・拒否・失効・未処理のバッジ）・処理した日時の表を、読み取り専用で出す。件数が増えても重くならないよう、**1 ページ 20 件の固定のページ送り**にする（全件の読み込みも件数の上限による打ち切りもしない）。ページはクエリ `page` で、前へ・次へのリンクは `hx-get`・`hx-target="#request-history"`・`hx-swap="outerHTML"`・`hx-push-url="true"` で表だけを差し替える（`href` も持つため、JS なしや履歴の復元でも同じ URL でフルページが開く）。履歴は `#request-list` と違い `data-poll-rev` を持たず、`/poll` の対象にしない（表示中の表を勝手に差し替えない）。実装は `organisms/request_history.templ`・`pages/request_history.templ`

**ログ画面（`/logs`。FR-H13）**: サイドバーの「ログ」（`navItems`・`view.NavLogs`）。アプリの運用ログ（NFR-O01。ファイル）を、日時・レベル（`atoms.Badge`。ERROR は danger・WARN は warn・INFO は ok・DEBUG は neutral）・内容（メッセージと属性の `キー 値`）の表で新しい順に出す。`AppLog` organism（`#app-log`）が、レベルの絞り込み（「すべて」「WARN 以上」「ERROR のみ」のリンク。クエリ `level`）・表・ページ送り（クエリ `page`。1 ページ 50 件の固定。「接続要求の履歴」と同じ理由）を持ち、リンクは `hx-get`・`hx-target="#app-log"`・`hx-swap="outerHTML"`・`hx-push-url="true"` で `#app-log` だけを差し替えて URL を更新する（絞り込みのリンクはページを 1 に戻し、ページ送りは `level` を保つ）。ログファイルのパスと「ログフォルダーを開く」ボタンはページ（`pages/logs.templ`）の見出しの下に並べて出す（フラグメントには含めない。絞り込み・ページ送りで差し替わらない）。ボタン（`atoms.Button` の secondary。`data-log-open-folder`）は `hx-post="/logs/open-folder"`・`hx-swap="none"`・`hx-disabled-elt="this"` で、本文もパラメーターも送らず、応答の OOB のトースト（成功は「ログフォルダーを開きました。」、失敗は固定の文言のインラインアラート。`HX-Retarget: #alert-root`。パス・OS のエラー文は出さない）だけを反映する（Issue #54）。**開く場所の安全性は「パスを引数にしない」ことで保つ**: `gui.Logs.OpenFolder(ctx)` に引数は無く、実体の `app.LogReader` が常に `filepath.Dir(Path())`（ログフォルダー）を `platform.FolderOpener` へ渡す。URL・フォーム・クエリからパスを受ける経路は無く、任意のパスを開けない。`web` は `platform` を import せず、OS 呼び出しは `service.AppLog` の背後にある（`scripts/check-imports.sh`）。ログの内容は読み取り専用で、`/poll` の対象ではない（手動の再読み込み。絞り込みのリンクのクリックでも最新になる）。ハンドラは `gui.Deps.Logs`（利用者側のインターフェース `gui.Logs`。実体は `app.LogReader`）で受ける。ログの文字列はすべて templ がエスケープする。ログに秘密が出ないこと（NFR-S13）は、書き込み側の `ReplaceAttr` と読み出し側の `redactString` で守る（[アーキテクチャ「運用ログと監査ログ」](overview.md)）

**監査ログ画面（`/audit`・`/audit/{id}`。FR-AU05、FR-H08。M3・#72）**: サイドバーの「監査ログ」（`navItems`・`view.NavAudit`）。ホスト GUI だけの読み取り専用の画面で、リモートのルーターには作らない。`organisms.AuditList`（`#audit-list`）が、絞り込みフォーム（`AuditFilters`。`molecules.FormField`・`atoms.Input` / `Select`。開始・終了日時は RFC 3339 のテキスト入力（`datetime-local` への変換はしない）・クライアント（`HostAdmin.Clients` の一覧。削除済みのクライアントの行は絞り込みの選択肢には出ず、一覧ではスナップショットの名前で出る）・種別・結果・イベント名の部分一致）・`ts` 降順の表（日時は `Location` のローカル時刻・クライアント・種別・イベント（詳細へのリンク）・結果バッジ（`ok` は ok、`denied` は warn、`error` は danger）・所要時間・サムネイルの有無）・`molecules.Pager` の「前へ（新しいログ）／N ページ目／次へ（古いログ）」（#167。1 ページに収まる一覧には出さない。`cursor` は前向きだけなので、前へは URL の `back`（そこまでに通った 2 ページ目以降の先頭の cursor。繰り返しのクエリ）をたどって戻る。`handler/gui/pager.go` の `pageTrail`）を持つ。フォームとページ送りは `hx-get`・`hx-target="#audit-list"`・`hx-swap="outerHTML"`・`hx-push-url="true"` で `#audit-list` だけを差し替えて URL を更新し、不正な値の 422 は `hx-target-422="#audit-list"` で同じ場所に項目別のメッセージ（`data-field-error`）付きで描き直す。`AuditDetail` organism は項目・引数のキー・値の表・サムネイル（`<img src="/audit/{id}/thumbnail">`。CSP の `img-src 'self'` で足りる。無いときは理由の文）を出す。ポーリング（`/poll`）・SSE の対象にしない（読み取りだけで、自動更新しない）。値は `AuditReader` が秘密を伏せたものだけで、templ が HTML エスケープする。見た目の確認用の画面は `internal/router/internal/guidemo`（スクリーンショットは `docs/screenshots/m3/`）。

**設定画面の監査ログ・更新のグループ（`/settings`。FR-S07、FR-S09。M3・#73）**: `organisms.SettingsForm` に `<fieldset>` を 2 つ足した（`data-settings-group="audit"`・`"update"`）。監査ログのグループは、常に出す注意書き（`data-notice="audit-plaintext"`。サムネイルと本文は平文で保存される・BitLocker でのドライブ全体の暗号化・サムネイルの保存の無効化の案内。NFR-S11）、`audit.thumbnails_enabled` と `audit.record_text` のチェックボックス（`audit.record_text` には常に出す警告文 `data-notice="audit-record-text"`。有効にするときの確認モーダルは作らない）、`audit.retention_days`（日）と `audit.thumbs_max_bytes`（バイト。単位は未決のため換算しない）の数値入力。更新のグループは `update.channel`（正式版 `stable` が既定 / ナイトリー）と `update.apply_mode`（`confirm` が既定）の選択（どちらも `atoms.Select`。#74 で `update.channel` を足し、説明を更新の確認の間隔・自動適用の条件に更新した）。検証は既存の項目と同じくサーバーが行い、422 で入力値と項目別のメッセージ（`data-field-error`）付きにフォームを再描画する。`log.level` は未決のため出さない。

**エージェント設定画面（`/agent`。FR-H11、FR-G14、FR-G22、NFR-S14。M4・#19）**: サイドバーの「エージェント」（`view.NavAgent`）。`pages.AgentSettings` / `AgentSettingsBoosted` が説明（既定は無効。`data-notice="agent-default-off"`）と `organisms.AgentSections`（`#agent-sections`）を包む。`AgentSections` は 2 つのカード（OpenAI のエージェント、高速パス（TypeSafe））で、それぞれ `organisms.APIKeyPanel`（キーの登録）と設定フォーム（`organisms.AgentForm`・`FastpathForm`）を持つ。2 つのフォームは `id`・`hx-put`・`hx-target="this"`・`hx-target-422="this"`・`novalidate` で自身を差し替える（`SettingsForm` と同じ規約）。**同意**は 2 つが別のチェックボックスと文言（`data-consent="openai"`・`"typesafe"`）: OpenAI は「スクリーンショット（プライマリモニターの全体）と指示・操作の履歴が OpenAI に送信される」、TypeSafe は「指示・前面のウィンドウのタイトルとプロセス名・要素の ID・役割・ラベル・有効か・直近 5 件の高速ステップの説明文が送信される。スクリーンショット・要素の値・入力した文字・キー入力・API キーは送らない」（FR-G14・G18・G22、NFR-PR04）。同意済みなら日時（`data-consent-at`）を出し、チェックを入れて描画する。**キーの入力欄**（`atoms.SecretInput`）は `type="password"`・`autocomplete="off"` で、`value` 属性を持たない（props にも値を受ける欄が無い）。パネルが受け取るのは登録の有無（真偽値）と失敗の理由だけ。削除ボタンは `hx-get` で確認モーダル（`#modal-root`）を開き、確定の `DELETE` は `#agent-sections` 全体を差し替える（有効・同意も変わるため）。JavaScript は HTMX のほかに、キーの入力欄の「変更」と表示切り替えだけを `app.ts` が担う（次の段落）。

**秘密の入力欄の状態（`organisms.APIKeyPanel`・`atoms.SecretInput`。#149。ガイドの「秘密の入力欄」）**: 未登録は最初から入力欄（バッジなし）。登録済みは入力欄の代わりに「登録済み」バッジ（`atoms.BadgeSoft`: `--accent-soft` 地・`--mute-on-soft` 文字・xs12・高さ 22px・角丸 full）と「変更」ボタン（Secondary・Small。`data-secret-change`）を出し、バッジと入力欄は並べない。入力欄の側（`data-secret-edit`: 入力欄と「置き換える」ボタン）は `hidden` で描画しておき、「変更」で `app.ts` が `[data-secret-saved]` を隠して `[data-secret-edit]` を出し、空の入力欄にフォーカスする（状態は DOM の `hidden` だけで、値は持たず・戻さない）。登録の失敗（422）の再描画は、変更を押したあとの状態として入力欄（空）を見せる。入力中の値の表示切り替えは Iconoir の Eye / EyeClosed のアイコンボタン（`data-secret-toggle`・`aria-controls` で入力欄を指す）で、`type` の password ⇄ text と `aria-pressed` を `app.ts` が合わせる（ラベル「入力を表示する」は固定。アイコンの切り替えは CSS の `aria-pressed`）。`--mute-on-soft`（`color-mix(in srgb, var(--mute) 85%, var(--ink))`）は `app.css` のトークン。

**フォームのグループ（`molecules.FieldGroup`。#151。ガイドの「フォームのグループ見出し」）**: `<fieldset>` + `<legend>` は `FieldGroup(legend, class, attrs)` を使う（設定画面の監査ログ・更新、接続要求の「使える機能」）。legend は h4 の段（sm14・SemiBold・行の高さ 1.4。タグは見出しにせず legend のまま）、グループの上に `--border` 1px の線、中の項目の間隔は `--gap-field`（`gap-4`。`flex flex-col`）、`min-w-0`。fieldset を直接書かない。

**前へ／次へだけのページ送り（`molecules.Pager`。#152。ガイドの「前へ／次へだけのページ送り」）**: 件数が分からない一覧向け。ログ（`/logs`）・接続要求の履歴（`/requests/history`）・監査ログ（`/audit`）・タスク（`/tasks`）が使う（監査ログ・タスクの cursor は前向きだけなので、「前へ」は URL の `back` に積んだ道のりで戻る。ページ番号は道のりの長さ。#167）。`<nav aria-label="ページ送り" data-pager>` の両側にボタンを常に出し、中央に「N ページ目」（sm14・`--mute`）。端の側は `<a>` ではなく `disabled` の `<button>`（opacity .4）で、`data-pager-prev` / `data-pager-next` は両方の形に付く。ページ送りは一覧の領域ごと `outerHTML` で差し替わるので押したリンクは消えてフォーカスを失う。`app.ts` が `htmx:beforeRequest`（リクエストを起こした要素の `data-pager-*`）で押した側を覚え、`htmx:afterSwap` のあと、その側のボタンが使えればそこへ、端で `disabled` なら反対側のボタンへフォーカスを移す（キーボード操作が途切れない）。

**ページ送りの狭い幅（#179）**: `Pager` の `<nav>` は、sm（640px）未満では 3 列のグリッド（`grid-cols-[1fr_auto_1fr]`）で「‹ 前へ」「N ページ目」「次へ ›」を **1 行**に並べる（ボタンを折り返さない。390 幅で 1 行 32px・横スクロールなし）。呼び出し元の `PrevLabel` / `NextLabel`（「前へ（新しいタスク）」など）は 390 幅で 3 列に入りきらないので、sm 未満では見た目だけを短い表示（`‹ 前へ` / `次へ ›`。`aria-hidden`）に替え、ボタンの名前は `aria-label` に `PrevLabel` / `NextLabel` をそのまま付けて意味（新しいほう／古いほう）を保つ。sm 以上は従来どおり、両端寄せの flex で長い表示。端の側の `disabled` の `<button>` も同じ。`TestPagerIsOneRowOnNarrowWidthsWithShortLabels`（`molecules/pager_test.go`）で固定する。

**モバイルナビのドロワーの inert とフォーカスの閉じ込め（#132）**: ドロワー（`#sidebar-nav`）を開いている間、`app.ts` は背面（`layout.GUI` の `data-nav-background`: ヘッダー・アラート・本文の列）に `inert` を付け、Tab・クリック・読み上げの対象から外す（スクラム `#nav-scrim` は背面の外に置くので、クリックで閉じられる）。Tab はドロワーのリンクの中で循環する（末尾で Tab → 先頭、先頭で Shift+Tab → 末尾。フォーカスが外にあれば中へ戻す）。閉じる（ハンバーガー・スクラム・リンク・Esc・md 以上への拡大）と `inert` を外し、フォーカスを開く前にあった要素（無ければハンバーガー）へ戻す。ハンバーガーは md 以上では出ないので、この動作は md 未満でしか起きない（md 以上では何もしない）。

**ドロワーが開いている間のトースト（#170）**: トースト（`#toast-root`。ナビの外・`--z-toast` でドロワーの上）は背面（`data-nav-background`）に含めず、`inert` にしない。理由は 2 つ。(1) `inert` の中は読み上げの対象から外れ、`aria-live` の更新も届かない（Issue の「背面と同じく `inert` + `aria-live`」は成り立たない）。(2) トーストは操作できる部品（リンク・ボタン・`tabindex`）を持たない（閉じるのは 3 秒の自動消去だけ）ので、Tab の循環（`trapNavFocus`。ドロワーのリンクだけを巡る）とも矛盾せず、フォーカスがドロワーの外へ抜けることもない。 ただしドロワーは `aria-modal` で、ダイアログの外が読み上げの対象から外れることがあるため、開いている間はトーストの文言をドロワーの中の `#nav-live`（`role="status"`・`sr-only`）へ `settleToasts` が写して読み上げさせ、`#toast-root` は `aria-hidden` にして二重に読ませない（閉じたら両方とも元に戻す）。トーストに操作できる部品を足すときは、この前提（Tab が外へ抜けない）を見直す

**エージェント設定画面の ChatGPT のプランのカード・Codex 経由のカード（`/agent`。FR-H11、FR-G25〜G40、NFR-S21〜S23。M4・#49・#247。実装済み）**: `#agent-sections` の先頭に、接続方式の選択（`chatgpt`〔既定〕/ `chatgpt-codex` / `openai_api_key`。`PUT /agent/connection`。`openai_api_key` への変更だけ確認モーダル `GET /agent/connection/api-key/confirm` の確定が送り、`chatgpt` ↔ `chatgpt-codex` は確認なしで送る）と、ChatGPT のプランのカード（`#chatgpt-card`）・Codex 経由のカード（`#codex-card`）を足す。2 つのカードは別の organism で、それぞれ状態駆動のレンダリングで描き分ける。**`#chatgpt-card`**（`data-chatgpt-state` = `signed_out` / `signing_in` / `connected` / `reauth_required` / `usage_limited`）: `signed_out`・`reauth_required` は「Continue with ChatGPT」（`POST /agent/chatgpt/signin`）、`signing_in` は「中止」、`connected` はアカウント（メール。この画面にだけ出す）・「ChatGPT のプランを使用中」・「使用量を管理」（`POST /agent/chatgpt/open-usage`。開く URL は実装が固定）・モデルの選択（`GET /agent/chatgpt/models`・`PUT /agent/chatgpt`）・「解除」（`GET /agent/chatgpt/signout/confirm` の確認モーダルを経て `DELETE /agent/chatgpt`）、`usage_limited` は「ChatGPT のプランの使用量の上限に達しました」の表示と「使用量を管理」「再開」（`POST /agent/chatgpt/resume`）「API キーに切り替える…」（OpenAI キー登録済みのときだけ。確認モーダルへ）を出す。ワークスペースのポリシー拒否（Problem `policy_denied`。FR-G40）のときは、説明と「Codex 経由で使う」（`PUT /agent/connection` に `connection=chatgpt-codex`。利用者が押したときだけ接続方式を変える）の案内を出す。初回のサインイン後の確認（`POST /agent/chatgpt/welcome/dismiss`）はモーダルで 1 回だけ。**`#codex-card`**（`data-codex-state` = 接続の状態〔公式と同じ 5 つ〕、`data-codex-engine` = エンジンの状態〔`unsupported` / `missing` / `installing` / `installed` / `outdated` / `failed`〕）: `unsupported` は「Windows の amd64 / arm64 だけ」の説明、`missing`・`outdated`・`failed` は「Codex をダウンロード」（`POST /agent/codex/install`）、`installing` は進捗と「中止」（`POST /agent/codex/install/cancel`）、`installed` かつ `signed_out`・`reauth_required` は「Codex でサインイン」（`POST /agent/codex/signin`。公式のボタンとは別）、`signing_in` は「中止」（`POST /agent/codex/signin/cancel`）、`connected` はアカウント（メール・プランの種類。この画面にだけ出す）・モデルの選択（`GET /agent/codex/models`・`PUT /agent/codex`）・「サインアウト」（`GET /agent/codex/signout/confirm` の確認モーダル〔「取得した Codex のエンジンと専用データも削除する」の選択つき〕を経て `DELETE /agent/codex`）、`usage_limited` は「Codex の使用量の上限に達しました」の表示と「再開」（`POST /agent/codex/resume`）「API キーに切り替える…」（OpenAI キー登録済みのときだけ。確認モーダルへ）を出す。カードの下に利用条件（FR-G31。ホスト PC 上で自分のアカウントで使う・再配布しない）を書く。サインインの完了・上限・認可切れ・エンジンの取得の進捗の反映は `GET /poll`（`rev_chatgpt`・`rev_codex`。SSE は使わない。§5.3）で、カードを `outerHTML` で差し替える。トークン・認可コード・認可 URL を HTML・`data-*`・イベントに出さない。API キーへの自動切り替えを行う UI・処理は無い（確認モーダルの確定だけが `openai_api_key` に変える。NFR-S22）。高速パスのカード・スクリーンショット保持枚数には、接続方式が `chatgpt`・`chatgpt-codex` のあいだは効かない旨を表示する。

**更新画面（`/update`。FR-H09、FR-S09。M3・#74）**: サイドバーの「更新」（`navItems`・`view.NavUpdate`）。`pages.Update` / `UpdateBoosted` が `organisms.UpdatePanel`（`#update-panel`）を包む。パネルは現在の版・チャネル・適用方法・最後の確認（未確認なら Mono の外の Regular で「未確認」。#221）・新版（版・公開日時・署名の検証結果のバッジ・リリースノートの要約）と、「今すぐ確認」（`hx-post="/update/check"`。`hx-target="#update-panel"`・`outerHTML`）・「更新する」（署名を検証できた新版があるときだけ。`hx-get="/update/apply/confirm"` で確認モーダルを `#modal-root` に出し、確定が `POST /update/apply`）。リリースノートは外部（GitHub の Release）由来なので、templ の自動エスケープのまま `<pre>`（`whitespace-pre-wrap`）に出す（`data-field="release-notes"`）。署名の検証に失敗した新版は「適用できません」のバッジと理由（`data-update="reject"`）を出し、「更新する」は出さない。確認の失敗は `data-update="error"`、署名鍵の未設定は `data-update="key-unset"`、`dev` ビルドは `data-update="not-updatable"` で、確認・適用のボタンを出さない。適用できない（リース保持中・接続中など）ときの 409 は、`HX-Retarget: #alert-root` のインラインアラートに理由を出す（§5.2 の失敗の経路）。確認モーダル（「更新する」）の確定が失敗しても、アラートが暗幕の背面に隠れないよう、応答はモーダルを閉じる OOB（`organisms.ModalClear`）も添える。`POST /update/check` の通知は、確認の失敗（`LastError`）と署名を確認できない新版が `#alert-root` へのインラインアラート（OOB）、それ以外（新しい版が無い・開発用のビルドの対象外・署名検証済みの新版）は完了のトースト。新版を検出したときのトーストは `Bus` の `toast`（`service.Updater` が出す）が `GET /poll` で届く。

### 5.5 HTMX 拡張の採否

| 拡張 | 採否 | 理由 |
|------|------|------|
| `response-targets` | 採用（両 UI） | エラーの表示先をステータス別に分ける |
| `sse` | **読み込まない**（`GET /events` はサーバーに残す） | Wails の AssetServer がストリームをバッファするため。状態の更新は `GET /poll`（§5.3） |
| `hx-boost` | ホスト GUI のサイドバーのみ | §5.4 |
| `preload` | 不使用 | 不要なリクエストを増やす |
| `loading-states` | 不使用 | `hx-indicator` で足りる |

### 5.6 エラーハンドリング

サーバーが UI を制御する原則はエラーにも適用する。

| 種類 | 扱い |
|------|------|
| バリデーション（422） | フォームを入力値とエラーメッセージ付きで再描画する。クライアント側のバリデーション JS は書かない。表示先は `hx-target-422` |
| ビジネスエラー（403 / 404 / 409 など。API 仕様 §2 の `code`） | エラーのフラグメント（インラインアラート `atoms.Alert`）を同じステータスで返す（`data-error-code="<code>"` を付ける）。メインの領域は現状維持にして、`HX-Retarget: #alert-root` / `HX-Reswap: innerHTML` でアラートの置き場（`#alert-root`。前のアラートは置き換わる）へ回す。トーストはエラー・検証・確認・破壊的操作には使わず、「保存しました」などの完了の短い通知だけに使う（O3）。確認モーダル（`#modal-root`。`--z-modal` は `--z-toast` より下で、暗幕がアラートの置き場を覆う）の確定が失敗したときは、アラートが暗幕の背面に隠れ、モーダルも開いたままになるので、確定（GET 以外）の失敗の応答にもモーダルを閉じる OOB（`organisms.ModalClear`）を添える（ハンドラの `failMessage`・ミドルウェアの拒否のフラグメント）。GET（確認モーダルの取得、`remo:lease-changed` の `GET /viewer/lease`）の失敗には添えない: 取得の失敗では `#modal-root` が空で閉じる意味がなく、開いている強制剥奪のモーダルを巻き込んで閉じてしまうため（承認ダイアログのウィンドウには `#modal-root` が無く、添えても無害）。アラートが差し込まれたら `app.ts` が `#alert-root` を表示領域に寄せる（`scrollIntoView({ block: "nearest" })`。縦に長い画面の下のほうで失敗しても見える。`prefers-reduced-motion` ではスクロールを滑らせない）。`app.ts` が出すエラーのアラート（`showErrorAlert`）は、同じ文言のアラートがすでに表示中（退出中の `data-leaving` を除く）なら置き換えず、寄せもしない（ちらつきと再読み上げの防止）。`clearWithFade` は、フェードアウト中に差し込まれた新しい子（`data-leaving` の付いていないもの）を取り除かずに残す |
| ページ遷移（`hx-boost`）が返した 4xx / 5xx | htmx は既定で 4xx / 5xx を差し替えないため、`hx-boost` のリンクには `hx-target-error="#main"` を付け、エラーページを `#main` に出す（`body` には付けない。アクションの失敗は `HX-Retarget` でアラートの置き場（`#alert-root`）へ回す） |
| 未登録デバイス（403 `device_not_registered`） | 接続要求の待機ページ（フルページ。FR-W02） |
| 認証・認可の失敗など、ミドルウェアが拒否したもの | ページルートはエラーページ、アクションルートはエラーのフラグメント（`HX-Retarget: #alert-root` を付ける） |
| ネットワーク障害・想定外の 5xx | クライアント側で唯一処理する。`htmx:responseError` / `htmx:sendError` のグローバルリスナーで、ページに置いた雛形（`#alert-template`。`atoms.Alert` と同じ見た目）から汎用のインラインアラートを `#alert-root` に出す |

```html
<form hx-post="/clients/01J.../tokens"
      hx-target="#token-list"
      hx-target-422="#token-form-errors"
      hx-target-5*="#global-error">
```

- `/api/v1` のエラーは problem+json（HTML にしない）。Lit のビューアは `/api/v1` を呼ばないので HTML のエラーは受けない

## 6. Lit Web Components

### 6.1 使用基準と共通ライブラリ

**Web Component を作る基準**: リアルタイム編集、複雑なドラッグ＆ドロップ、Canvas / WebGL の描画、WebSocket によるリアルタイム同期のいずれか。HTMX で足りるもの（フォーム、一覧の更新、モーダル、承認ダイアログのカウントダウンなど）には使わない。

本プロジェクトで基準に該当するのは **ライブ画面ビューア**（Canvas 描画、WebSocket のバイナリフレーム、マウス・キーの捕捉）と、**ライブ操作の声のカード `<remo-live-voice>`**（#313。マイクの取り込み・AudioWorklet・音声のチャンクの連続送信と文字起こしのポーリングは、ブラウザの API でしか書けず、HTMX の枠に収まらない。§6.5）の 2 つ。承認ダイアログの 60 秒のカウントダウンは、サーバーが残り時間を描画した HTMX（`hx-trigger="every 1s"` での再取得）または CSS で作り、Lit にはしない。

| ライブラリ | 状態 | 内容 |
|-----------|------|------|
| `lib/ws.ts` | 初版で作る | WebSocket のラッパー（§6.4）。Lit は必ずこれ経由で WebSocket を使い、`new WebSocket()` を直接呼ばない |
| `lib/logger.ts` | 初版で作る | レベル付きのコンソールロガー。本番はエラーと警告のみ |
| `lib/api.ts` | **初版では作らない**（ユーザー承認済み） | Lit から HTTP を呼ぶ箇所が無い（画面の更新は WebSocket と HTMX）。必要になった時点で追加する。追加する場合は、`X-Puppet-Remo` と `X-Viewer-Id` を付与し、problem+json を `ApiError` に変換し、Lit は必ずここを経由する（直接 `fetch()` を使わない） |

画面座標・キーの変換（`remo-screen-viewer` 内の入力処理）は、コンポーネントと同じディレクトリに置く（共通ライブラリには出さない）。

**命名**: カスタム要素の接頭辞は `remo`（`<remo-screen-viewer>`・`<remo-live-voice>`）。

### 6.2 `<remo-screen-viewer>`

ホスト画面をライブ表示し、操作権を持つときにマウス・キーボード入力を送る。

**属性（サーバーが注入する。クライアントは URL をハードコードしない）**

| 属性 | 型 | 内容 |
|------|----|------|
| `ws-url` | string | `ws://<host>:<port>/ws/screen?viewer_id=<ULID>`。サーバーが描画時に埋め込む |
| `readonly` | boolean | 描画時にサーバーが判定した操作権の有無（持たなければ付与する）。**初期描画のヒントにすぎず、入力の可否は決めない**（下の「入力」。HTMX はコンポーネントを swap しないので、取得・解放・剥奪で更新されない） |
| `monitor` / `quality` / `fps` | number | **初期値**。接続後はサーバーの `config` メッセージが正で、HTMX のツールバー（Lit の外）からの変更はサーバー経由で反映される |

```go
// Templ（remote/pages/viewer）
<main id="viewer-root" hx-headers={ templ.JSONString(map[string]string{"X-Viewer-Id": v.ViewerID}) }>
    @organisms.ViewerToolbar(v.Toolbar)   // Lit の外。モニター・品質・FPS・クリップボード・ショートカット
    @organisms.LeasePanel(v.Lease)        // Lit の外
    <remo-screen-viewer
        ws-url={ v.WSURL }
        readonly?={ !v.Lease.Mine }
        monitor={ strconv.Itoa(v.Monitor) }
        quality={ strconv.Itoa(v.Quality) }
        fps={ strconv.Itoa(v.FPS) }>
    </remo-screen-viewer>
</main>
```

**イベント（`bubbles: true, composed: true`）**

| イベント | `detail` | 用途 |
|---------|---------|------|
| `remo:lease-changed` | WebSocket の `lease` メッセージの内容 | HTMX がリースパネルを再取得する（`hx-trigger`） |
| `remo:reselect` | なし | 停止バナーの「別のウィンドウを選ぶ」。ページ側（HTMX。`WindowReselectTrigger`）が `POST /viewer/target/release` でスコープ付きのリースを解放し、一覧を出す（#157） |
| `remo:error` | `{ code, message, reason? }` | 入力の拒否（`lease_required` / `input_blocked` など）。ページ側のハンドラ（`app.ts`）がインラインアラート（`#alert-root`）を出す。`message` はサーバーのドメインエラー文（英語。WebSocket の契約は変えない）なので、アラートの文言は `code` から日本語にする（`lease_required` / `lease_held_by_other` / `lease_revoked` / `invalid_argument` / `kill_switch_active` / `input_paused` / `desktop_unavailable` / `input_blocked` / `internal`。文言は HTMX のアクション失敗の `failureMessages` と同じ）。表に無い `code`（`invalid_coordinates` など）はサーバーの `message` を出す |

**状態とライフサイクル**

```mermaid
stateDiagram-v2
    [*] --> connecting: connectedCallback
    connecting --> open: ready 受信 + キーフレーム
    open --> reconnecting: 切断（1006 など）
    reconnecting --> open: 再接続に成功
    reconnecting --> failed: 10 回失敗
    open --> failed: 4400 / 4401 / 4429 / 4510
    open --> killswitch: 4503 または killswitch メッセージ
    open --> [*]: disconnectedCallback
    failed --> [*]
    killswitch --> [*]
```

- `connectedCallback` で `lib/ws.ts` に接続し、`disconnectedCallback` で接続・タイマー・キー押下状態を破棄する
- `connecting` / `reconnecting` / `failed` / `killswitch` の表示は、Shadow DOM 内にコンポーネント自身が描画する（HTMX は Lit の領域を swap しない）。`failed`（4401 / 4510 / 再試行の上限）と `killswitch` では、ページの再読み込みを促す文言を出す
- **再接続時はリースが失われる**（サーバーは WebSocket の切断で `web` のリースを解放する。API 仕様 §4.1）。再接続後の `ready` に現在のリース状態が入っているので、コンポーネントはそれを反映し、`remo:lease-changed` を発火して HTMX にパネルを再取得させる

**描画**

- `ready` / `config` の `width` / `height` で `canvas` のサイズを決める（ストリームの座標空間 = モニターの物理ピクセル）。CSS で表示サイズに縮小する
- バイナリフレーム（API 仕様 §5.4）を受信したら、各タイルの JPEG を `createImageBitmap` で復号し、`(x, y)` に描画する。連番（`seq`）が古い差分フレームは捨てる。キーフレーム（bit0）は全面を置き換え、連番によらず採用して連番を引き継ぐ（モニター・品質・FPS の変更でサーバーは連番を 1 から数え直すため）。復号中に新しいフレームが来ても、描画は連番の順に行う
- `width` / `height` が変わったら `canvas` を作り直し、次のキーフレームまで描画を保留する
- 閲覧のみ（非保持）でも描画は行う

**入力（操作権を持つときだけ）**

「入力が有効」とは、最後に受信した `lease`（`ready` の `lease` を含む）が `state: "held"` かつ `mine: true` であること（`pending_approval` は承認待ちの本人（`mine: true`）でも閲覧のみ。M3）。`mine: false`（他者の保持・空き・剥奪）では閲覧のみで、`mine` が `false` になった時点で押下中のキー・ボタンを送らずに捨てる（サーバーが解放する）。`readonly` 属性は描画時のサーバー判定を表す初期のヒントで、入力の可否には使わない（HTMX はコンポーネントを swap しないため、取得・解放・剥奪の後も属性は描画時のままで、これに頼ると操作権を取得しても入力が送られない）。サーバー側でも入力は常に検査される（リース・InputGuard）。

| 入力 | 送るメッセージ（API 仕様 §5.3） | 備考 |
|------|------------------------------|------|
| マウス移動 | `input.mouse` `move` | 座標は `canvas` の表示座標からストリームの物理座標へ変換（`round((clientX − rect.left) × canvas.width ÷ rect.width)`）。1 アニメーションフレームにつき最大 1 回に間引く |
| ボタン・ホイール | `input.mouse` `down` / `up` / `wheel` | `contextmenu` を抑止する。**`wheel` の `dx` / `dy` の単位は「ノッチ」**（数値。小数可。MCP `scroll.amount` と同じ単位）。ブラウザの `WheelEvent` を `deltaMode` に応じて換算する: `DOM_DELTA_PIXEL` は `delta ÷ 100`、`DOM_DELTA_LINE` は `delta ÷ 3`、`DOM_DELTA_PAGE` は `delta × 10`。符号は API 仕様の `scroll` の方向の規約に従う（`dy > 0` = 下。`WheelEvent.deltaY` と同じ）。サーバーが `ノッチ × 120`（Win32 の `WHEEL_DELTA`）を丸めて OS へ渡し、丸めの余りは次回へ繰り越す。Win32 側の符号の向きもサーバーが吸収する |
| キー | `input.key` `down` / `up`（`code`、`key`、`modifiers`） | キャンバスにフォーカスがあるときだけ捕捉し、`preventDefault` する。ブラウザが先取りするショートカットは送れない（専用メニュー。FR-W06）。フォーカスを失ったら押下中のキーすべてに `up` を送る |
| IME 確定 | `input.text` | `compositionend` の文字列を Unicode で送る。`canvas` は IME を受けないため、Shadow DOM 内の見えない `<textarea>`（`tabindex="-1"`。`css` で不可視にする）が IME とキー入力を受ける。`canvas` の `mousedown` でこの要素にフォーカスを移し（「`canvas` にフォーカスがある」とは、この要素にフォーカスがあること）、`keydown` / `keyup` / `compositionend` / `blur` はこの要素で受ける。IME の処理中のキー（`isComposing`・`keyCode` 229）は `input.key` で送らない |

#### 対象ウィンドウ（#157。FR-W10〜W14。**実機未確認** — 成立性ゲート待ち。docs/operations/smoke-windows.md §3.10）

ウィンドウ 1 枚（T）と関連するダイアログ・メニューだけを表示・操作する。サーバーの規則（FR-L09〜L14）が正で、ブラウザはその状態を表示し、停止中は入力を送らないだけ（ブラウザの検査をセキュリティの根拠にしない）。偽 platform の試験で動かしたもので、**実機の成立性ゲート（S1〜S3）を確かめたことにはならない**。

- **ウィンドウの一覧（Lit の外。HTMX）**: `organisms/window_picker.templ` の `WindowPicker`（`#window-picker`）が `GET /viewer/windows` を 3 秒ごと・更新ボタン・`remo:lease-changed` で再取得する（状態駆動・JSON は返さない）。選べない行（昇格・最小化・検証前の種類）は灰色で「選ぶ」ボタンを描画しない。「選ぶ」は `POST /viewer/target`（`window_id`・`pid`・`process_start`）。
- **配信の源は、リースに従う**: ビューアの WebSocket が、保持者としてスコープ付きのリースを得たこと（承認待ちからの許可も同じ経路）を `lease` の変化で検知すると、サーバーが源をグループ（合成画像）へ切り替えて T を前面にする（`config`・`source: "group"`）。リースを失う・解放すると、モニター源に戻る（`target` は `none`）。**表示の切り替え**: スコープ付きのリースがあるあいだ、`<remo-screen-viewer>` に「モニター表示」「ウィンドウ表示（選択中の対象に戻る）」のボタンを出し（`[data-source-bar]`）、WebSocket の `config` の `source`（`monitor` / `group`）を送る。モニター表示でもスコープ付きのリースは保たれる（D1: 画面全体の閲覧の権限は残る。モニターが 1 台のホストでも切り替えられる）。「ウィンドウ表示」は、このビューアが今もそのスコープ付きのリースを保持しているときだけサーバーが受ける（そうでなければ `error`）。モニターの変更（ツールバーのモニター選択）でもモニター源に戻る。
- **座標**: グループ源の `canvas` は合成画像の大きさで、**送る座標は合成画像内の座標**（変換式はモニター源と同じ。`origin` はサーバーが足して物理座標にする）。メニュー・ダイアログの開閉で画像の大きさが変わると、`config` で `canvas` を作り直し、座標の変換は新しい大きさに追従する。グループ源の `canvas` は等倍で表示する（`data-group`。幅を超えるときだけ縮める）。**入力は座標を読んだ画像に結びつける**: グループ源のマウス入力（`input.mouse`）に、今 `canvas` に出している画像の原点・大きさ（`ox`・`oy`・`w`・`h`）を添え、サーバーが今の画像と違えば古い座標として拒否する（`stale_frame`。停止にはしない）。グループ源の大きさ・原点の変更は、`config` を受けても `canvas` を作り直さず、次のキーフレームで作り直す（作り直しの内容消去によるちらつきを避ける）。最初の画像が来るまでは座標を送らない。**ホバーの `move` は送らない**（押下中のドラッグだけ送る。対象の外の座標の `move` は停止の理由になるため。`down` / `up` は座標を持つ）。クリックと同じフレームに持ち越した `move` は、`down` / `up` の前に捨てる（閉じたメニューの座標の移動が、対象の外の座標として届いて停止になるのを避ける）。
- **`target` メッセージと状態バナー**: Shadow DOM 内の `[data-target-banner]`。`halted` は理由コードごとの文言（`related_unverifiable` / `related_cross_process` / `unrelated_same_process` / `target_not_foreground` / `target_obscured` / `capture_unavailable` / `capture_member_unavailable` / `target_closed` など）と「再開」「別のウィンドウを選ぶ」（`reselect: true` では「再開」なし）、`capture_partial` は停止ではなく通知（ボタンなし）。**停止の理由に当たる `input_blocked` のトーストは重ねない**（バナーが示す）。撮れないとき（`capture_*`）は、グループ源のあいだ、画像の上に「対象を表示できません。画面全体の表示には切り替えません。停止は、原因を取り除いて「再開」を押すまで続きます。」の覆いを出す（バナーは覆いの上で押せる。停止は再開まで続くので、画像が撮れる状態に戻っても覆いは再開まで出す）。
- **状態バナーの形（#200。ガイド S1）**: `.banner.halted` / `.banner.notice` は枠 1px と状態色の地を持つ面なので、`atoms.Alert` / `Notice` と同じ角丸 `--r-card`（16px。#295）・padding 12 × 16（`--s-3` `--s-4`）。バナーと `.sourcebar` の小ボタンは `atoms.Button`（Small）と同じピル `--r-full`（#295）。Shadow DOM の `css` から `:root` のトークンを `var()` で参照する。
- **状態バナーのアイコン（#206。ガイド C4）**: バナーは文言の前に状態のアイコンを置く（停止 `halted` = `xmark-circle`・`--danger`、通知 `notice` = `warning-triangle`・`--warning`。`aria-hidden="true"` で、文言は変えない）。接続状態のオーバーレイ（`failed`・`killswitch`）と同じ Iconoir の SVG を `remo-screen-viewer.ts` の `xmarkCircleIcon` / `warningTriangleIcon` 1 か所に持って共用する。アイコンと文言は `.message` で 1 かたまりにして折り返す。
- **ビューア内の局所の積み順（#207。ガイド O4）**: `.sourcebar` と `.banner` は、覆い（`.overlay`。`position: absolute`・`z-index: auto`）より手前に出してボタンを押せるようにするため `z-index: var(--z-dropdown)`（`--z-base` の 0 は `auto` と並び覆いの後ろになる。数値の直書きはしない）。ガイドに局所の積み順の規定は無い。
- **`halted` の間の入力**: 「入力が有効」を `lease` が `held` かつ `mine` **かつ `target` が `halted` でない**ことにし、押下中のキー・ボタンの `up` も含めて何も送らない（サーバーが解放する）。Esc も送らない。「再開」だけが `target.resume` を送る。**自動では再開しない**（原因を取り除いたあとに利用者が押す）。
- **スコープ中の操作 UI（Templ。サーバー側の規則の表示）**: 送信メニューの Alt+Tab・Win+D は `disabled`、クリップボードは書き込みだけ（取得ボタンを描画しない。HTTP の `POST /viewer/clipboard/fetch` の直接の要求と `Control` の読み取りはサーバーが `clipboard_out_of_scope` で拒否する。WebSocket の `clipboard.read` は拒否専用の型で、スコープ付きリースの保持者には `clipboard_out_of_scope` の `error` を返し〔接続は維持。platform は呼ばない〕、保持者でないセッションと他の未知の `type` は閉じコード 4400）。

### 6.3 Shadow DOM とスタイル

- Lit 側は Shadow DOM 内の `css` テンプレートリテラルで書き、外部の CSS の影響を受けない。`css` は constructable stylesheets（`adoptedStyleSheets`）として適用されるため、CSP の `style-src 'self'` のままで動く（`unsafe-inline` 不要。§7.1）
- Templ 側は Tailwind のユーティリティクラス（外部ファイルの `dist/css/app.css`）
- ライト／ダークは CSS カスタム変数で切り替える（`:root` がライト、`[data-theme="dark"]` がダーク。`<html data-theme="light|dark">` で明示でき、指定が無ければ `prefers-color-scheme` に従う。§8.4）。Lit の `css` もハードコードの色を使わず `var(--ink)` などを参照する（カスタムプロパティは Shadow DOM へ継承される）

### 6.4 `lib/ws.ts`

| 項目 | 仕様 |
|------|------|
| サブプロトコル | `puppet-remo.v1` |
| `binaryType` | `arraybuffer` |
| 受信 | テキストフレームは JSON をパースして `{ kind: "text", message }`、バイナリは `{ kind: "binary", data: ArrayBuffer }` として渡す |
| 送信 | `send(obj)`（JSON）。64 KiB を超えるメッセージは送らずエラーにする（NFR-S09） |
| 再接続 | 指数バックオフ（500 ms から、上限 15 s）で最大 10 回。**再接続しない閉じコード**: 4400 / 4401 / 4429 / 4503 / 4510。再接続した後は `onOpen` が再度呼ばれる。試行の数は、接続のたびにサーバーから 1 つでもメッセージを受け取ったら 0 に戻る（接続して直ぐ閉じる繰り返しは数え続けて、上限で止まる） |
| コールバック | `onOpen`、`onMessage`、`onClose(code)`、`onGiveUp` |

### 6.5 `<remo-live-voice>`（ライブ操作の声。#313。FR-LV08〜LV11）

**ホスト GUI の `/live` だけ**に置く（リモートの Web UI には置かない。声のルートがリモートルーターに無いため。FR-LV08）。サーバーが描く声のカード（`organisms`。同意のチェック・使えない理由・方式の選択・開始 / 停止のボタン）の中の 1 要素として、HTMX の外側に置く（`<remo-screen-viewer>` と同じ。HTMX のスワップで中身を壊さない）。声が使えない状態（同意なし・API キー未登録・キルスイッチなど）のときは、サーバーが理由を描く（状態駆動レンダリング。理由のコードは API 仕様 §7.7）。

| 項目 | 内容 |
|------|------|
| 属性 | `mode`（`act` / `guide`。ページの方式の選択から。この声から始めるタスクの方式） |
| 開始 | ボタンのクリック（ユーザー操作の内）で、`POST /live/voice`（フォーム `mode`）を呼び、`{"id"}` を得る。続けて `getUserMedia` でマイクを取る（許可のプロンプトは WebView2 の仕組み。実機で未確認）。失敗の理由（`unsupported`〔API が無い〕/ `denied` / `no_device` / `unavailable`）は、サーバーのセッションを `DELETE` で閉じたうえで、短い文言で出す |
| 取り込み（`capture.ts`・`audio.ts`・`pcm-worklet.ts`） | 24 kHz の `AudioContext`（作れなければ既定の周波数）と AudioWorklet（同一オリジンの外部ファイル `/static/js/live-voice-worklet.js`。`blob:`・インラインは使わない。CSP の `script-src 'self'` に収まる）で音を取り、**16 bit PCM・24 kHz・モノラル・リトルエンディアン**にする（周波数が違うときは線形補間。ブロックの境目をまたいで状態を持ち越す）。約 100 ms ごとのチャンクにする |
| 送信 | 各チャンクを `POST /live/voice/:id/audio`（`Content-Type: application/octet-stream`。1 回 1 MiB まで。204）で**同じオリジン**へ送る。**OpenAI へ直接は通信しない**（`connect-src 'self'` のまま。NFR-S19。アプリが OpenAI の Realtime へ中継する。FR-LV09） |
| 表示 | `GET /live/voice/:id` を約 300 ms ごとにポーリングし（`seq` が変わったときだけ描き直す。`closed` の応答は常に処理する）、話している途中の文字（`partial`）・確定した発話（`heard`）・状態（`listening` / `speaking` / `closed`）・失敗の理由（`error_message`）を出す。`task_id` が入ったらライブ操作のパネル（`/live/panel` の HTMX のポーリング）が実行の様子を出す。声で始めたタスクの様子の表示は、HTMX の側が担う |
| 失敗・終了 | 音声の送信がサーバーに断られた（404・409・503 など）ときは、失敗にする前に `GET /live/voice/:id` を**1 回だけ**取る。セッションが `closed` なら、そのサーバーが返した理由（`error_message`）を出す（送信の失敗の文より、サーバーが閉じた本当の理由が勝つ）。閉じていなければ、送信の失敗の文（problem+json の `detail`）を出して失敗にする。状態の取得（300 ms ごと）が 404 のときは、サーバーが閉じたセッションとして、固定の文「声の入力は終わっています。もう一度押してください。」で idle に戻る（未知のコードは見せない）。取得が 5 回続けて取れないときは失敗にする |
| `DELETE` を呼ぶとき | 次の場合だけ `DELETE /live/voice/:id` を呼ぶ: ① 停止ボタン（明示の停止。マイクを止め、送り終えてから）② 要素がページから外れたとき（`disconnectedCallback`。ページの遷移・同意の取り消しによるカードの差し替え）③ **`pagehide`（ウィンドウの再読み込み・閉じる）。非同期の後始末を待てないため、`keepalive: true` の `fetch` で送る（同一オリジン・CSP の `connect-src 'self'` の内）。マイクはページと一緒に止まる** ④ 音声の送信・状態の取得に失敗して続けられなくなったとき（始めている間に止められたとき・マイクを開けなかったときの後始末を含む）。サーバーが閉じたと分かったとき（`state = closed`・404）は呼ばない。いずれも**実行中のタスクは止めない**（止めるのは停止ボタン・停止の言葉・キルスイッチ。FR-LV06）。ブラウザが落ちるなど `DELETE` が届かないときは、サーバーが 5 分の無音（`idle_timeout`）で閉じる |
| 秘密 | 音声と文字起こしは、コンポーネントの中のメモリだけで持ち、`localStorage`・`console` に出さない。API キーはページに存在しない（ホストのプロセスの中だけ。NFR-S24） |

- `fetch` は同じオリジンだけで、このコンポーネントの中に閉じる（呼び出し元がこの 1 つだけのため、共通の `lib/api.ts` は作らない。§6.1）。エラーは problem+json の `detail`（利用者向けの固定文）だけを読む（`code`・`reason` は読まない。理由ごとの文はサーバーが `detail` に入れる）。ホスト GUI のルーターは `X-Puppet-Remo` を要しない（API 仕様 §7 の冒頭）
- ライブ操作のページの読み込みは、`layout` の `app.js` とは別のモジュール `live-voice.js`（`<remo-live-voice>` の定義）。声のカードが無いページでは何も起きない
- 実機（Wails の WebView2）でのマイクの使用・許可・AudioWorklet の読み込みは未確認（§11）

## 7. セキュリティとスタイル

- Cookie と認証トークンを JS から扱わない。識別はサーバーが WhoIs で行う（§2）
- `X-Puppet-Remo` と `X-Viewer-Id` は `hx-headers` が付与する。JS が組み立てない
- トークンの平文は、トークン発行のレスポンスのフラグメントに**一度だけ**表示する（`Cache-Control: no-store`。API 仕様 §7.2）。`<input readonly>` に全選択して出す。**コピーボタン**は `app.ts` がイベント委譲（`data-copy-target` 属性を持つボタンのクリック）で処理し、**ユーザーのクリック内で `navigator.clipboard.writeText` を呼ぶ**。使えない（未定義・拒否）ときは、入力欄を全選択したまま「Ctrl+C でコピーしてください」の文言を表示するフォールバックにする。**トークンを含むフラグメントのルートの要素には `hx-history="false"`** を付ける。htmx は、文書内にこの属性があるあいだ、そのページの履歴スナップショット（`sessionStorage`）を保存しない（htmx 2.0.11 の `saveCurrentPageToHistory`）ので、平文が残らず、戻る操作で再表示されない。WebView2 は `*.localhost` を安全なコンテキストとして扱うため前者が動く想定。実機での確認は §11
- `Origin` が同一のオリジンでない状態変更は拒否される（ミドルウェア。NFR-S02）。フロントエンドは Origin を偽装できない前提で、何もしない
- Templ は既定で出力を HTML エスケープする。`templ.Raw` と `templ.JSONString` 以外の生 HTML の埋め込みは禁止する
- ライブ画面の表示は、サーバーがキャプチャから除外した自ウィンドウを含まない（承認ダイアログ・オーバーレイはビューアに写らない。NFR-S06）
- **ブラウザの権限（`Permissions-Policy`。NFR-S24）**: ミドルウェアが全応答に付ける。ホスト GUI は `microphone=(self)`（声の `<remo-live-voice>` のため）、リモートは `microphone=(), camera=(), geolocation=()`。`/live/voice*` は GUI ルーターだけにあり、リモートルーターには作らない（404）。リモートの `/live` は声が使えない理由（`data-voice-reason="host_only"`）をサーバーで描く。tailnet の HTTP のページは非セキュアコンテキストで `getUserMedia` が使えないため、声の入口を作らない（FR-LV08。https 化は #314）

### 7.1 Content Security Policy（NFR-S19）

共有テンプレートを使う両ルーターの HTML に、**ミドルウェア `csp`** が次のヘッダーを付ける（`<meta>` タグでは付けない。`frame-ancestors` が meta では効かないため）。主な理由は、API キーの入力画面を持つホスト GUI の XSS 対策。

```
Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'
```

- ライブ操作の声（#313）でも CSP は変えない: AudioWorklet のモジュールは同じオリジンの外部ファイル（`/static/js/live-voice-worklet.js`。`script-src 'self'`）、音声は同じオリジンの `fetch`（`connect-src 'self'`）で送る。`worker-src` は指定せず、`default-src 'self'` に従う（`AudioWorklet.addModule` は `script-src` に従う。実機の WebView2 での確認は §11）
- **配置**: GUI ルーター・リモートルーターの両方で、ミドルウェア連鎖の**最初**に置く（`hostcheck` などが返すエラーページ、キルスイッチの 503 ページにも付くようにする）。HTML 以外（JSON、静的ファイル）に付いても害は無いため、HTML かどうかの判定はしない
- `img-src ... data: blob:` はビューアの `canvas`（`createImageBitmap`）と小さなアイコンのため。`connect-src 'self'` は同一オリジンの `fetch`（HTMX・ポーリング）・WebSocket（`ws:`）を許可する
- **待機ページ（`layout.RemoteNotice`。`Pending`・`Denied`・`Expired`・`RemoteError` の 4 種）だけが例外**。未登録デバイスには `/static/*` が 403 でスタイルを配信できないため、このページだけが最小のスタイルを**インラインの `<style>` 1 つ**（`layout.NoticeStyle`。固定の CSS）で持つ。CSP は `'unsafe-inline'` ではなく、その文字列の **SHA-256 ハッシュ**を `style-src` に置く: 待機ページを書くとき（ミドルウェアの拒否・ハンドラのエラーページ）に、応答のヘッダーを `middleware.NoticeCSPValue`（上の値との違いは `style-src` が `'self'` の代わりに `'sha256-…'` になる 1 か所だけ）に置き換える（`middleware.SetNoticeCSP`）。nonce にしないのは、CSS が固定でリクエストごとの生成が要らないため。ホスト GUI・ビューアなど他のページと、`<style>`・`style=` を禁止する規約（下の表）は変えない。待機ページは `/static` を参照しない（未登録デバイスからの `/static` へのアクセスを増やさない）。HTML の `<style>` と CSP ヘッダーのハッシュの整合は `webtest.AssertNoticeCSPCompliantHTML` が検査する

**規約（CSP の帰結）**

| 項目 | ルール |
|------|-------|
| スクリプト | インラインの `<script>` を書かない。すべて `dist/js/` の外部ファイル。Templ の `script` コンポーネント・`templ.JSFuncCall` など、インライン JS を出力する機能は使わない |
| スタイル | `<style>` 要素と `style=` 属性を書かない。Tailwind のクラスで表現する。Templ の `css` コンポーネント（`<style>` を出力する）は使わない。動的な値（進捗など）はクラスの切り替えか `data-*` 属性で表す。Lit は CSSOM（`element.style.x = …`）を使ってよい（`setAttribute("style", …)` は不可） |
| イベント属性 | `onclick=` など `on*` 属性を書かない。イベントは外部の JS（`app.ts`、Lit）で付ける |
| htmx の設定 | `static/src/app/htmx-config.ts` が `htmx.config.allowEval = false` と `htmx.config.includeIndicatorStyles = false` を設定する。`<meta name="htmx-config">` は使わない。`includeIndicatorStyles` を無効にするのは、htmx が既定でインラインの `<style>` を挿入するため。`.htmx-indicator` の表示切り替え（`opacity` 0 → 1）は `app.css` に Tailwind で定義する |
| htmx の属性 | `hx-on:*` と、`hx-vals` / `hx-headers` の `js:` 接頭辞を使わない。`hx-trigger` のイベントフィルター（`click[ctrlKey]` のような `[...]`）も eval が必要なため使わない。`hx-headers` の JSON 文字列（`{"X-Puppet-Remo":"1"}`）は**データ**であり使ってよい（`templ.JSONString` で出力する） |
| 読み込み順 | `layout` は `htmx.min.js` → `htmx-config.js`（classic スクリプト）→ 拡張 → `app.js`（`type="module"`）の順で読み込む。設定は htmx の初期化（`DOMContentLoaded`）より前に適用される必要がある |
| スワップされる HTML | フラグメントにも上記が適用される。ハンドラのテスト（§9）が、描画した HTML にインラインのスクリプト・スタイル・`on*` 属性が無いことを検査する |

- E2E（§9）は、すべてのページで `securitypolicyviolation` イベントと CSP のコンソールエラーを失敗として扱う。これにより htmx のバージョン更新時の回帰（インラインのスタイル・スクリプトの再混入）を検出する
- Wails の WebView 固有の確認（オリジン、Wails がインラインのスクリプトを注入しないか）は実機で行う（§11）

## 8. ビルド

### 8.1 パイプライン

```mermaid
graph LR
    T[".templ"] -- "templ generate" --> G["_templ.go"]
    TS["src/**/*.ts<br/>(components, app, htmx-config)"] -- "esbuild" --> JS["dist/js/*.js"]
    CSS["src/css/app.css"] -- "Tailwind CLI" --> C["dist/css/app.css"]
    F["@fontsource-variable/*"] -- "copy-fonts" --> C
    H["htmx.org / htmx-ext-*"] -- "copy" --> JS
    G --> BIN["Go ビルド"]
    JS --> E["go:embed (production)"]
    C --> E
    E --> BIN
    BIN -- "wails3 package" --> NSIS["NSIS インストーラ"]
```

- esbuild: エントリーポイントは各 Web Component（`screen-viewer`、`live-voice`〔`<remo-live-voice>`。#313〕）と `src/app/` の 2 ファイル、AudioWorklet のプロセッサ（`live-voice/pcm-worklet.ts` → `dist/js/live-voice-worklet.js`。`AudioWorkletGlobalScope` で動くため、ほかのバンドルと別の自己完結の出力）。出力形式は下記。本番は minify、開発は sourcemap
- Tailwind CLI: `src/css/app.css` → `dist/css/app.css`（minify）。Templ のファイルをコンテンツとして走査する。デザインガイドのトークンはここで定義する（§8.4）
- フォント: `scripts/copy-fonts.mjs` が `@fontsource-variable/*` の woff2 を `dist/fonts/` に置き（Noto Sans JP の日本語の断片は JIS X 0208 の字だけにサブセット化して書き出す。§8.5）、`src/css/fonts.generated.css`（`app.css` が `@import` する）を生成する（Tailwind より前に実行する）
- HTMX: `htmx.min.js`、`response-targets`、`sse` を `dist/js/` にコピーする（HTMX の拡張は別パッケージ）。**版の固定の手順**: 実装の着手時に `bun add htmx.org@2 htmx-ext-response-targets@2 htmx-ext-sse@2` で最新の 2.x を入れ、`bun.lock` をコミットして固定する。以降の更新は意図的に行い、E2E の CSP 違反の検査（§7.1）を通す
- esbuild の出力形式: `htmx-config.ts` は IIFE（classic スクリプト。htmx の直後に同期で読み込む）、`app.ts` と Web Component は ES モジュール。Templ の `<script>` タグは外部ファイルの参照のみ（§7.1）で、モジュールには `type="module"` を付ける
- 成果物は両ルーターが同じ `dist/` から配信する。`Cache-Control: no-cache` + `ETag`（ビルド ID。§2）

### 8.2 ビルドスクリプト（`static/package.json`）

```json
{
  "scripts": {
    "build": "bun run clean && bun run build:fonts && bun run build:css && bun run build:js && bun run copy:htmx && bun run copy:brand",
    "clean": "bun scripts/clean.mjs",
    "build:fonts": "bun scripts/copy-fonts.mjs",
    "build:js": "bun esbuild.config.mjs",
    "build:css": "bun --bun tailwindcss -i src/css/app.css -o dist/css/app.css --minify",
    "copy:htmx": "bun scripts/copy-htmx.mjs",
    "copy:brand": "bun scripts/copy-brand.mjs",
    "test": "bun --bun web-test-runner",
    "e2e": "bun --bun playwright test",
    "dev": "bun --bun concurrently \"bun run dev:css\" \"bun run dev:js\"",
    "dev:css": "bun run build:fonts && bun run copy:brand && bun --bun tailwindcss -i src/css/app.css -o dist/css/app.css --watch",
    "dev:js": "bun esbuild.config.mjs --watch"
  }
}
```

`test` の対象（`src/**/*.test.ts`）と `--node-resolve` 相当の設定は、スクリプトの引数ではなく `web-test-runner.config.mjs` の `files` / `nodeResolve` が持つ。`e2e` は Playwright のテスト（`bun --bun playwright test`）を実行する。

`esbuild.config.mjs` は `--watch` のとき、ウォッチに加えて esbuild の `serve`（`servedir: "dist"`）を、環境変数 `WAILS_VITE_PORT`（`wails3 dev` が設定。既定 9245）のポートで開始する。環境変数の展開が OS のシェルに依存しないよう、ポートはシェルではなく `esbuild.config.mjs`（`process.env`）が読む。

### 8.3 開発ワークフロー（Wails 流）

`wails3 dev` が Taskfile の `dev` タスクを実行する。Go の変更の検知・再ビルド・再起動は Wails が行うため、`air` は使わない。

| プロセス | ツール | 役割 |
|---------|-------|------|
| アプリ（Go） | `wails3 dev` | `.go` の変更で再ビルド・再起動。ホスト GUI は WebView で確認 |
| Templ 生成 | `templ generate --watch` | `.templ` の変更で `_templ.go` を再生成（Wails がそれを検知して再ビルド） |
| フロントエンド | Taskfile の `frontend:dev`（`bun run dev` = esbuild のウォッチ + `serve`、Tailwind のウォッチ） | `static/dist/` を更新し、**`WAILS_VITE_PORT` で待ち受ける**（下記） |

- 開発ビルド（`!production`）の静的ファイルはディスク（`static/dist`）から配信する。ブラウザの再読み込みで反映される。ディスクの場所はカレントから親へ辿って `static/dist` を探す（`-trimpath` でソースの位置が使えないため）。別の場所は環境変数 `PUPPET_REMO_STATIC_DIR` で指す。ビルド ID（`ETag`）は `dist` 全体の内容のハッシュ（本番は起動後の最初の 1 回、開発は毎回）本番ビルド（`-tags production`。`wails3 build` / `package` が付与）は `go:embed` を使う
- **`wails3 dev` は常に `FRONTEND_DEVSERVER_URL=http://<host>:$WAILS_VITE_PORT`（`WAILS_VITE_PORT` の既定は 9245）を設定し、アプリの起動前処理（preRun）がその URL を 500 ms 間隔で 10 回確認して、何も待ち受けていなければ致命的エラーで終了する**（Wails v3.0.0 のソースで確認）。したがってこの変数を未設定にして運用することはできない。`frontend:dev` タスクは、`WAILS_VITE_PORT` で待ち受けるプロセスを起動する必要がある。本プロジェクトでは esbuild の `serve` がその役目を担う
- esbuild の `serve` は**待ち受けの確認とライブのリビルドのためのスタブ**で、GUI のページは配信しない。開発サーバーへの転送（プロキシ）は Wails の既定の `AssetFileServer` にだけ働き、**カスタムの `AssetOptions.Handler`（本アプリの GUI ルーター = Gin）には働かない**。GUI のページ・フラグメントは常に Gin のハンドラから直接配信される
- 開発時は WebView の開始 URL のポートが開発サーバーのポート（`WAILS_VITE_PORT`）になる。ページはそのオリジンに対する相対パスで GUI ルーターへ届く。CSP の `'self'` はこのオリジンを指す（§7.1。実機での確認は §11）
- `/wails/*` は Wails のランタイム用に予約する。GUI ルーターにそのパスを登録しない（ランタイムの JS は同一オリジンで配信される）
- リモートの Web UI は、ホスト上のアプリが tailnet IP で配信する。開発時は、ホストのブラウザでそのアドレスを開いて確認する

### 8.4 デザインガイドの適用（Ousiass 共通デザインガイド）

見た目の値（色・書体・サイズ・角丸・影・モーション・z-index・表の余白）は、Ousiass 共通デザインガイド（brand-guide `c171ceb7`）のトークンで、`static/src/css/app.css` の 1 か所に定義する。Templ と Lit はトークン（Tailwind のユーティリティ `bg-bone` `text-ink` `text-mute` `bg-surface` `border-border` `bg-accent` `bg-accent-soft` `text-danger` や CSS の `var(--ink)`）だけを参照し、Tailwind 既定のパレット・ハードコードの色・ガイドに無い値を使わない（`@theme` で既定のパレット・サイズ・角丸・影を空にしてあるので、既定の `slate-*` などは生成されない）。

| 領域 | 実装 |
|------|------|
| 色・ダーク（C） | `:root`（ライト）と `[data-theme="dark"]`（ダーク。`prefers-color-scheme` でも初期値）に `--ink` `--bone` `--mute` `--surface` `--border` `--accent` `--accent-soft` `--focus` と状態色 `--success` `--warning` `--danger` `--info`。`--mute` はテーマ別で、ライト `#6b6b6e` / ダーク `#8b8b8e`（`--bone`・`--surface` 上のコントラスト比はライト 4.87・5.31、ダーク 6.00・5.42 で AA 4.5:1 を満たす。`--accent-soft` 地の上ではライト 4.29・ダーク 4.22 で AA 未満なので、そこの文字は `text-ink` にする）。`--scrim`（モーダルの暗幕）はガイドに値が無い暫定値で、大きな面なので純黒にせず、ライトは `--ink`（`#050505`）系 0.4、ダークはページの地 `--page`（`#0e0e0e`）系 0.6。状態色の枠・地は Tailwind の `/40`・`/10`（`in oklab`）ではなく、ガイドの式（`in srgb` の 40% / 10%）を `app.css` の `--color-<状態>-line`・`--color-<状態>-wash` に持たせ、`border-<状態>-line bg-<状態>-wash` で使う。フォーカスは実線の `--focus` の outline（`--ring` の halo だけを目印にしない。ガイド「フォーカスリング」）。既定の `:focus-visible` は 2px・offset 2px（テキストリンクなど）、離散コントロール（ボタン・アイコンボタン・チェックボックス・スライダーのつまみ）は 3px・offset 2px（`button`・`[data-ripple]`・チェックボックス・スライダー）、入力欄・選択・複数行は枠線 `--focus` + 2px・offset -1px（不正な入力欄 `aria-invalid="true"` は枠が `--danger` のまま、リングは offset 1px）。Lit のビューアは Shadow DOM の中の入力要素にフォーカスがある間、`:host(:focus-within)` の 2px `--focus` の outline（`remo-screen-viewer.ts`）。プレースホルダーは `--mute`（`app.css` の `::placeholder`。Tailwind の既定の文字色 50% 混色にしない）。プリズム色は使わない。状態はアイコン + 文言 + 状態色（`atoms.Badge`・`atoms.Alert`。画面に常設する注意書き・同意・状態メッセージ（フォーム全体のエラー・警告・実行中の表示）の枠は `atoms.Notice`。文字は本文色 `text-ink`、状態色は先頭のアイコンだけ（左の線は付けない。#262。下の「題なしのインラインアラート」）。状態色の文字だけの段落は使わない。Lit のビューアの接続状態オーバーレイは Shadow DOM なので、同じ印（スピナー・Iconoir の SVG）と `var(--danger)` `var(--warning)` を `css` に持つ）。`text-mute` は 1 行の補足（件数・日時など）だけで、複数文の説明には使わない（`molecules.FormField` の補足は 1 文だけ `text-xs text-mute`、複数文なら `text-sm text-ink`。監査ログの絞り込みの補足（日時の RFC 3339 の例・イベント名の部分一致の例・削除済みクライアントの注記）は、どれも 1 文で書いて同じ書式（入力の下 4px = `--gap-help`・`text-xs text-mute`）にそろえる。`TestAuditFilterHintsShareOneStyle`）。Wails のウィンドウの下地色（`internal/app/wails_windows.go`。CSS の読み込み前に見える）も `--page` と同じ値（ライト `#f5f5f4` / ダーク `#0e0e0e`。#293 で `--bone` から変えた）を OS の外観に合わせて使う |
| タイポグラフィ（T） | Sora + Noto Sans JP（UI）と JetBrains Mono（コード・桁を揃える数値・文字の判読が要る識別子。表の数値列は右寄せ。表の日時の列も Mono で、左寄せのまま。ポート番号・上限・秒数など桁を揃える数値の入力欄（`type="number"`。`atoms.Input` が自動で Mono にする）と、発行直後のトークンの平文（`atoms.InputProps.Mono`）も Mono。行のラベル（API キー行など）は SemiBold にしない（Regular）。ライセンス全文（`<pre>`）は長文の本文なので sm 14px の Mono。監査・タスク・更新パネルの詳細表示の日時・ID・所要時間・件数の値も Mono で、日本語の文章を含む値は Regular（「ステップ 50 ・ 600 秒」のように文言と数値が混ざる値は、`dd` を Mono にせず数値だけを `<span class="font-mono">` で包む。タスク詳細の「上限」「ステップ数」、クライアントの「承認済み（日時）」。#215）。イベント名（`tool.click`・`lease.acquire`）・ツール名・エラーコード・Windows のプロセス名（ファイル名）も機械的な識別子なので Mono で、表のイベント名のリンクは `link font-mono`。引数・属性（監査の詳細の「引数」表・タスクのステップの引数・アプリのログの属性）は、キー（`x`・`y`・`button`）も値（座標・ID・数値）も Mono で、値が自由文になる項目を足すときは、キーは Mono のまま値だけ Regular にする。#213・#214）。`--font-mono` は `"JetBrains Mono", "Noto Sans JP", ui-monospace, monospace` で、ガイドの値（`"JetBrains Mono", ui-monospace, monospace`）の途中に Noto Sans JP を足している（承認済み。改訂履歴 1.44「アプリをガイドに合わせて」）。理由: JetBrains Mono に全角の字が無いので、ガイドの「コードは Mono」を守ったまま、日本語を含む値（パス・ログの値）だけを Noto Sans JP で穴埋めする（Mono で出す値は JetBrains Mono のまま。`TestFontMonoKeepsTheApprovedJapaneseFallback`）。インラインの `<code>` は 1 つの書き方（次の「文中の `<code>`」）。いずれも OFL で、`@fontsource-variable/*`（`bun.lock` で固定）の woff2 を `scripts/copy-fonts.mjs` が `dist/fonts/` にコピーし、`@font-face`（`src/css/fonts.generated.css`。Git に入れない）を生成する。外部の CDN は使わない（CSP `default-src 'self'` の範囲）。サイズはアプリ画面の 5 段（下の「アプリ画面の文字 5 段」。#261。`text-xs` は無くなり、1 行の補足・バッジ・表の見出しは `text-desc` 13px。本文は `text-sm` 14px・行間 1.7で、`text-base` 16px・`text-lg` 18px はダイアログだけ（例外は入力・選択・複数行の入力欄の `max-sm:text-base`。640px 未満では 16px にして iOS のフォーカス時の自動拡大を防ぐ。640px 以上は 14px のまま。`fieldClass`。#294）。エラー文・操作のリンクは `text-sm`。指示・回答・リリースノートなど自然文を出す `<pre>` は `font-sans`、`font-mono` はコードだけ）。スケールの外にあるのはアプリ画面のページタイトルの 22px だけ（`--text-page-title`。下の「アプリ画面の文字 5 段」）。見出しの階層もスケールに対応させる（h1 = `text-page-title font-semibold`〔22px / 600。ホスト GUI の各ページの題。#246〕・見出し付きカードの題 = `text-section font-semibold`〔16px / 600 / 1.5。#261〕・モーダルの題 = `text-lg`・その下の項目（クライアント・アプリ・接続要求）の h3 = `text-item font-semibold`〔15px / 600。#261〕・承認ダイアログ（専用ウィンドウ）の h1 = `text-lg`。カードの題・モーダルの題・インラインアラートの題の段は、下の「見出し付きカード・見出しの段・アラート・見出し構造」）。ウェイトは Regular（400）と SemiBold（600。見出しとボタン。状態を伝える文は Regular で、ChatGPT「使用中」の行（`chatgptUsing`）も Regular。#294。ページタイトルの h1 も 600。インラインアラートの題は 14px の SemiBold）。**Bold（700）はどこにも使わない**（`TestPageTitleIsTwentyTwoSemibold` が `font-bold` の使用を検査する） |
| 形・余白・線（S） | ガイドの名前付きトークン（`--r-*`・`--s-*`・`--gap-*`・`--pad-card*`・`--menu-*`・`--toast-*`・`--icon-*`・`--table-*`・ブレークポイント `--bp-sm/md/lg/xl` = 640 / 768 / 1024 / 1280）は `app.css` の `:root` に 1 か所だけ定義し（`internal/web/tokens_css_test.go` が定義の有無を検出する）、Tailwind の `@theme` の `--radius-*`・`--spacing` はこれらを `var()` で参照する（`rounded-md`・`p-6` と、ここに書くトークン名が同じ値を指す）。角丸 `rounded-sm/md/lg/xl/full` = 4 / 8 / 12 / 16 / 9999（`sm` はタグ・チェック・インラインの `<code>` 用。パネル状の枠は `md` 以上）。`app.css` の素の CSS と Lit の `css` も値を直書きせず `var(--radius-sm)`・`var(--radius-full)` で書く。余白は 4px 基準（カードは `--pad-card` 22・入力の高さ `h-10`。外側のガターはモバイル 16・デスクトップ 24 = `p-4 md:p-6`。確認モーダルのスクラムも同じガター）。フォームの間隔は、ラベル→入力 6（`--gap-label`。`mb-(--gap-label)`。ガイドの 6px で、4 の倍数のスケール `--s-*` に 6 が無いので、`app.css` の `:root` に `6px` を直に持つ唯一の余白トークン。`FormField` を通らない `label`・`legend` も同じ。`tokens_css_test.go` が値と templ の参照を検出する）・入力→補足・エラー 4（`mt-1`）・項目→項目 16（`space-y-4`・並べる `grid` は `gap-4`）・カード内のまとまり同士 24（`space-y-6`・`mt-6`）。ページの h1 の下も 24（`--gap-h1`）で、ページの外枠は `space-y-6`（ダッシュボード・エラーページを含め全ページ同じ。`internal/web/spacing_scale_test.go` が検出する）。ページ内のセクションの h2（`text-2xl`）の下も 24（`--gap-h2`。セクションは `space-y-6`・h2 だけを先頭に置く枠は `mb-6`）。題付き Card（`molecules.Card`。h2 の題を持つ）は部品なので、どこに置いても部品どうしの 24（`--gap-grid-lg`。ガイド「部品どうし 16〜24」の広いほう。`space-y-6`・`gap-6`）で並べる。48（`--gap-section-sm`）はページの見出し（h1・節の h2）で区切る節どうしだけで、Card どうしには使わない（#204・#208 が Card を「セクション」と見て 48 にしたのは、ガイドの「部品どうし 16〜24」と「セクションどうし 48〜72」の区別に当てはめ違えていた。#166 の 24 には、部品どうしの値というガイド上の根拠がある）。対象はタスクの詳細・監査ログの詳細・エージェント設定（`AgentSections`）・起動許可アプリ（h1・説明文・Card がすべて外枠の `space-y-6`）・拒否リスト（`DeniedSection`）・ダッシュボード（実行中タスクの Card とグリッドの間 `gap-6`、グリッドの中の横・縦も `gap-6`。以前の 16 を 24 にした）・ビューア（`ViewerRoot`。ツールバー → 操作権 → 操作するウィンドウ → クリップボード・ショートカット → 映像が、すべて 24）。ガイドの `--gap-card-section` 24 はカードの本文の中のまとまり同士（`space-y-6`）の値で、同じ 24。ただし htmx が差し替える枠・空の `#viewer-ops`・隠しの trigger・空の `#running-tasks` を含む並びは `space-y` だと描画しない要素の分の隙間が入るので、`flex flex-col gap-6`（`data-viewer-sections`・`data-dashboard-sections`）の枠にまとめ、空の `#viewer-ops` は `empty:hidden`、実行中タスクが無いときの `#running-tasks` は `hidden` にする（`TestTitledCardsAreSeparatedByGapGridLg`・`TestViewerPartsAreSeparatedByGapGridLg`・`TestAppsPageStacksCardsAtGapGridLg`・`TestDashboardSeparatesCardsByGapGridLg`）。ボタン列・インラインは 8（`--gap-inline`。`gap-2`）、フォームの項目 → 項目は 16（`--gap-field`。`space-y-4`）で、12（`gap-3`・`gap-x-3`・`space-y-3`）は templ に残さない（拒否リストの編集・追加フォーム、API キーの登録済みの行、ページ送り、ウィンドウの行、実行中タスクの行、タスク詳細の状態の枠。`TestTemplsDoNotUseTwelvePixelGapsForButtonRowsAndFields` が検出する。対象外は Notice/Alert のアイコンと本文の間と、空の状態の縦の積み）。リモート（ビューア）のヘッダーのガターも本文と同じモバイル 16・デスクトップ 24（`px-4 md:px-6`。ホスト GUI の Header と同じ）。カード内の h3 の下の補足は 8（`mt-2`）。20px（`space-y-5`）・2px（`space-y-0.5`・`mt-0.5`）などスケール外の値は使わない（`internal/web/spacing_scale_test.go` が templ で検出する）。小さいカード状の枠は `p-4`、入れ子のパネルは `bg-bone`（枠線なし）で padding も `p-4`。絞り込みはチップ（`rounded-full`・選択中は `bg-accent-soft`）。影はモーダルだけ（`shadow-modal`。値は `0 1px 2px` で、色だけテーマで変える（ライト `rgb(0 0 0 / 6%)`・ダーク `rgb(0 0 0 / 40%)`。ガイド「モーダルの影」）。色は `--shadow-modal-color`（`:root` とダークの 2 ブロック）で、`@theme inline` で変数のまま参照させる）。カード・パネルはライトもダークも枠なし（面の色で分ける。`.card-edge` の `--card-edge-w` は 0。`--line-soft` の 1px は浮く面だけ）。空状態は `molecules.EmptyState`（破線・`rounded-card`・padding 48/24・アイコン + 文言） |
| アイコン（I） | Iconoir（MIT）の regular の SVG を `atoms.Icon`（`currentColor`・線 1.5・16/20/24px）で出す。使うアイコンは `atoms/icon.templ` に path を写して足す。要素にアイコンを埋め込めない CSS（チェックボックスのチェック・select の矢印）も自作の形（`clip-path`・グラデーション）にせず、Iconoir の `check`・`nav-arrow-down` の path を `app.css` の `--icon-check`（`mask`。`--bone` で塗る）・`--select-arrow-light/dark`（`background-image`。線の色は `--mute` の値）に data URI で持つ（CSP の `img-src` は `data:` を許す） |
| ロゴ・favicon（B。#189） | 製品のロゴ（ロックアップ「Nefos Remote」）と favicon は（#289 で Ousiass 共通のアプリアイコン枠に差し替え）、Nefos の v5c の素材（`/mnt/nvme/ousiassllc/assets/nefos-logo/remote/`）を加工せずに（ダークの `lockup-dark.svg`・`symbol-dark.svg` だけは、全面の地の板 `#050505` の `<rect>` を取り除いて背景を透明にした。#301。形・色・プリズムはそのまま）`static/src/brand/`（`lockup-light.svg`・`lockup-dark.svg`・`symbol-light.svg`・`symbol-dark.svg`（素材の `light-32.svg`・`dark-32.svg`。小サイズ用の単色）・`favicon.ico`）へ置き、`scripts/copy-brand.mjs` が `dist/brand` にコピーして `/static/brand/*` で配信する。ヘッダー（ホスト GUI の `organisms.Header`・ビューアの `layout.Remote`）は `atoms.Lockup` を出す。ライト用・ダーク用の `<img>` を 2 枚ずつ出し、見えるほうを `app.css` の `.brand-light`・`.brand-dark` がトークンと同じ決め方（`data-theme` の明示が先、無ければ `prefers-color-scheme`）で切り替える。ライトのロックアップは自前の下地（`--bone`）を持つので、ロゴを置くヘッダーは `bg-bone`（以前は `bg-surface`）にし（ダークのロゴは背景が透明で、ガラスのヘッダーの上に四角い板が出ない）、高さはヘッダーの中身と同じ 55px。360px 未満はロックアップの代わりにシンボルだけ（24px。包む `<span role="img" aria-label="Nefos Remote">`）を出す（#263）。favicon は `layout.favicon` が `<link rel="icon" href="/static/brand/favicon.ico" sizes="any">` を GUI・ダイアログ・ビューアの `<head>` に出す。`/static` が 403 の待機・エラーページ（`RemoteNotice`）にはロゴも favicon も付けない（`/static` を参照しない決まりのため） |
| モーション（M） | `--motion-fast/base/slow/fade-in/fade-out` と `--ease-*`。出現はフェードイン 320ms（`motion-fade-in`・`motion-rise-in`。確認モーダルだけは `--motion-slow`（280ms。モバイルナビのドロワー・リップルと同じ帯）の専用クラス `motion-modal-in`（スクラム。退出の `data-leaving` もこの `#modal` に付く）・`motion-modal-rise-in`（パネル）。操作の結果として現れる通知は `atoms.NoticeAnimated`（トークン発行の結果 `molecules.TokenReveal` も、`hx-target=#token-result` の応答で現れるのでこちら。「閉じる」の `data-clear` は `data-leaving` の `motion-rise-out`（240ms）のあとに取り除く）、ページを開いたときから在る注意書きは静かな `atoms.Notice`）、退出は `app.ts` が `data-leaving` を付けてフェードアウト 240ms のあとに取り除く。Lit のビューアの接続状態オーバーレイは Shadow DOM のため `app.css` の `.motion-*` が届かず、同じトークン（`:root` のカスタムプロパティは Shadow DOM に継承される）で `css` に `@keyframes` を持ち、`status` が `open` に戻ると `data-leaving` を付けてフェードアウトのあとに取り除く。停止・通知のバナー（`.banner`）も同じで、出現は 320ms のフェードイン（`--motion-shift` の上がり付き）、`target` から消えたら退出中の見た目（`leavingBanner`・`aria-hidden`・ボタン無し）をフェードアウト 240ms のあとに取り除く。ボタン・クローズ（`data-ripple`）の押下はリップル（280ms）。ビューア内のボタン（モニター表示・再開・別のウィンドウを選ぶ）も `data-ripple` を持ち、`app.ts` の `pointerdown` が `composedPath()` で Shadow DOM の中のボタンを拾って `span.ripple` を足す（`.ripple` の規則は Lit の `css` が持つ）。`prefers-reduced-motion: reduce` では移動を 0 に、フェードを 100ms にし、リップルは出さない。**スピナーは処理中表示なので回転を止めない**（ガイド Feedback 節・check-criteria M3「スピナーなど処理中表示は reduced-motion でも維持」。`app.css` の `.spinner` も Lit のビューアも `prefers-reduced-motion` の規則を持たない。`TestSpinnerKeepsSpinningUnderReducedMotion` が検査する） |
| 部品・オーバーレイ（O） | 確認・破壊的操作は中央モーダル（`--z-modal`・`rounded-xl`・`shadow-modal`。右上の × ボタン（`aria-label="閉じる"`・`data-clear="#modal-root"`。アラートの閉じるボタンと同じ見た目）・キャンセル・外側のスクラムのクリックで閉じ、閉じたらフォーカスを確認を開いた要素へ戻す（`app.ts`。#168）。確定のボタンは破壊的な操作（削除・失効・剥奪・中断）と、許可の範囲を広げる操作（起動の方式をブラックリストへ切り替える・拒否リストから外す）だけ危険で、キルスイッチの解除・更新の適用のような破壊的でない確認は主（`view.ConfirmModal.Destructive`。既定は主（false）で、破壊的な操作だけ true にする）。強制剥奪・タスクの中断も確認モーダルを経る。キルスイッチの発動は緊急停止なので 1 クリック）。トーストは画面下中央（端から `--toast-offset`・`--z-toast`）・ピル・高さ `--toast-h` の 40・1 行（折り返さず、はみ出しは `truncate` の省略記号。`h-(--toast-h)`・`bottom-(--toast-offset)`）・3 秒（入場のアニメーションが終わってから数える。`app.ts` が `:root` の `--toast-duration` を読み、読めないときは同じ 3 秒）・同時に 1 つ。エラーはインラインアラート（`#alert-root`）。ボタンは主 / サブ / ゴースト / 危険（SemiBold・ピル `rounded-full`・disabled は opacity .4。ビューア内（Shadow DOM。`<remo-screen-viewer>` の `.sourcebar`・`.banner`）のボタンも同じピル（`--r-full`。#295）・SemiBold・高さ 32・横 12・フォーカス 3px の `--focus`（#196）。危険は塗りでなく、透明地・`--danger` の文字・`--danger` 45% の枠で、ホバーは `--danger` 10% の地）。タブは下線 2px `--accent`・非選択は `--mute`・選択は `--ink`（色の変化は `motion-hover`）。入力・選択・複数行・チェックボックス・スライダーは disabled が opacity .5（`fieldClass`・`app.css`。ボタンだけ .4）。サイドナビは幅 240・項目高さ 40・間隔 8・現在は `--accent-soft` + `--ink`、角はピル `rounded-full`、ヘッダーは高さ 56。モバイル（`md` 未満）はハンバーガー + 左ドロワー（§5.4）。ナビ項目・ハンバーガー・モーダルとアラートの × ・秘密入力の表示切り替えはピル（`rounded-full`。#295。`TestChipsAndPillsAreDrawnByBadge` の許可リストに理由つきで載せる）。ページ送りのボタンは Secondary・Small（高さ 32。`molecules.Pager`。#152）。サイドバーの件数バッジは通知バッジ数（`--accent` 地 + `--bone` 字・11px Mono・最小 18px・99 超は `99+`。状態色にしない）。テキストリンクは `.link`（下線 `--mute`）。表は見出し行 SemiBold 12 `--mute` + 下線、行ホバー `--accent-soft`、padding `--table-pad-*`。スライダー（`atoms.Range`）は OS 標準にせず、トラック高さ 4・`--r-full`・未充填 `--accent-soft`・充填 `--accent`、つまみ 16 の円・`--surface` + 1px `--border`、フォーカスはつまみに 3px・offset 2px の `--focus` の実線（`app.css` の `input[type="range"]`。Blink の充填は `--_v` を `app.ts` が `style.setProperty` で更新する）。進捗バー（エンジン取得の `<progress>`。`organisms.agent_plan`。#296。O12）も OS 標準にせず、`app.css` の `progress` で高さ 6px・`--r-full`・トラック（`::-webkit-progress-bar`）`--accent-soft`・充填（`::-webkit-progress-value`・`::-moz-progress-bar`）`--accent`（ネイティブの `<progress>` と `aria-label` は残す。CSP でインライン style は使えない）。forced-colors では充填を `Highlight`、トラックを `Canvas` + 1px の `CanvasText` の輪郭にする（`TestAppCSSStylesTheProgressBar`）。スピナーは 20px・2px・1 回転 `--spinner-duration`（0.9s。`:root` の 1 か所に定義し、`.spinner` と Lit のビューアが参照する。`prefers-reduced-motion: reduce` でも止めない（処理中表示は維持する。M3）。forced-colors ではトラックを透明にし、先端の円弧だけ `CanvasText`） |

**モバイルナビのドロワー・スクラムと `.htmx-indicator` の出入り（#201。ガイド M1・M5）**: どれも CSS の `transition` で、**出現は行き先の状態（`body[data-nav-open]`・`.htmx-request`）の宣言、退出は既定の側の宣言**に置く（`transition` は行き先の状態の値が使われる）。ドロワー（`.nav-drawer`。fade + `--motion-shift` の移動）とスクラム（`.nav-scrim`。fade）の出現は `--motion-slow`（280ms）・`--ease-out`、退出は `--motion-fade-out`（240ms）・`--ease-in` で、`visibility` は退出が終わってから `hidden` にする（出現は 0s）。`.htmx-indicator`（`atoms.Spinner` の表示）の出現は `--motion-fade-in`（320ms）・`--ease-out`、退出は `--motion-fade-out`・`--ease-in`。`--motion-base`（180ms）はガイドのとおりホバーの色・背景だけに使う。`prefers-reduced-motion: reduce` は `:root` のトークンの値（`--motion-fade-out`・`--motion-fade-in`・`--motion-slow` が 100ms、`--motion-shift` が 0）に任せ、個別の規則は持たない（`TestDrawerScrimAndIndicatorUseEnterAndExitTokens` が検査する）。

**開閉の退出モーションを持つ要素は、状態の更新で差し替えない（#202。ガイド M5・O1）**: 退出の `transition` は、同じ要素の状態が変わったときだけ走る。htmx が要素を OOB（`outerHTML`）で差し替えると、新しい要素は閉じた状態で生まれて open→closed の遷移を持たず、退出のフェードが切れる（モバイルナビのドロワーは、リンクを押した直後（hx-boost の遷移の応答が 240ms より先に返る）に即座に消え、スクラムだけがフェードしていた）。そのため `organisms.Sidebar` は枠（`<nav id="sidebar-nav">`・`#sidebar-nav-title`・`#nav-live`）と、更新する内容（`organisms.SidebarLinks` の `#sidebar-nav-links`。リンク・現在のページの強調 `aria-current`・接続要求のバッジ）に分け、`layout.Boosted` は `SidebarLinks(c, true)`（`hx-swap-oob="true"`）だけを返す。枠は差し替わらないので、`role="dialog"` などの開いている間の属性と `#nav-live` の中身も差し替えで失われない。`TestSidebarLinksAreSwappedWithoutTheDrawerFrame`・`TestDashboardHTMXRequestsReturnFragments`（Go）と `app.test.ts` の「ドロワーとサイドバーのリンク群の OOB 差し替え」が、枠が差し替わらないことを押さえる。同じ理由で、開閉のモーションを持つ面（今後のドロワー・シート）を足すときは、中身だけを差し替える。

ライト／ダークの実描画の確認は `task gui:demo`（loopback。`prefers-color-scheme` または `<html data-theme>` で切り替える）で行う。

#### 見出し付きカード・見出しの段・アラート・見出し構造（#148・#150・#154・#155）

- **見出し付きカード（`molecules.Card`。ガイド「設定画面のパーツ」1）**: 地 `--surface`・角丸 `--r-card`（16。`rounded-card`）・影なし。外枠は `.card-edge`（`app.css`）で、ライトもダークも枠なし（ライトはページ `--bone` → カード `--surface`、ダークは枠なしの一色にせず、`dark:soft-glass`（ソフトガラス）が 1px の縁を持つ。#262・#293）・`--card-edge-w` はライトの 0・forced-colors は両テーマとも `CanvasText` の 1px。題は `<h2>` で、見た目はタグの既定サイズに頼らずクラスで決める（`text-section font-semibold` = 16px・SemiBold・行間 1.5）。題の下に線は引かず（ガイド「カードの題の下・グループの上にも線を引かず余白で区切る」）、内側の余白 `--pad-card`（22px。ガイドの値）と題と本文の間 `pt-4`（16）で区切る。題が空なら題は出さない（設定ページ。本文の余白は `p-(--pad-card)`）。ダッシュボード・更新パネル・キルスイッチ・起動許可アプリ（起動の方式・拒否リスト・拒否リストに追加・アプリの追加／編集フォーム）・監査ログとタスクの詳細（引数・サムネイル・指示・最終回答・ステップ）・ビューアの操作権・操作するウィンドウ（`WindowPicker`。更新ボタンは本文の先頭）など、題付きの枠はすべてこの部品で出し、枠の直書きや `text-2xl`・`text-xl` の見出しは置かない（#166。`internal/web/spacing_scale_test.go` の `TestNoHardcodedLargeHeadingsInTemplates` が、見出しに `text-2xl`・`text-xl` が残らないことを、`TestVisibleH2OnlyInMolecules` が、見える h2 は `molecules` だけが出す（organisms・pages に直書きの題を置かない。`sr-only` の h2 は除く）ことを検出する）。htmx が題ごとパネルを差し替える `#update-panel`・`#killswitch-panel`・`#launch-mode`・`#denied-section`・`#lease-panel`・`#window-picker` は、Card を包む `<div id>` に持たせる（差し替えの対象は題を含む）。`AppForm`・拒否リストの追加フォームは、htmx の送信・差し替えの単位が `<form>` なので、`<form>` の中に Card を置く。詳細ページの Card 同士の間隔は `space-y-6`（`--gap-card-section`）。入れ子の本文（指示・最終回答の `<pre>`）は `--bone` 地・`rounded-md`（枠線なし）。
- **項目カードの余白（#184。ガイド「設定画面のパーツ」1）**: 項目カード（`ClientCard`・`AppCard`・接続要求の項目）と、同じ作りの詳細の枠（監査ログの詳細の `<dl>`・タスクの詳細の状態の枠）は、`.card-edge`（ライトもダークも枠なし）・角丸 `--r-card`・地 `--surface` に、内側の余白 `p-(--pad-card)`（22。見出し付きカードの余白と同じ値）を使う。`p-4` のような直書きの数値は残さない。絞り込みフォーム（`AuditFilters`）・ビューアのツールバーのような小さい枠と、見出し付きカードの中に入れ子になった拒否リストの行（表示・編集とも。入れ子の中の枠は外のカードの本文より内側に寄せる）は `p-(--pad-card-sm)`（16）。拒否リストの行は sm 未満で「1 段目: 種別のバッジ＋値、2 段目: 編集・削除」の 2 段（`flex-col`）、sm 以上で 1 行（`sm:flex-row`）にし、「編集」「削除」は 1 つの `flex gap-2 shrink-0` に包んで折り返しで分かれないようにする（値は `text-sm`＝AppCard の値と同じ 14px。`<code>` には付けず、包む `<div>` に付ける）。実測（Playwright の computed style。1280 幅）では、変更前は項目カード 16px、見出し付きカードの本文 24px で揃っておらず、変更後は項目カード・本文とも `--pad-card` で一致する（#262 で値が 24 から 22 になった。項目カードの余白値の最終判断は #184 に残す）。拒否リストの行の `<code>` は 390 幅で 1 文字ずつ縦に折れていた（`flex-1` の最小幅が 0）ので、1 段目の行（バッジ＋値）を別の `flex` にして値を `min-w-0 flex-1 break-all` にし、バッジの残りの幅の中で折り返す。`TestBorderedSurfaceFramesUsePadCardTokens`（`internal/web/card_padding_test.go`）が、枠の余白の直書きを検出する。
- **タスク一覧の狭い幅（#178）**: `organisms.TaskList` は、sm（640px）以上では従来の表、sm 未満では表を隠して 1 件 1 枚のカード（`taskCard`。`<ul data-task-cards>` の `<li data-task-card>`。カード同士の間 8＝`space-y-2`）の縦積みにする（同じ行を 2 通りに描き、どちらかは `display: none`。表が指示の列を 1 文字ずつ縦に折るのを避けるため）。カードは 3 段（段の間 8）: 1 段目＝開始日時（Mono）と状態のピル（`atoms.Badge`）、2 段目＝指示（`line-clamp-2`。最大 2 行で「…」）、3 段目＝ミュートの `text-desc` の 1 行（タスク ID のリンク・依頼元・ステップ・所要時間。日時・ID・ステップ・所要時間は Mono のまま。折り返さず、依頼元だけが `truncate` で縮む）。内側の余白は `p-(--pad-card-sm)`（16）。**カード全体が押せる**: タスク ID のリンクに `after:absolute after:inset-0` を付け、`relative` のカード全体を覆う（`hx-boost`・`hx-target="#main"` は表のリンクと同じ）。キーボードで止まるのは ID のリンクだけで、フォーカスリングはカードの外周に出す（`app.css` の `.task-card:has(.task-card-link:focus-visible)`。2px `--focus`・offset 2px。リンク自身の outline は消す）。ホバーは `--accent-soft` 地なので、ミュートの文字は `group-hover:text-mute-on-soft`（C6）。`TestTaskListRendersCardsBelowSmAndTableFromSm`（`organisms_test.go`）で固定する。
- **見出しの段（ガイド「アプリ内の見出しの段」）**: モーダルの題 lg 18（ダイアログ）・カードの題 section 16・h3 項目名 item 15・h4 sm 14、いずれも SemiBold。見出しタグと表示サイズは独立で、見た目はクラスで決める。`internal/web/molecules/typography_test.go` が、題ごとにサイズ・太さの段を検査する（タグの種類では判定しない）。
- **インラインアラートの題**: sm 14・SemiBold（`atoms.Alert` の題は `<strong class="block text-sm font-semibold no-underline">`。`app.css` の base が本文中の `<strong>` に引く強調の下線は、題には付けない。リンクと同じ `--mute` の下線が付くとリンクに見えるため。`typography_test.go` の `TestAlertTitleHasNoUnderline`）。`#alert-root` はどの見出しの下にも出るので、`Alert` の題は見出し要素にしない（h1 → h3 の飛びを作らない。読み上げは `role="alert"`）。`molecules.TokenReveal`・`organisms.ViewerLeasePanel`（タスク実行中の注意書き）の題は、親の見出し（Card の h2・「操作権」の h2）の直下なので h3 のまま、見た目は同じ sm 14・SemiBold。
- **文中の値と強調（#205。ガイド T2・T5）**: 本文中の強調（`<strong>`）はウェイトでなく下線で表す（SemiBold は見出しとボタンだけ。`app.css` の base）。題など見出し役の `<strong>` はこの下線の対象外で、クラス `no-underline` で外す（題として使う `<strong>` は `atoms.Alert` だけ。`Notice`・`Toast` は `<strong>` を使わない）。文に埋めた日時・経過時間・件数・文字数の値は、値だけを `<span class="font-mono">{ v.Since }</span>` で包む（`tasks.templ` の経過と同じ書き方。周りの「から」「まで有効」は Regular のまま）。表・詳細表示の値が Mono なので、同じ種類の値が画面ごとに Mono と Regular に分かれないようにするため。`登録 N / M 件` と、クリップボード送信完了の `（N 文字）`（#210）も件数の値（`N / M`）だけを Mono にする（§8.4 の T の行の「件数の値も Mono」と同じ。理由: 件数だけ Regular のままにすると、同じ画面の日時の値（Mono）と並んで揃わない）。リース操作のパネルのタスク行（`viewer_lease_panel.templ`）は、`dd` 全体を Mono にせず、ステップ・経過・上限・開始の値だけを `<span class="font-mono">` で包む（「（上限 」の日本語の文言は Regular。#213）。詳細表示の項目（`tasks.templ` の `taskRow`。値は children で受ける）も同じで、文言と数値が混ざる値（上限・ステップ数）は数値だけを Mono にし、クライアントの「承認済み（日時）」は日時だけを Mono にする（#215）。識別子は値だけを Mono にする: 監査の詳細（イベント・ツール・エラーコード）・監査一覧のイベントのリンク・タスク詳細のステップのイベント名・エラーコード・ウィンドウ一覧と対象の表示（`対象: ` `対象のウィンドウ: `）のプロセス名。タスクの「対象」（ダッシュボードと詳細）は、view を `view.TaskTarget`（プロセス名・pid・window_id を別フィールド）にして、識別子だけを `<span class="font-mono">` で包み、「対象:」「（ ）」「pid」「・」は Regular にする（#220）。詳細の「引き継ぎ理由」も、文言（`HandoffText`）と理由コード（`HandoffReason`）を分け、理由コードだけを Mono、文言と「（ ）」は Regular で描く。未知の理由コードは文言なしでコードだけ（Mono。#222）。`internal/web/organisms/organisms_test.go` の `TestSentenceValuesAreMono` が、ダッシュボード・接続要求・更新パネル・エージェント・アプリ一覧・拒否リスト・クリップボード送信完了の各値の包みを検査する。
- **値が無いときの文言は Mono の外（#221。ガイド T5）**: 日時の列・`<dd>` は値があるときだけ `font-mono`。値が無いときの日本語の文言（トークン一覧の「無期限」「未使用」、更新パネルの最後の確認の「未確認」）は、Mono の枠の中に入れず、`text-mute` の Regular で出す（`<td>`・`<dd>` の class 自体を値の有無で切り替える）。ハンドラは「無し」を空文字で `view.Token.ExpiresAt` / `LastUsedAt` に渡し、文言は templ が持つ（`data-field="expires-at-none"`・`last-used-at-none`）。`TestTableDateTimeCellsUseMono`・`TestClientDetailPage`・`TestUpdatePageNeverChecked` で守る
- **文中の値の網羅（#217。ガイド T1・T5）**: 文（日本語の文言）の中に埋める `{ 値 }` は、識別子（パス・ID・ターゲット名・IP・ショートカット）なら `<code>`、日時・数値・件数・バージョンなら `<span class="font-mono">` で、値だけを包む（周りの文言は Regular）。これまで毎回別の画面から出てきたので、リポジトリ全体の `*.templ`（63 ファイル）の `{ ... }` を 1 つずつ読んで洗った。直したのは、エージェントの API キー欄の説明の資格情報のターゲット名（`<code>`）、ページ送り（`molecules.Pager`）の「N ページ目」の N（`font-mono` の span。「ページ目」は Regular）、ショートカット送信の応答（`organisms.KeysSent`）のキーの組み合わせ（`<code>`）。値が名前・ラベルのもの（プロバイダーの製品名・承認モードの日本語のラベル・利用者名・キルスイッチの発動元のラベル・トークンの名前）は包まない。**この規則は `TestSentenceEmbeddedValuesAreWrapped`（`internal/web/tokens_css_test.go`）が固定する**: `.templ` の `templ` ブロックのテキストノードを走査し、`{ 値 }` と日本語・英単語が同じノードにあるのに `<code>` / `font-mono` の span の外にあるものを失敗にする。包まなくてよいものは、同テストの `plain` の表に 1 件ずつ理由を書いて足す（表に残った項目が文中から消えたときも失敗にする）。Lit（`static/src`）に文へ値を埋める箇所は無い。
- **文中の直書きの識別子も同じ（#219。ガイド T1・T5）**: #217 の走査は `{ 値 }` だけを見るので、`templ` に**直書きした**識別子が取り残されていた。文（日本語の文言）の中の実行ファイル名（`cmd.exe`・`powershell.exe`。起動許可アプリのフォームの注意）・ショートカット（`Ctrl+Alt+Del`。ビューアの操作権のパネル）・API の引数（`store: false`。エージェントの設定の説明）・MCP のツール名（`run_command`。コマンド実行の設定の説明）は `<code>` で包む（同じ値が `app_launch_mode.templ` の `<code>cmd.exe</code>`・`organisms.KeysSent` の `<code>` で包まれているのと同じにそろえる）。**`TestHardcodedIdentifiersInSentencesAreWrapped`（`internal/web/tokens_css_test.go`）が固定する**: `templ` ブロックのテキストノード（`<code>`・タグ・コメント・`{ }` の式を除く）から、拡張子 `.exe` などの語・`Ctrl+` の組み合わせ・スネークケースの語・`名前: true/false` を探して、素のままなら失敗にする。包まなくてよいものは `plain` の表に 1 件ずつ理由を書く（`tasks.templ` の `window_id` ラベルが 1 件。値は `font-mono` の span で、ラベルは「pid」と同じく Regular）。**対象外**: `FormField` の `hint` のような Go の文字列引数（`<code>` を入れられない。ガイドに規定が無く、`hint` を `templ.Component` で受けるか、補足の識別子は包まない例外にするかは別途決める）
- **文中の `<code>`（#209。ガイド T1・T3）**: 文中・詳細表示・表の値のインライン `<code>` は、すべて `app.css` の `@layer base` の `code` ルール 1 か所で決める（Mono・`--accent-soft` 地・`--r-sm`・左右 4px（`--s-1`）・文字色 `--ink`）。**大きさは親に従う**（`font-size: inherit`）: 本文 `text-sm` の説明文の中なら 14px、注記（`text-desc`）の中ならその 13px で、本文の中で縮まない。テンプレートの `<code>` にチップの見た目のクラス（`text-desc`・`px-*`・`py-*`・`bg-*`・`rounded-*`・`text-*`・`font-*`）は付けない（画面ごとに大きさ・余白が分かれ、チップの有無もばらつくため）。付けてよいのは折り返し・レイアウトのクラス（`break-all`・`min-w-0`・`max-w-full`・`flex-1`）と `data-*` だけ。折り返しても両端に余白が付くよう `box-decoration-break: clone`。`TestInlineCodeHasOneStyleFromAppCSS`（`internal/web/tokens_css_test.go`）が `code` ルールの値と、`.templ` の全 `<code>` にチップのクラスが無いことを検査する。
- **題なしのインラインアラート（`atoms.Notice` / `NoticeAnimated`。ガイド「設定画面のパーツ」3）**: `Alert` と同じ形（角丸 `--r-card`・padding 12 × 16・アイコン 16 + 本文 sm 14・gap 12）で、題と閉じるボタンは持たない。地は `--surface-sel`、**左の線は付けない**（#262。ガイド「アラートに左のアクセントバーは付けない」）。状態色は先頭のアイコンだけに使う（`-line`・`-wash` の地は使わない）。danger だけは枠 `border-danger-line`（40%）を残す。アイコンは状態色・本文は `--ink`。色の使い分け: `AlertWarning` = 常設の注意書き（データの扱い・取り消せないこと・起動の方式・更新を適用できない理由・監査の入力の記録の警告など）、`AlertInfo` = 同意のチェックを入れる枠（エージェント・高速パス）・ただの補足（タスクの最終回答の注記・開発用ビルドの更新案内・ウィンドウ一覧の案内）。`AlertDanger` は、エラー・読めない設定・キルスイッチの発動中の表示に限る。`AlertSuccess` は使っていない。
- **見出し構造（#155）**: どのページ（ホスト GUI・リモート UI）も h1 が 1 つで、h1 → h3 のような飛びが無い。項目が並ぶ場所は、見せない h2（`sr-only`）を挟む（「アプリ一覧」「クライアント一覧」「接続要求の一覧」。「アプリの登録」は、見える題を持つ Card の h2「アプリを追加」になった。#166）。クライアント詳細の h1 はそのページの題（`pages.ClientDetail` の `text-page-title font-semibold`〔22px / 600〕。名前。`ClientCard` は詳細ページでは名前を出さない）。**項目名の見出し（#166。クライアント名・アプリ名・接続要求のデバイス名）は h3 の item 15 SemiBold（`text-item font-semibold`。#261 で base 16 から変更）**: ガイドの見出しの段で項目名は 15 / 600 で、カードの題（section 16・面の色で区切る）は「見出し付きカード」の題に限る。項目名のカードは題と本文を罫線で分けるカードではなく、1 件の項目（名前・状態・操作の行）なので Card にせず、項目名だけ h3 base 16 にそろえた（`#155` で `text-xl` 24 を残していた分）。ビューアの h1 は `ViewerRoot` の `sr-only` の「ビューア」。設定の `<legend>` は見出しではなくフォームのグループ見出し（ガイドの h4 の段）で、このアウトラインに数えない。`internal/web/pages/headings_test.go` が全ページを描画して見出しのレベル列を検査する（`webtest.AssertHeadingOutline`。h1 が 1 つ・飛びなし）。
- **ツールチップ（`atoms.Tooltip`。#169。ガイド「ツールチップ」「フィードバック」）**: 標準の `title` 属性は使わず、この部品に統一する（アプリで使っていたのはタスク詳細の、アクション以外の行のステップ番号「-」の「ステップ N に付く行」と、ビューアのショートカット送信メニューの無効なキーの「ウィンドウを選んだ操作中は使えません」の 2 か所。後者は #214 で置き換えた。無効のボタンはホバー・フォーカスを受けないので、`tabindex="0"` の出す側がボタンを包む）。出す側は `tabindex="0"` の `<span class="tip-host">` で、`aria-describedby` が `role="tooltip"` の本文（`<span class="tip">`。id は呼び出し側が行ごとに一意に決める）を指す。本文は隠れている間も DOM に残り（`visibility: hidden`。読み上げの参照先として読まれる）、ホバー（`.tip-host:hover`）とキーボードフォーカス（`.tip-host:focus-visible`）で `--motion-fade-in`（320ms）のフェードインで出る。表示の遅延はホバーだけ 400ms で、フォーカスは即時（ガイド）。見た目は 12px（`--text-tip`。ツールチップだけ 12px）・padding `--tip-pad-y` 6 × `--tip-pad-x` 10（`app.css` の `:root`。スケール外の値なのでトークンで持つ）・角丸 `--r-sm`・地 `--ink`・字 `--bone`（テーマで反転）・`--z-dropdown`・本文にボタン・リンクを入れない（ホバーで出る文は触れない）。位置は出す側の真上で、横にはずらさず出す側の中央にそろえる（隣の列の表示を覆わない。#181）。上端で入りきらないときは真下へ入れ替え、画面の左右の端では本文が画面内に収まるよう寄る。`app.css` の `@supports (position-area: top)` の中で、本文を `position: fixed` にして出す側（`anchor-name: --tip` ＋ `anchor-scope: --tip` で 1 つずつ別のアンカー）へつなぎ（`position-area: top`・`justify-self: anchor-center`・`position-try-fallbacks: flip-block`。左右は `margin-inline: var(--s-4)` で画面の端から 16px 空け、390 幅の左端の出す側でも本文が端に付かない）、`fixed` なので表の `overflow-x` の枠で切れない（JavaScript による位置の計算は無い）。非対応のブラウザは、出す側の中央の真上（`absolute`）に出る。本文の最大幅は `min(20rem, 100vw - 2 * --s-4)` で、390 幅でも画面に収まる。forced-colors（ハイコントラスト）では背景が OS の色に置き換わるので、`1px solid CanvasText` の枠を足して表の文字と区切る。**WCAG 1.4.13（content on hover or focus。#180）**: ① 閉じられる: 出ている間（`.tip-host:is(:hover, :focus-visible)`）に Esc を押すと、`app.ts` がキャプチャ段階の `keydown` で出す側に `data-tip-dismissed` を付け、`app.css` が本文を隠す（ポインターもフォーカスも動かさない。フォーカスは出す側に残る）。そのイベントは `stopPropagation` で止めるので、ドロワー（上の Esc の閉じ方）・確認モーダル（Esc でも閉じる。キャンセルと同じ）の Esc には届かず、1 回目の Esc はツールチップだけ、2 回目でドロワー・モーダルが閉じる。隠したあとは、ホバーとフォーカスの両方が外れる（`mouseleave`・`focusout`）まで出さない。② hoverable: 本文は `pointer-events` を受け、出す側との間の隙間は `.tip::before` / `.tip::after` の透明な橋でふさぐ（本文は出す側の子孫なので、本文の上でも出す側の `:hover` が続く）。③ persistent: ホバー・フォーカスが外れるか Esc まで出たまま。`internal/web/atoms/atoms_test.go`・`organisms_test.go`・`viewer_test.go`・`tokens_css_test.go` が、`aria-describedby` の配線・`title` を使わないこと・ホバー／フォーカス・遅延・位置の CSS を検査し、`static/src/app/app.test.ts`（Esc・ドロワー／モーダルとの優先）と `static/e2e/viewer.spec.ts`（実描画の位置・Esc・hoverable）が動きを検査する。
- **中立のバッジ（#212。ガイド C4）**: ガイドの中立は `--mute`（「下書き」だけが `--mute`）。`atoms.Badge` の中立は用途で 2 つに分ける。状態の中立（空き・無効・最小化・失効・中断・確認中・ログの DEBUG）は `atoms.BadgeNeutral`（`border-border bg-accent-soft text-mute-on-soft`。ガイドの状態色の式の `--mute` 版〔文字 `--mute`・枠 40%・地 10%〕は、`--mute` 文字の 10% 地の上でのコントラスト比が `--surface` 上ではライト 4.67・ダーク 4.80 で通るが、`--bone` 上ではライト 4.30、行ホバーの `--accent-soft` 上ではライト 3.82・ダーク 3.68 で AA 4.5:1 に届かないので使わず、公開ページの `.pill.neu` と同じ `--mute-on-soft` 文字 + `--accent-soft` 地にした。`--accent-soft` 上でライト 5.39・ダーク 5.24）。状態でない表示（種別・経路・「あり」。ガイドに規定が無い）は `atoms.BadgeLabel`（`text-ink`。`LeaseBadge` の種別・承認ダイアログの種別・ダッシュボードのセッションの種別・タスクのステップの経路・監査のサムネの「あり」）。どちらもアイコンは付けない。`BadgeSoft`（秘密の入力欄の「登録済み」。枠なし・高さ 22px）は同じ配色で、ガイドの寸法に合わせた別形。`view.ToneNeutral` は状態の中立（`BadgeNeutral`）に対応する。`TestNeutralBadgeSeparatesStateFromLabel` が検出する。
- **手書きのチップ・ピルを作らない（#216。ガイド O8・§4 ステータスピル・§7 タグ chips）**: 種別・経路・状態・件数の小さなラベルは `atoms.Badge`（`rounded-full`・細枠・`--accent-soft` 等の地）だけで描き、templ に `rounded-sm` / `rounded-full` の `<span>` を手書きしない（拒否リストの行の「パス」「実行ファイル名」は `BadgeLabel`。`data-denied-kind` は Badge を包む `<span>` に付ける）。`internal/web/handwritten_chip_test.go`（`TestChipsAndPillsAreDrawnByBadge`）が、`atoms/badge.templ` 以外で `rounded-sm` / `rounded-full` を持つ templ を、理由つきの許可リストの 4 部品に限って検出する。許可: トースト（`atoms/toast.templ`。ink 地の通知で状態のラベルではない）、ログの絞り込みチップ（`organisms/app_log.templ`。押せるリンクの操作部品）、サイドバーの承認待ちの件数（`organisms/chrome.templ`。accent 地の数字だけの丸でナビ項目の添え物）、タスクのサムネイル画像の角（`organisms/tasks.templ`）。足すときは Badge の tone で足りないかを先に見る。
- **表の行ホバーと補助文字（#198・#272・#283。ガイド C6）**: 表の行は `hover:bg-(--row-hover)` で、`--row-hover` は行 hover 専用のトークン（#283。ライト `#f5f5f4`〔`--bone` と同じ値〕・ダーク `#262624`〔ガイドの値。`--surface-sel` `#2a2a2a` とは別の値〕。以前は `--table-row-hover` = `--surface-sel`、さらに前は `--accent-soft`）。ライトの `--surface-sel`（`#ebebea`）は中立チップの地（`--accent-soft` `#e7e7e5`）とほぼ同じ色（差 1.04 倍）で、hover の行の中でチップの輪郭が溶けたため、行 hover は `--surface-sel` を使わない（`--surface-sel` は入れ子の面・アラートの地としてそのまま）。`--mute` は `--row-hover` 上でライト 4.87 と AA 4.5:1 を超えるが、ダークは `#262624` 上で 4.46 と AA に届かない（#293。以前の `#1e1e21` 上では 4.89 だった）。そこで、行の中の補助文字は `text-mute-on-row`（`--mute-on-row`。ライトは `--mute` のまま〔Light の見た目は変えない〕・ダークは `--mute-on-soft`。`--row-hover` 上 5.5 台）にする（行に `group` は付けず、`group-hover:` の切り替えも使わない）。`--accent-soft` 地で hover するタスクのカード（sm 未満。`taskCard`）だけは、`--mute` が `--accent-soft` 上で AA 未満なので `group-hover:text-mute-on-soft` のまま。`internal/web/hover_row_contrast_test.go` が値・コントラスト比・テンプレートを検査する。
- **表の行まわりと字間（#272）**: `td` の行間は `--table-body-leading`（1.5。`app.css` の `td` ルール）。行頭の名前の列（クライアントのトークンのラベル・監査ログの引数のキー）は項目名の段 `text-item font-semibold`（15 / 600）。字間は段のトークンで持つ（`--tracking-heading` .01em = ページタイトル・節・項目名・lg の見出し、`--tracking-body` .02em = 本文 sm・説明 desc・base・tip と `body` の既定、`--tracking-ui` 0 = ナビ・ボタン。`app.css` の `--text-*--letter-spacing`）。ナビ（`navLinkClass`）・ボタン（`buttonClass`）・ログの絞り込みチップ・要求タブには `tracking-ui` を付けて段の字間を打ち消す。テンプレートに字間（em）を直書きしない（`TestTableRowAndTrackingTokens`）。forced-colors では行の hover の背景が消えるので、`tbody tr:hover` に `Highlight` の 1px の輪郭を出す。
- **枠なしの空状態（#272）**: 起動許可アプリの空の一覧と拒否リストの空の一覧は `molecules.EmptyStatePlain`（アイコン + 1 行。線も面の地も角丸もない。置かれた面にそのまま乗る）。それ以外の空状態（監査・タスク・クライアントなどの一覧）は従来の `molecules.EmptyState`（破線の枠）のまま。

- **ダークの地・ガラス・ソフトガラス・不透明（#293。ガイド C8〜C13・brand-guide「ダーク背景（ページの地）」「ガラス」「ソフトガラスと不透明」）**: ダークのページの地は `--page` `#0e0e0e`（ライトは `--bone` と同じ値で光なし）。`<body>` は `bg-page`、その最初の子に `layout.pageGlow`（`.page-glow`。右上の光 120vh・opacity .18、左下の光 100vh・opacity .10、`blur(64px)`、上 40px・下 48px のフェード、粒〔feTurbulence の 160px タイル・overlay・opacity .13〕を 1 つにまとめた `position: fixed; inset: 0; pointer-events: none` のコンテナ。`z-index: -1` にはしない。コンテナ自身に `background-color: var(--page)` を持たせる〔粒の `mix-blend-mode: overlay` はコンテナの中の下地と混ざり、地が無いと白のまま乗って地が `#191919` 前後に浮くため。#306〕）を置き、内容を包む要素（GUI は最初の `div`、承認ダイアログは `main` を包む `div`、リモートはヘッダーと本文）に `relative` を付けて、位置を持たない内容より光が手前に出ないようにする。GUI・承認ダイアログ・リモートの 3 つの外枠すべてに当てる。ライトでは `display: none`。面は三段で、`app.css` の `@utility` 3 つが 1 か所ずつ定義し、テンプレートは `dark:` variant（`@custom-variant dark`。`[data-theme="dark"]` の明示が先、無ければ `prefers-color-scheme: dark`〔`data-theme="light"` の明示を除く〕。トークンの 2 ブロックと同じ決め方）付きで足す（ライトは従来のクラスのまま変えない）: `dark:glass`（浮かぶガラス: ナビ・上のバー・リモートのヘッダー・確認モーダル・承認ダイアログ 3 状態・トースト〔ダークは `text-ink`〕。塗り `rgba(20,20,18,.42)`・`blur(28px) saturate(1.7)`・縁 `rgba(255,255,255,.18)`・`inset 0 1px 0 rgba(255,255,255,.28), 0 12px 32px rgba(0,0,0,.35)`。`--shadow-modal` の代わりにガラスの `box-shadow` だけを使う）・`dark:soft-glass`（ソフトガラス: カード・一覧・パネル・空状態。`--surface-soft` `rgba(20,20,18,.55)`・`blur(20px) saturate(1.4)`・縁 `--surface-soft-border` `.10`・`inset 0 1px 0 --surface-soft-highlight` `.05`・落ち影なし）・`dark:opaque-surface`（不透明: 長い表〔監査・タスク・ログ・接続要求の履歴〕・全文表示〔タスクの指示と最終回答・リリースノート・承認内容の詳細・ライセンス全文〕・ビューアの映像の枠だけ。`--surface` `#1c1c1a`・縁 `--surface-border` `.08`・`inset 0 1px 0 --surface-highlight` `.04`。行 `tr` には付けない）。`backdrop-filter` が使えない環境は `@supports not (backdrop-filter: blur(1px))` で `--surface` に縁 `--surface-border` とハイライト `--surface-highlight` を付けた形に落とす。トークンはダークの 2 ブロックに `--page` `#0e0e0e`・`--bone` `#141413`・`--surface` `#1c1c1a`・`--surface-sel` `#2a2a2a`・`--row-hover` `#262624`・`--surface-border`・`--surface-highlight`・`--surface-soft`・`--surface-soft-border`・`--surface-soft-highlight`（`@theme inline` の `--color-*` にも）。ソフトガラス上の文字（光の中心 `#212121` に `.55` を重ねた `#1a1a19` の上）は `--ink` 17.4:1・`--mute` 5.13:1（インクの上の `#111110` では 18.9:1・5.6:1）で、`internal/web/tokens_css_test.go` が計算で検査する。実描画の実測（Chromium・ダーク。幅 1280・1920・2560 でカード・パネル・空状態のソフトガラス 15,797 点の 4×4 平均）の最悪値は `--ink` 16.3:1・`--mute` 4.80:1 で、7:1・4.5:1 を満たす。ネイティブ側は同じ値に合わせる: ウィンドウの下地 `windowBackgroundDark` は `--page` の `#0e0e0e`、操作中オーバーレイの札の地は `--surface` `#1c1c1a`・内側の線は `--bone` `#141413`、待機ページ（`NoticeStyle`）の地は `#0e0e0e`。
- **ダークの補助文字（C12）**: 表の行 hover（`--row-hover` `#262624`）上の補助文字は `text-mute-on-row`（上の「表の行ホバーと補助文字」）。ソフトガラスの上の `text-mute` は 5.13:1 で AA を満たす。
- **ダークの入れ子の面・空状態の破線・カードのホバー（#297・#298）**: 面の中に載る入れ子の面は、ライトは `bg-bone` のまま、ダークは `dark:bg-surface-sel`（`#2a2a2a`・縁なし。更新パネルの「新しい版」）。この上の補助文字は `text-mute` だと AA に届かないので `dark:text-mute-on-soft`。`@utility soft-glass` は `border` のショートハンドでなく `border-width: 1px` と `border-color` だけを持ち（`border-style` を実線に戻さない）、空状態（`molecules.EmptyState`）の破線 `border-dashed` がダークでも保たれる（S4）。640px 未満のタスクのカードのホバーは、ダークでは表の行と同じ `dark:hover:bg-(--row-hover)`（`#262624`。選択の `--accent-soft` と同じ色にしない）。

**承認済みの逸脱（待機ページの粒）**: 待機ページ（`NoticeStyle`）のダークの地は、光 2 枚と上下のフェードを `body::before`（`radial-gradient`・`linear-gradient`。`blur(64px)` の円の代わりに、同じ位置・大きさの勾配に opacity を畳み込んだ色）で出し、**粒は省く**。粒の SVG は `xmlns` に外部 URL を持つ `data:` URI になり、待機ページは外部を参照しない（`pages_test.go` が `http://` を禁じる）ため。待機ページの面は無い（ガラスの規定の対象外）。

**承認済みの逸脱（ロゴの切り替え 360px）**: ヘッダーのロゴは 360px 未満でシンボルだけに切り替える（`atoms.Lockup` の `min-[360px]`。`--bp-*` の 640 / 768 / 1024 / 1280 に無い独自の値。#263・#295）。320〜359 幅の端末で、ロックアップ（最小幅 96px）・ハンバーガー・「ホスト」・キルスイッチのバッジが 1 段（高さ 56px）に収まるための実測値で、`--bp-sm`（640）に寄せると 390 幅でもロックアップが消える。画面のレイアウトの切り替えではない。

**承認済みの逸脱（待機ページのフォント）**: 待機ページ（§7.1）は、フォントだけ共通ガイドの Sora + Noto Sans JP ではなく**システムフォント**（`font-family: system-ui, sans-serif`。Web フォントは使わない）にする。理由: 未登録デバイスは `/static/*` が 403 で、同梱のフォント（woff2）を配信できないため。それ以外はガイドどおりで、色は `app.css` のトークンと同じ 16 進（文字 `--ink` ライト `#050505`・ダーク `#ffffff`、背景（ページの地）はライト `--bone`（`#f5f5f4`）・ダーク `--page`（`#0e0e0e`。光・フェードは `body::before`。粒は省く逸脱は上の段落。`--surface` はカード用で使わない）。`prefers-color-scheme` で切り替える）、余白は 4px 基準（`--s-*`）、見出しは xl 24px SemiBold、本文は base 16px Regular。見出しの margin・サイズ・ウェイトは役割クラス `.pg-t` に置き、4 種のページの `h1` に `class="pg-t"` を付ける（`h1` の要素セレクタには置かない。タグを差し替えても見た目が変わらない。ガイド §2「見出しタグと表示サイズ」。#214。`TestRemoteNoticeHeadingUsesARoleClass`）。**スクロールバーは逸脱に含めない**（#218。ガイド B1・B2）: 待機ページも `app.css` を読まないので、`NoticeStyle` に、`app.css` の `@layer base` と同じ形（8px・thumb `--mute`・hover 35%・drag 65%・透明トラック・矢印なし・`forced-colors: none` に限る）をページ全体（`:root`）へ掛ける。`--mute`（ライト `#6b6b6e`・ダーク `#8b8b8e`）も `NoticeStyle` の `:root` に足す。`:not(remo-screen-viewer)` の除外は、このページにビューアが無いので要らない。`TestRemoteNoticeStylesTheScrollbar` が固定する。値は `layout.NoticeStyle` に 1 か所だけ書く（CSP のハッシュ `NoticeStyleHash` は自動で追従する）。

#### ガイドの更新（`73d8cf6` → `a66e8514` で値が変わった箇所）

基準のコミットを `a66e8514` に上げた。差で値が変わるものだけを合わせた（値でない規定は下の「合わせていない」）。

| ガイドの規定 | 以前 | 今 | 場所 |
|---|---|---|---|
| `--font-mono` に日本語のフォールバック | `"JetBrains Mono", ui-monospace, monospace` | `"JetBrains Mono", "Noto Sans JP", ui-monospace, monospace` | `app.css` の `@theme` |
| モーダルの影の色（ダーク） | ライト・ダーク共通 `rgb(0 0 0 / 6%)` | ライト 6%・ダーク 40% | `app.css` の `--shadow-modal-color`（ダークの 2 ブロック）、`tokens_css_test.go` |
| `--z-popup` | なし | 401（モーダルの上・toast の下。今は使う面なし） | `app.css` の `:root` |
| スクロールバー | OS 標準 | 縦幅・横高さ 8px・thumb `--mute`（hover 35%・drag 65%）・透明トラック・矢印なし・`forced-colors` では OS 標準。リモートビューアの画面（`<remo-screen-viewer>`）は除く（`:not(remo-screen-viewer)`。画面は座標が要るので、バーの幅で配置を変えない。ページ全体のバーは 8px のまま）。待機ページ（§7.1）は `app.css` を読まないので `layout.NoticeStyle` に同じ形を持つ（#218）| `app.css` の `@layer base`・`--sb-*`、待機ページは `layout.NoticeStyle` |
| フォーカスの実線リング | `--ring`（`--focus` の 40%）の halo | 離散コントロール 3px・offset 2px、入力系 2px・offset -1px の `--focus` の実線 | `app.css`（`:focus-visible`・入力・チェックボックス・スライダー） |
| スピナー（reduced-motion・forced-colors） | 回転を止めない | reduced-motion でも回転を止めない（処理中表示は維持する。M3。#195 で、一度止めていたのを戻した）。forced-colors はトラック透明・先端 `CanvasText` | `app.css` の `.spinner`、`remo-screen-viewer.ts` |
| チェックボックスの ON（forced-colors） | 規則なし（推測では見えない可能性） | ON の地 `--accent`・チェック `--bone` はどちらも背景色なので、forced-colors では両方 Canvas に置き換わり、ON が OFF と見分けがつかなかった（Chromium の `forcedColors: 'active'` を Playwright で実描画して確認。ON の地・チェックとも Canvas 色で、枠だけの空の箱に見えた）。`@media (forced-colors: active)` で ON の枠と地を `Highlight`、チェックを `HighlightText` にして、ライト・ダークとも ON が塗りとチェックで見える | `app.css` の `input[type="checkbox"]`、`tokens_css_test.go` の `TestCheckedCheckboxSurvivesForcedColors` |
| 主ボタン（forced-colors。#282） | 規則なし | 塗り（`--accent`）が forced-colors で消え、輪郭も無いただの太字になっていた（副ボタンは輪郭が出る）。`@media (forced-colors: active)` の `.btn-primary`（`atoms.ButtonClass` の primary が付ける）で `background: ButtonText`・`color: ButtonFace`・`border: 1px solid ButtonText`（`!important`。utilities 層の `bg-accent`・`text-bone`・`hover:bg-accent/90` に勝つため）。`forced-color-adjust: none` も付ける: 既定のままだと Chromium は文字の下に Canvas 色の板（バックプレート）を敷き、地が `ButtonText`・字が `ButtonFace` でも字が板に埋もれる。副ボタンは今の輪郭だけ。状態チップ（ok / denied / error）はアイコンで区別できるので変えない | `app.css` の `.btn-primary`、`TestForcedColorsPrimaryButtonNavAndLogo` |
| ナビの現在地（forced-colors。#282） | 規則なし | 選択の地（`--accent-soft`）が消えて、他の項目と見分けがつかなかった。`#sidebar-nav [aria-current="page"]` を `background: Highlight`・`color: HighlightText`（主ボタンと同じ理由で `!important`・`forced-color-adjust: none`） | `app.css` |
| ロゴ（forced-colors。#282） | 規則なし | ロゴは `<img>` の SVG で `currentColor` が効かず、自前の地の板（ライトは薄灰・ダークは明るい黒）とアイコンの角丸の板が四角く残っていた。forced-colors では `.brand-light`・`.brand-dark` の画像を隠し、形だけのマスク（`static/src/brand/lockup-mono.svg`・`symbol-mono.svg`。素材の `lockup-light.svg`・`symbol-light.svg` から地の板・アイコンの板・プリズムの線を除き、リング・矢印・ワードマークの形だけにしたもの）を `mask-image` にした `.brand-forced`（`atoms.Lockup` が出す `<span>`。通常は `display: none`）を `CanvasText` で塗って出す。読み上げの名前は `.brand-forced-lockup` の `role="img" aria-label="Nefos Remote"`。素材（v5c）の 4 本の SVG は加工していない | `app.css` の `.brand-forced`、`atoms/lockup.templ`、`static/src/brand/*-mono.svg` |
| トーストのタイマー | 追加の瞬間から 3 秒 | 入場のアニメーションが終わってから 3 秒 | `app.ts` の `settleToasts`、`app.test.ts` |
| モバイルのドロワー | 幅 78%・左から全幅スライド | 幅 78vw・上限 320px・fade + 8px の移動（`role="dialog"` は #168 で合わせた。開いている間だけ付く） | `chrome.templ`・`app.css` の `.nav-drawer`・`app.ts` の `setNavOpen` |

合わせていない（値ではない規定・対象の部品がこのアプリに無いもの・採用の印が無いもの）: 主ボタンのホバーの混色（ガイド #285。アプリは `hover:bg-accent/90`）・メニュー項目の角丸 `--r-sm`（#285。このアプリにドロップダウンのメニューは無い。ナビ項目・アイコンボタンはピル `rounded-full`。#295）・タブの高さ 40・項目間 4（#284。アプリは `py-2`・項目間 8）・スイッチ・ラジオ・ドロップダウン・`--toast-duration-action`（5 秒。操作つきトーストの部品がこのアプリに無い）・入力・チェックボックス・スライダーの disabled の opacity .5（ガイドが .4 と書くのはボタン・メニュー項目・スイッチ・ラジオ）。

#### アプリ画面の文字 5 段・面と枠・部品（`a66e8514` → `c171ceb7`。#246・#261・#262・#263）

基準のコミットは `c171ceb7`（brand-guide PR #97 のマージコミット）で、文字の段は **brand-guide PR #97（「アプリ画面の文字を 3 段から 5 段にし、ウェイトを最大 600 にする」）の値**にそろえた（#97 のトークン（`--app-title`・`--app-section`・`--app-item`・`--app-body`・`--app-desc`）の値と一致させてある）。見出しタグ（h1〜h6）と表示サイズは独立で、5 段は見た目の役割。サイズスケール（xs〜3xl）は廃し、`app.css` の `--text-*` は下の段とダイアログ用・ツールチップ用・バッジ数用だけにした（`text-xs` と `text-xl` 以上は無い。`spacing_scale_test.go` の `TestTemplsUseOnlyTheAppTypeScale` が、`text-base`・`text-lg` を `molecules/modal.templ` と `organisms/approval.templ` に限って検出する）。

| 段 | サイズ / ウェイト / 行間 | トークン（Tailwind） | 使う場所 |
|---|---|---|---|
| ページタイトル | 22 / 600 / 1.35 | `text-page-title font-semibold` | 各ページの h1（#246） |
| 節・カードの題 | 16 / 600 / 1.5 | `text-section font-semibold` | `molecules.Card` の題 |
| 項目名・ナビ・ボタン | 15 / 600 / 1.5 | `text-item font-semibold` | 項目名の h3・サイドバーのリンク・通常ボタン（小ボタンは `text-sm` 14） |
| 本文 | 14 / 400 / 1.7 | `text-sm`（body の既定） | ページ冒頭の説明・キルスイッチの説明・表の本文・入力欄（640px 未満だけ `max-sm:text-base` で 16px。行間は `text-base` の 1.8 になり、複数行入力はその分わずかに高くなる。#294） |
| 説明・チップ・表の見出し | 13 / 400 / 1.6、`--mute`（`--accent-soft` 上は `--mute-on-soft`。表の行の hover〔`--row-hover`〕上は `--mute` のまま） | `text-desc text-mute` | 補足・バッジ・`<thead>`（`--table-head-size: 13px`）・ヘッダーの「ホスト」 |

- ウェイトは **最大 600**（`font-bold` は無い）。ページタイトルも 600。`<strong>` は下線で表す。
- ダイアログ（確認モーダル `molecules.Modal`・承認ダイアログ `organisms.ApprovalDialog`）の題 lg 18 / 長文 base 16 は据え置き（ガイド「ダイアログなどの長文は base 16」。§8.7）。ツールチップだけ `--text-tip` 12、バッジ数だけ `--text-2xs` 11。
- 据え置いた h1: 承認ダイアログの題・ビューアの `sr-only`・待機ページの `.pg-t`（24 / 600。未登録デバイス向けの承認済みの逸脱）。
- 表の本文は 14 / 400（本文の段）。12px のまま残る文字はない。ライセンス全文（`<pre>`）・タスク ID のリンクなど、`text-xs` だった 12px の文字は、識別子・値なら `text-sm`（14）、補足なら `text-desc`（13）に上げた。
- **面と枠（#262。ガイド「面と枠」）**: ページ `--page`（ライトは `--bone` と同じ `#f5f5f4`・ダークは `#0e0e0e` に光・フェード・粒）→ カード `--surface` → 選択・ホバー・入れ子 `--surface-sel`（ライト `#ebebea`・ダーク `#2a2a2a`。ただし表の行の hover は専用の `--row-hover`〔#283。ライト `#f5f5f4`・ダーク `#262624`〕）。カードは外枠なし・カードの題の下に線なし（ライトは面の色で分ける。ダークは三段のガラス〔下の「ダークの面の三段」〕）。`.card-edge` の `--card-edge-w` はライトの 0。`--line-soft`（`--accent` の 6%）の 1px は浮く面（モーダル・メニューなど）だけに残す。入れ子の行（拒否リストの行など）は枠なしの `--surface-sel`。表の行の区切りは `divide-line-soft`。浮かぶ面（モーダル・承認ダイアログ）は `border-line-soft` の 1px。入力欄の枠・危険の枠 40%・フォーカスの輪は残す。カードの角 `--r-card`（16）・内側余白 `--pad-card`（22）・ボタンはピル（`rounded-full`）。
- **インラインアラート（#262）**: `atoms.Alert`・`atoms.Notice` とも、地 `--surface-sel`・角 `--r-card`・左のアクセントバーなし。状態色は先頭のアイコンだけで、danger のアラートだけ枠 40%。起動許可アプリの警告（cmd.exe・powershell.exe…）・操作権のパネルの注意書きなど `Notice` を使う面はすべて同じ。
- **ヘッダーの折り返し（#263）**: `organisms.Header` は 1 段（高さ 56px）のまま 2 段にしない。キルスイッチのバッジは `whitespace-nowrap shrink-0`、「ホスト」は sm 未満で `sr-only`（sm 以上で表示。読み上げには残る）にした。ロゴ（`atoms.Lockup`）は sm 未満で高さ 40px にして幅を縮められるが、96px（`min-w-24`）より縮めない。360px 未満（359・320 など）は文字ロゴの代わりにシンボルだけ（24px・`aria-label`「Nefos Remote」）を出す。実測（Playwright・キルスイッチ発動中・ライト／ダークとも同じ値）: 390 幅＝ロゴ 142.8px、360 幅＝ロゴ 117px、359 幅・320 幅＝シンボル 24px。どの幅でも表示中の `<img>` は 1 つだけ、ヘッダー高 56px・横スクロールなし・バッジは画面内に収まる（`docs/screenshots/issue-261-263/` の `after-header-killswitch-{light,dark}-{390,360,320}.png`）。1280 幅（sm 以上）のロゴは従来の 55px のまま。`TestHeaderKeepsOneRowAtNarrowWidths`（`organisms_test.go`）で固定する。
- 他の PR との重なり: PR #248（#246。develop にマージ済み）が同じ `app.css` の文字の節・`frontend.md` のこの節・`typography_test.go` を触っており、この版はその上に積んである（競合なし）。

### 8.5 Noto Sans JP のサブセット化（#130）

Noto Sans JP の同梱フォントは、Fontsource の既定（日本語の約 120 断片、約 5.4 MB）のままだと配布物と初回の読み込みが重いので、**かな・カナ・JIS X 0208 の漢字・記号・英数字**に絞る（いろは案。オーナー承認）。範囲外の字は `--font-sans` の最後の `sans-serif`（OS のフォント）で表示される（第2水準にない人名用の字 `𠮷`・`髙`・`﨑`、絵文字など）。

| 項目 | 内容 |
|------|------|
| 字種 | JIS X 0208 の 6,879 字（1〜8 区の記号・英数・かな・カナ・ギリシャ・キリル・罫線、16〜84 区の第1/第2水準漢字）に、半角カナ（U+FF61〜FF9F）と、WHATWG の EUC-JP の表が Windows 系の字（`～ ∥ － ￠ ￡ ￢`）にしている `〜 ‖ − ¢ £ ¬` の本来の字（U+301C・2016・2212・A2・A3・AC）、ダッシュ `—`（U+2014）を足したもの。ASCII・Latin-1 は元の `latin` の断片をそのまま同梱する |
| 字種の出どころ | リポジトリにデータは置かない。`scripts/copy-fonts.mjs` が、ランタイムの `TextDecoder("euc-jp")`（WHATWG Encoding Standard の JIS X 0208 の表。標準の仕様の表で、JIS X 0208 は改訂されない）で 94×94 の区点を復号して求め、6,879 字であることを検査する（違えばビルドを止める）。bun は `scripts/ci/install-bun.sh` で版を固定している |
| ツール | [`subset-font`](https://github.com/papandreou/subset-font)（MIT。HarfBuzz の wasm。`static/package.json` の devDependencies に完全一致の版で入れ、`bun.lock` で固定）。bun だけで動き、python・fonttools は要らない。同じ入力から同じバイト列を作る（連続 2 回のビルドで `dist/fonts` の全ファイルの md5 が一致することを確認した） |
| 分割 | Fontsource の `unicode-range` による分割（断片ごとの `@font-face`）は維持する。各断片の範囲と JIS X 0208 の積を取り、その字だけを残した woff2（可変の `wght` 100〜900 は維持）で書き出し、`unicode-range` も積に書き換える。積が空の断片は捨てる |
| 手順 | `cd static && bun install --frozen-lockfile && bun run build`（`build:fonts` が `dist/fonts` と `fonts.generated.css` を作る）。Noto Sans JP の版を上げたら `@fontsource-variable/noto-sans-jp` の版を `bun add -d -E` で更新し、`bun.lock` をコミットして、§8.6 の表記を作り直す |
| Reserved Font Name | Noto Sans JP の OFL の著作権表示は `(c) 2014-2021 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'`。サブセットは改変版にあたるが、family 名は `Noto Sans JP`（`name` テーブルも Fontsource の元のまま）で、予約名 `Source` は名前に使っていない。ライセンスの全文と著作権表示は §8.6 の表記に載せる |

前後の計測（`cd static && bun run build` 後の `dist/fonts`。前は develop `0d2fea3`）:

| | ファイル数 | 合計 | Noto Sans JP の日本語の断片 | latin（Noto・Sora・JetBrains Mono） |
|---|---:|---:|---|---:|
| 前 | 123 | 5,520,596 B（5.27 MiB） | 120 個・5,421,916 B | 98,680 B |
| 後 | 117 | 2,456,200 B（2.34 MiB） | 114 個・2,357,520 B | 98,680 B |

合計は 44.5%（半分以下。目安の 2.5 MB 以下）。JIS X 0208 の字を 1 つも含まない 6 つの断片（U+2xxxx の拡張漢字だけの断片など）は同梱しなくなった。豆腐（□）が出ないことの確認は、`internal/`・`static/src` のソースに書かれた非 ASCII の字のうち、生成した `unicode-range` の外にあるものを洗い出して行う（残るのは、コメント内の `≒`、デモ・テストのデータの `①〜④` と絵文字だけで、画面の文言にはない）。範囲外の字（`𠮷` など）は `font-family` の最後の `sans-serif`（OS のフォント）に落ちる。画面の文言に範囲外の字を足すときは、OS のフォントで表示されることを許容できる字かを確かめる。

### 8.6 ライセンス表記（#133）

配布物（インストーラー）とアプリ画面の両方で、同梱する第三者のソフトウェアのライセンスの全文が読める。OFL・MIT・BSD は、再配布するときに著作権表示とライセンス文を付けることを求める。

| 項目 | 内容 |
|------|------|
| 本体 | [`licenses/THIRD_PARTY_NOTICES.txt`](../../licenses/THIRD_PARTY_NOTICES.txt)（Git に入れる生成物。`licenses/licenses.go` が `go:embed` する） |
| 載せるもの | 配布物に実際に入るものだけ。フォント（Sora・Noto Sans JP・JetBrains Mono の OFL 全文と各著作権表示。各 `@fontsource-variable/*` の `LICENSE` をそのまま）、アイコン（Iconoir の MIT 全文。`static/scripts/third-party/iconoir-LICENSE`）、フロントエンドのライブラリ（htmx・拡張 2 つ・Lit 一式・Tailwind CSS。`node_modules` の `LICENSE`）、Go の標準ライブラリと、Windows の本番ビルド（`-tags production`）にリンクされる Go のモジュール（モジュールの `LICENSE`・`COPYING`）。同じ本文は 1 つにまとめて、対象を並べる |
| 作り方 | `cd static && bun install --frozen-lockfile && bun scripts/third-party-notices.mjs`。`--check` を付けると、作り直した内容が Git の内容と同じかを確かめる（CI の frontend ジョブが走らせる。依存を足したのに表記を作り直し忘れると落ちる） |
| アプリ画面 | ホスト GUI の `GET /licenses`（`handler/gui/licenses.go`。全文を `<pre>` に出す。`Card` だけで組む）。設定の画面の末尾の 1 文から開く。リモート Web UI（tailnet）には出さない（`internal/router` のテストが 404 を検査する） |
| インストーラー | `build/windows/nsis/project.nsi` が `File "..\..\..\licenses\THIRD_PARTY_NOTICES.txt"` でインストール先（`$INSTDIR`）に置く。アンインストールは `RMDir /r $INSTDIR` で一緒に消える。`makensis` の出力（`File: "THIRD_PARTY_NOTICES.txt"`）で同梱を確かめた。Release の作成は CI（`nightly.yml`・`release.yml`）だけが行い、ここでは行わない（[配信](../operations/release.md)） |
| 更新の手順 | フォント・アイコン・JS のライブラリ・Go のモジュールを足す／上げるときは、`scripts/third-party-notices.mjs` の対象（フォントは `fonts`、ライブラリは `nodeLibs`）を更新して表記を作り直し、同じコミットに入れる。Go のモジュールは `go list -deps` から自動で拾う。`licenses/licenses_test.go` が、`static/package.json` の依存（フォント・htmx・Lit・Tailwind）が表記にあることを検査する |

### 8.7 案件ガイド（承認ダイアログ・操作中オーバーレイ。#131）

Ousiass 共通ガイド（brand-guide）に収載の無い 2 つの部品の寸法・配色を、**このプロジェクトの案件ガイド**としてここに定める（共通ガイドには書かない）。値はすべて §8.4 のトークン（`app.css`）だけを使い、ガイドに無い値・色を足さない。実装は下の「実装」の列の class・定数で、値が表と一致することを Go のテストが検査する（`TestApprovalDialogMatchesModalBody`・`TestOverlayColorsMatchAppCSS`・`TestOverlayOuterInkIsAContinuousRing`）。

**承認ダイアログ**（FR-H05。Wails の専用ウィンドウに出す OS ウィンドウ上のカード。`organisms.ApprovalDialog`・`ApprovalDone`・`ApprovalGone`）。確認モーダル（`molecules.Modal`。§8.4「部品・オーバーレイ（O）」）の本体と同じ形・影・見出し・ボタンの並びにする。

| 項目 | 値 | 実装 |
|------|----|------|
| ウィンドウ | 幅 440px 固定。高さは種類別（lease 340px・safety_check / judge_action 560px）。下地と外側の余白は `--bone`・16px（`--s-4`） | `app/wails_windows.go` の `approvalWidth`・`app/windows.go` の `approvalHeight*`、`layout.Dialog` の `bg-bone p-4` |
| カード（本体） | 角丸 `--r-xl` 16px（モーダル本体と同じ。確認モーダルは `rounded-xl`、brand-guide の `.modal` も `--r-xl`）、枠 1px `--line-soft`、地 `--surface`、影 `--shadow-modal`、内側の余白 24px（`--s-6`）、中身の縦の間隔 16px（`--s-4`） | `rounded-xl border border-line-soft bg-surface p-6 shadow-modal`・`space-y-4` |
| 題 | lg 18px・SemiBold・`--ink`（モーダルの題と同じ。見出しのタグは `h1`） | `text-lg font-semibold text-ink` |
| 項目名・値 | sm 14px。項目名は `--mute`、値は `--ink` | `text-sm text-mute`・`text-sm text-ink` |
| 詳細の枠（safety_check・judge_action） | 地 `--bone`・角丸 `--r-md` 8px・余白 16px・sm 14px・最大高さ 128px（あふれはスクロール） | `rounded-md bg-bone p-4 text-sm max-h-32` |
| 残り時間 | sm 14px・`--ink`。数字だけ Mono | `text-sm text-ink`・`font-mono` |
| ボタン | 右寄せ・間隔 8px（`--s-2`）・本文との間は 24px（モーダルの `mt-6` と同じ）。**拒否（サブ）が左・許可（主）が右**（モーダルのキャンセルが左・確定が右と同じ並び）。ボタンの形はモーダルと共通（`atoms.Button`） | `flex justify-end gap-2 pt-2`（`space-y-4` の 16px と合わせて 24px） |
| 許可・拒否後・失効後 | 同じカード（本文 base 16px・`--ink`） | `ApprovalDone`・`ApprovalGone` も `rounded-xl border border-line-soft bg-surface p-6 shadow-modal` |

**操作中オーバーレイ**（FR-H07。リースが保持されている間、全モニターの縁に出す。Windows の Win32 ネイティブウィンドウ（`app/wails_overlay_windows.go`）で、HTML・WebView2 は使わない（#86: 全面の WebView2 ウィンドウは透明が効かず真っ白になった）。つまり Templ・CSS ではなく、下の表の値を `app/overlay_layout.go` の定数と `overlayColorsFor`（`app.css` のトークンの 16 進を写したもの）で持つ）。色は枠・札とも不透明。装飾（色の強調・影・角丸・アニメーション）は無い。

| 項目 | 値 | 実装 |
|------|----|------|
| 枠の構成 | モニターの縁に沿う 2 重線。**外側が `--ink`、内側が `--bone`**（明るい壁紙でも暗い壁紙でも、どちらかの線が見える）。外側の線はモニターの縁からの輪で、角でも途切れない | `overlayOuterInk`（外側の範囲）・残りを内側の色で塗る |
| 枠の太さ | 合計 4 DIP = 外側 2 DIP + 内側 2 DIP（DPI に比例。100% で 4px、150% で 6px。最低 1px） | `overlayBorderDIP = 4`・`overlayOuterDIP = 2` |
| 札の位置・大きさ | 上端の中央。内側の余白は横 16 DIP・縦 4 DIP。幅の上限はモニター幅の 60%（超えた分は末尾を「…」） | `overlayLabelPadXDIP`・`overlayLabelPadYDIP`・`overlayLabelMaxWidthPercent` |
| 札の地・文字 | 地は `--surface`、文字は `--ink`。色の強調なし | `overlayColors.LabelBG`・`LabelText` |
| 札の文字の大きさ | sm 14 DIP（1 行目 SemiBold・2 行目 Regular）。フォントは Windows のシステムフォント（Segoe UI）。ネイティブウィンドウは同梱の Web フォントを使えない | `overlayFontDIP = 14`・`overlayFontFace` |
| アニメーション | なし（表示・非表示・文言の差し替えは即時） | — |

色（OS の「アプリのテーマ」に従う。ウィンドウを作るとき（リースを取って出すたび・モニター構成が変わったとき）に読み、保持者が変わるだけの文言の差し替えでは読み直さない。ウィンドウの下地色（§8.4）と同じ判定）:

| トークン | ライト | ダーク | 使う場所 |
|---------|--------|--------|---------|
| `--ink` | `#050505` | `#ffffff` | 枠の外側の線・札の文字 |
| `--bone` | `#f5f5f4` | `#141413` | 枠の内側の線 |
| `--surface` | `#ffffff` | `#1c1c1a` | 札の地 |

クリック透過・フォーカスを奪わない・最前面・キャプチャ除外（NFR-S06）と、枠・札を別々のウィンドウにして真ん中を覆わない構造（#86）は、この案件ガイドの対象外（見た目だけを定める）。実機での確認は実機スモーク（`docs/operations/smoke-windows.md` §4.12 の O1）。

## 9. テスト戦略

レイヤーごとに手法を使い分ける。HTMX のインタラクションは E2E でカバーする。CI は GitHub のランナー（`ubuntu-latest`）で動き対話デスクトップが無いため、E2E は偽の `platform` 実装で行う（[コンポーネント設計](../components/overview.md) §10）。偽の platform と偽の tailnet で OS 非依存になるため、Playwright は Linux のランナーで実行する（Chromium の導入が容易）。Windows 向けのコードは `GOOS=windows` の `go build` / `go vet` のクロスコンパイルで検査するだけで、Windows の実機は CI に使わない。実機スモークは手動のまま。Lit のテストと Playwright の E2E は、M2 の受け入れ条件には含めず、あとから CI の改善として足した（オーナーの決定。#64）。別ジョブ `e2e` で走る（下の「CI の手順」）。

| レイヤー | 手法 | 検証内容 |
|---------|------|---------|
| Go ハンドラ（GUI・リモート） | `httptest` + HTML アサーション | ページルートの `HX-Request` 分岐（フルページに `<html>` が有る / フラグメントに無い）、アクションルートが常にフラグメント、ステータスコード、`/api/v1` が JSON、ミドルウェアの拒否（Host / Origin / ヘッダー / 未登録 / キルスイッチ）、エラーのフラグメントの `data-error-code`、**すべての HTML レスポンス（エラーページ・キルスイッチの 503 を含む）に §7.1 の CSP ヘッダーが付くこと** |
| Templ | Go のテストで `Render()` → HTML 文字列のアサーション | **状態駆動レンダリング**: 権限・状態ごとに、押せないボタンが**描画されていない**こと（`CanRevoke = false` なら強制剥奪のボタンが HTML に無い）。キルスイッチ中は操作系が無い。**CSP 適合**: 描画した HTML に、`src` の無い `<script>`、`<style>`、`style=` 属性、`on*` 属性、`hx-on` 系の属性、`js:` 接頭辞、`hx-trigger` の `[...]` フィルターが無いこと |
| Lit（`<remo-screen-viewer>`・`<remo-live-voice>`〔#313。音声の変換 `audio.ts`〔16 bit PCM・24 kHz・リトルエンディアン・クリップ・線形補間の持ち越し〕、`capture.ts` は偽の取り込みに差し替え、`/live/voice*` は偽の `fetch`〕・`lib/ws.ts`・`lib/logger.ts`。#63・#64） | `@open-wc/testing` + `@web/test-runner`（ヘッドレス Chromium。`bun run test`） | タイルの描画（偽の WebSocket から画像を流す）、座標変換、連番の古いフレームの破棄、キーフレームでの置換、`lease.mine` による入力の有効・無効（`readonly` 属性が付いたままでも、`mine: true` の `lease` で入力が送られること）、フォーカスを失ったときの `up` 送信、再接続の方針（再接続しない閉じコード）、`remo:lease-changed` の発火 |
| E2E（#64） | Playwright（Chromium のみ。Linux の GitHub ランナー（`ubuntu-latest`）。`bun run e2e`） | **偽の `platform` と偽の tailnet（`Watcher` / `WhoIs` / `Listener` のテスト用実装）で起動したテスト専用のサーバー**（ビルドタグ `e2e`。本番のバイナリには含めない）に対して、リモートの Web UI を操作する: 未登録デバイスの待機ページ → ホスト側で許可 → ビューアの表示 → 操作権の取得 → クリックが偽の injector に届く（座標とボタンを検査）→ 強制剥奪 → キルスイッチ（ビューアの停止と、再読み込みの 503）。登録済みデバイスは許可なしでビューアが開く。**全ページ**（テストごとの全ナビゲーション）で CSP 違反が 0 件であること: `securitypolicyviolation` イベントと、Content Security Policy に触れるコンソールのエラーの両方を失敗とする（§7.1。監視が壊れていないことは、インラインのスクリプトを足して検出されることを確かめるテストで担保する） |
| GUI ルーターの E2E | `httptest` で足りる範囲に限る | Wails のウィンドウ自体（トレイ、承認ダイアログのウィンドウ、オーバーレイ）の動作は実機スモーク（コンポーネント設計 §10） |

テスト専用サーバーは tailnet の IP ではなくループバックで Listen するが、これは**テスト用のビルドタグ（`e2e`）に限る**（NFR-S01）。本番のビルドは常に tailnet の IP だけで Listen する（ChatGPT へのサインインの間だけ開く `127.0.0.1` の OAuth コールバック受信口を除く。NFR-S01・S21。tailnet 公開面ではなく、サインインしていないときは開かない）。

**テスト専用サーバーと E2E の構成（#64。オーナーの決定）**

- **入口**: `internal/app/e2e.go`（`//go:build e2e`。`app.RunE2E`）と、それを呼ぶ `cmd/puppet-remo-e2e/main.go`（同じタグ）。`go build ./...`（タグなし）はどちらも無視するので、本番のバイナリ（`cmd/puppet-remo`）には入らない。`app.New` で本物の service・ルーター・WebSocket を組み立て、OS 依存部は `platformtest` の偽物（入力は OS に注入せず記録するだけの `FakeInput`）にする。SQLite は一時ディレクトリに作り、SIGINT・SIGTERM での終了時に消す
- **偽の tailnet と Listener**: `internal/tailnet/e2e.go`（`//go:build e2e`）の `E2EWatcher`・`E2EWhoIs`（接続元のデバイスを切り替えられる）と `LoopbackListenFunc`。Listener は本物の `tailnet.NewListener` のままで、偽の Watcher が tailnet の IPv4（`100.64.0.1`）を報告し、Listener がそこへ Listen しようとするたびに、`app.Config.ListenFunc` がソケットだけを**同じポートの `127.0.0.1`** に差し替える（対象の絞り込み・再試行・状態の報告は本番と同じ）。偽の Watcher は `127.0.0.1` も報告する。ブラウザが送る Host（`127.0.0.1:<port>`）がリモートルーターの Host 検査（NFR-S02）を通るようにするため（Listener は loopback を Listen の対象にしない）。リモートルーターのポートは設定 `server.port` と同じ値（`-port`。Host 検査はこのポートだけを通す）
- **偽のデスクトップ**（#157。`internal/app/e2e_desktop.go`）: 偽アプリ（`platformtest.FakeApp`。T・メニュー・保存ダイアログ）・背景の偽ウィンドウ（昇格など）・偽のキャプチャを使い、`/desktop/*` の制御エンドポイント（別プロセスの窓・別プロセスのダイアログ・撮れないメニュー・T を閉じる・偽アプリの状態の読み取り）でシナリオを作る。**偽 platform で、Windows 実機の成立性ゲート（S1〜S3。実機未確認）の代わりにならない**ので、成功経路の試験名には `[偽 platform の成功経路。実機の代わりにならない]` を付ける。
- **制御エンドポイント**（ホスト側の操作と、偽の injector に届いた入力の読み取り）: **e2e ビルドだけ**にあり、リモートルーターとは別のソケット（`-control`）で、**loopback の IP リテラル（`127.0.0.1`・`::1`）にだけ bind する**（それ以外のアドレスは起動を拒否する。名前・`0.0.0.0` も不可）。loopback 以外の接続元は 403。認証は無い。ホスト側の操作は本物の経路を呼ぶ（DB の行を直接書かない）: `POST /requests/allow`（`HostAdmin.ApproveRequest`。承認モードは既定で自動許可）、`POST /lease/revoke`（`LeaseManager.Revoke`（ホスト））、`POST /killswitch`・`/killswitch/release`（トレイ・ホットキーと同じ経路）。ほかに `GET /ready`（リモートルーターの待ち受け開始で 200。Playwright の `webServer` が待つ）、`POST /identity?as=registered|unregistered`（偽の WhoIs）、`GET /requests`（保留中の接続要求）、`GET /lease`、`GET /inputs`（偽の injector が受けた入力。座標とボタン）、`POST /reset`（キルスイッチ解除・リース解放・クライアント削除・入力の記録の消去・未登録に戻す。各テストの先頭で呼ぶ）。loopback だけにバインドすること・非 loopback の接続元の拒否・loopback 以外の `-control` の拒否は、Go のテスト（`-tags e2e`）で検査する
- **Playwright**: Chromium のみ。設定は `static/playwright.config.ts`。`webServer` が `go build -tags e2e` でテスト専用サーバーをビルドして起動し（`go run` は SIGTERM を子へ渡さず一時ディレクトリが残るため、ビルドしてから実行する）、`GET /ready` を待つ。状態は 1 つなので直列（`workers: 1`）。固定時間の待機は使わない（自動待機・web-first アサーション・`expect.poll`）。`static/dist`（`bun run build`）を配信する
- **Chromium の導入**: `PLAYWRIGHT_BROWSERS_PATH=$RUNNER_TEMP/ms-playwright`（ジョブ専用の領域）へ `bunx playwright install --with-deps chromium` で入れる。`--with-deps` はブラウザに要るシステムのライブラリを入れる（ubuntu-latest は sudo を使える）。手元では `--with-deps` を付けない（`task frontend:browsers`）

**CI の手順**（すべて Linux の GitHub ランナー（`ubuntu-latest`）。ジョブは `go`・`windows-cross`・`frontend`・`e2e`・`lint`）: `go` ジョブ: gofmt → `go build` / `go vet` → import 規則 → `go test`。`windows-cross` ジョブ: `GOOS=windows` の `go build` / `go vet`（と import 規則）。`frontend` ジョブ: bun の導入（`./.github/actions/setup-bun`。sudo 不要、版と SHA-256 は `scripts/ci/install-bun.sh` に固定）→ `templ generate` の差分チェック → `bun install --frozen-lockfile` → フロントエンドのビルド（`bun run build`）→ TypeScript の型検査（`bunx tsc -p .`）→ 本番ビルド（Windows 向けを含む）→ 同梱した `dist` のテスト。`e2e` ジョブ（#64。`frontend` とは別ジョブ。Lit のテストも Chromium が要るのでここで走らせる）: bun の導入 → `bun install --frozen-lockfile` → `bun run build` → E2E の型検査（`bunx tsc -p e2e`）→ `bunx playwright install chromium` → Lit のテスト（`bun run test`）→ `go build -tags e2e` / `go vet -tags e2e` → テスト専用サーバーの Go のテスト（`go test -tags e2e`）→ Playwright の E2E（`bun run e2e`）。templ はこのジョブでは再生成しない（コミット済みの `_templ.go` を使う。差分は `frontend` ジョブが検査する）。`lint` ジョブ: golangci-lint（Linux と `GOOS=windows`、`-tags e2e`）。手元では `task frontend:test`・`task test:e2e`・`task e2e`（`task ci` に含む）。

## 10. 要件とのトレース

| 要件 | 担当 |
|------|------|
| FR-W10〜W14（ウィンドウの一覧・グループ表示・停止と再開。#157。実機未確認） | `organisms/window_picker.templ`、`<remo-screen-viewer>` の `target` バナー（§6.2）、`handler/remote`（`GET /viewer/windows`・`POST /viewer/target`）、`internal/ws`（`target.go`） |
| FR-LV08〜LV12・FR-H14・FR-W15（ライブ操作の画面と声。#313） | `pages`（`live.templ`。ホスト GUI は声のカードつき、リモートは `RemoteLive` で `data-voice-reason="host_only"`）、`organisms`（`live.templ`: 開始・追加の指示・停止・パネル・声のカード）、`liveview`（両ハンドラが共有する写しと失敗の文言）、`handler/gui`（`live.go`）、`handler/remote`（`live.go`）、`<remo-live-voice>`（§6.5。ホスト GUI だけ）、`middleware`（`permissions.go`。`Permissions-Policy`） |
| FR-W01〜W09（Web UI） | `pages/remote`、`organisms/remote`、`<remo-screen-viewer>`、`handler/remote` |
| FR-H02〜H11（ホスト GUI） | `pages/gui`、`organisms/gui`、`handler/gui`（`GET /poll`）。M1 のダッシュボードは状態表示・キルスイッチ・接続要求・クライアント管理まで。GUI の強制剥奪ボタンは M2 で実装した（`organisms.LeasePanelBody` の `CanRevoke`。`POST /lease/revoke`）。実行中のエージェントタスクのパネルと中断ボタンは M4 で実装した（`organisms.RunningTasksPanel`・`organisms.TaskStatus`。`POST /tasks/{id}/cancel`。`GET /poll` の `rev_tasks`）。タスク画面（`/tasks`・`/tasks/{id}`。FR-H10）は `pages.Tasks` / `TaskDetail`・`organisms.TaskList` / `TaskDetail` |
| FR-G25〜G40（ChatGPT のプラン経路・Codex 経路の GUI。#49・#247） | `organisms`（ChatGPT のカード `#chatgpt-card`・Codex 経由のカード `#codex-card`・接続方式の選択・確認モーダル 3 種〔API キーへの切り替え、公式の解除、Codex のサインアウト〕・初回の確認）、`handler/gui`（`/agent/chatgpt/*`・`/agent/codex/*`・`/agent/connection*`）、`GET /poll`（`rev_chatgpt`・`rev_codex`）。リモートの UI には作らない |
| FR-H12（起動許可アプリ。M1.5。起動の方式と拒否リスト。#88） | `pages`（`apps.templ`。設計の `pages/gui`）、`organisms`（`app_list.templ`・`app_form.templ`・`app_launch_mode.templ`〔`LaunchModePanel`・`DeniedSection`〕。設計の `organisms/gui`）、`handler/gui`（`apps.go`: `/apps`・`/apps/pick-file`、`apps_launchmode.go`: `/apps/mode`・`/apps/denied*`）、`atoms`（`textarea`）、`molecules`（`modal`・`form_field`）。リモートの UI には作らない |
| FR-H03・H04・H05・S05（承認モードと承認ダイアログ。M3・#68） | 接続要求の許可フォーム（`organisms.ConnectionRequestList`）の承認モード（常時承認（既定）・初回のみ承認・自動許可）、クライアントのカード（`organisms.ClientCard`）の承認モードの選択（`hx-patch`・`change` で送信。`approved_at` が NULL に戻る）と「初回のみ」の承認済み（日時）・未承認の表示・「承認を取り消す」（`POST /clients/{id}/approval/reset`。確認モーダルは挟まない）、承認ダイアログ（`pages.ApprovalDialog`・`organisms.ApprovalDialog`・`organisms.ApprovalRemaining`・`layout.Dialog`。サイドバー・ヘッダー・ポーリングの無い簡素な外枠） | `handler/gui/approvals.go`（`/approvals/{id}`・`allow`・`deny`。`gui.Deps.Approval`）。許可 / 拒否のボタンは `hx-disabled-elt="#approval-actions button"` で二重送信を防ぐ。表示する文字列はクライアント名・種別・要求の内容・残り時間だけ。`internal/router/internal/guidemo`（`-lease pending_approval`）で承認待ちとダイアログを確認でき、スクリーンショットは `docs/screenshots/m3/` |
| FR-L07（承認待ち。M3・#67） | `lease_panel` に `pending_approval` の表示（「承認待ち: <名前>（種別）」。本人には「ホストの承認を待っています」）。承認待ちの間は取得・解放・強制剥奪のボタンも `#viewer-ops` も出さない | リモートの `ViewerLeasePanel` と GUI のダッシュボードの `#lease`（`LeaseDisplay`）は、`view.ViewerLease.Pending`・`PendingMine` / `view.Lease.Pending` で承認待ちを描く（`molecules.LeasePendingBadge`）。`data-lease-state="pending_approval"`。GUI は強制剥奪のボタンを `held` のときだけ出す現行の動きのまま（承認待ちの剥奪は docs に無い）。拒否・タイムアウトは `POST /viewer/lease/acquire` の 403 `approval_denied`・408 `approval_timeout` のインラインアラート（`HX-Retarget: #alert-root`）。`<remo-screen-viewer>` は `state !== "held"` を入力無効として扱う |
| FR-L06（強制剥奪。M2） | `lease_panel`（リモート・GUI）の状態駆動レンダリング。GUI のリースパネル（`#lease`）は M2 から `CanRevoke`（他者の `mcp` / `web` が保持中）のときだけ強制剥奪のボタンを描画する。リモートの `lease_panel` は別の子 Issue |
| NFR-S02・S03（Host / Origin、カスタムヘッダー） | `middleware`、`layout` の `hx-headers` |
| NFR-S06（自己保護） | ビューアに自ウィンドウが写らない（キャプチャ除外）。GUI に AI の入力が届かない（InputGuard） |
| NFR-P02（表示遅延） | ビューアの描画方式（§6.2）、`lib/ws.ts` |
| NFR-S19（CSP）・NFR-S24（`Permissions-Policy`。#313） | `middleware/csp`、`middleware/permissions`（`PermissionsPolicy`。GUI は `microphone=(self)`、リモートは `microphone=(), camera=(), geolocation=()`）、`layout`（外部スクリプトのみ）、`static/src/app/htmx-config.ts`、§7.1 の規約を検査する Templ・ハンドラ・E2E のテスト |

## 11. 実機で検証する事項

設計上の決定事項はすべて確定済み（§2・§6〜§9）。ここには、Wails の WebView や実機のブラウザでなければ確認できない**検証項目**だけを置く。結果が想定と異なった場合は、該当の節（括弧内）を改訂する。

| 項目 | 検証内容 |
|------|---------|
| Wails の GUI での CSP とオリジン（§7.1・§8.3） | 本番と `wails3 dev` それぞれで、WebView の実際のオリジン（開発時は開発サーバーのポート）に対して `'self'` が効き、GUI の全ページで CSP 違反が出ないこと。Wails が HTML にインラインのスクリプト・スタイルを注入しないこと。`/wails/runtime.js` が同一オリジンで読み込まれること |
| `wails3 dev` の起動（§8.3） | `frontend:dev` の esbuild `serve` が、`FRONTEND_DEVSERVER_URL` のホスト・ポートで待ち受け、preRun の確認（500 ms × 10 回）を通過すること。その状態で WebView が GUI ルーター（Gin）のページを表示すること |
| GUI の WebView でのクリップボード（§7） | トークンのコピーボタンで `navigator.clipboard.writeText` がクリック内で成功すること。失敗したときにフォールバック（全選択 + Ctrl+C の案内）が表示されること |
| ブラウザでの WebSocket と CSP（§7.1） | `connect-src 'self'` が、利用するブラウザ（Chromium 系、Firefox、Safari）で同一オリジンの `ws://<tailnet IP>:<port>/ws/screen` を許可すること（Web UI は `ws:`。tailnet の通信は WireGuard で暗号化されるため `wss:` は使わない） |
| GUI の `GET /poll`（§5.3）の WebView での更新 | ダッシュボード・接続要求のページを開いたまま、tailnet 側から接続要求を作る・キルスイッチを発動する・セッションを張る操作を行い、約 3 秒以内に一覧・バッジ・ヘッダー・パネルが再読み込みなしで更新されること。入力中の許可フォーム（表示名・チェックボックス）がポーリングで消えないこと。**決定済み**: Wails v3.0.0 の Windows の AssetServer は応答を本文の完了までバッファし、`http.Flusher` を持たないため（`internal/assetserver/webview/responsewriter_windows.go` で確認）、SSE（`GET /events`）は WebView に届かない。ポーリングを採用した（`docs/operations/smoke-windows.md` §4.3 W3） |
| ライブ操作の声（#313。§6.5・FR-LV08〜LV12。**Windows 実機未確認**。[実機スモーク](../operations/smoke-windows.md)「ライブ操作」） | Wails の WebView2 で、声のカードの開始ボタンから `getUserMedia` が動き（許可のプロンプト・許可の記憶・Windows のマイクのプライバシー設定）、`Permissions-Policy: microphone=(self)` で許可されること。AudioWorklet（`/static/js/live-voice-worklet.js`）が Wails の GUI オリジンで CSP 違反なく読み込めること。100 ms ごとの `POST /live/voice/:id/audio` と 300 ms ごとの `GET /live/voice/:id` が WebView 内で詰まらないこと。tailnet のブラウザの `/live` に声のカードが出ず、`data-voice-reason="host_only"` の理由が出ること |

## 12. M1 実装での差分

M1 はホスト GUI（GUI ルーター）だけを作る。本書にあって M1 に無い・異なる点は次のとおり。

| 項目 | 設計 | M1 の実装 |
|------|------|----------|
| リモートの UI（§1.3・§3・§6） | Web UI（`/viewer`）、Lit の `<remo-screen-viewer>`、`lib/ws.ts`、`handler/remote`、`organisms/remote`・`pages/remote` | Web UI のページ・ハンドラは M2 の #62 で作った（`/`・`/viewer`・リース・設定・クリップボード・ショートカット・待機ページ。API 仕様 §4.2・§7.5）。`<remo-screen-viewer>`・`lib/ws.ts`・`lib/logger.ts`・`src/components/` は #63 で作った（esbuild が `dist/js/screen-viewer.js` を出し、レイアウトが読み込む。`screen-viewer/` は `remo-screen-viewer.ts`・`protocol.ts`（メッセージ・バイナリフレームの復号）・`input.ts`（座標・ホイール・キーの変換））。Lit のテスト（`src/**/*.test.ts`・`web-test-runner.config.mjs`）と `e2e/`（Playwright）は、M2 の受け入れ条件ではなく、あとから CI の改善として #64 で足した（下の「ビルドと CI」） |
| `internal/web` の構成（§3） | `organisms/{gui,remote}/`・`pages/{gui,remote}/`、`handler/{gui,remote}/`、`layout/{gui,remote}` | `organisms/`・`pages/` は平ら（`gui/` / `remote/` のサブディレクトリを作らない。ビューアは `organisms/viewer_*.templ`、待機・エラーは `pages/remote_notice.templ`、ページは `pages/viewer.templ`）。`handler/gui/` と `handler/remote/`（M2。偽の依存は `handler/remote/remotetest/`）。`layout/` は `gui.templ` と `remote.templ`（`Remote` がビューアの外枠、`RemoteNotice` が待機・拒否・失効・ミドルウェアのエラーの簡素な外枠）。`webtest/`（ハンドラのテスト補助）と `handler/gui/guitest/`（偽の service）を追加した。`view/` は設計どおり（ビューアは `Viewer`・`ViewerToolbar`・`ViewerLease`・`ViewerOps`・`KeyMenuItem`・`RemoteError`）。アトムは `alert`・`badge`・`button`・`checkbox`・`input`・`select`・`spinner`・`textarea`・`toast`、モレキュールは `card`・`form_field`・`lease_badge`・`modal`・`status_pill`・`token_reveal` |
| リモートのリースパネル・ビューアの組み立て（§4.3・§6.2） | `lease_panel`・`viewer_toolbar`・`clipboard_panel`・`key_menu` の各 organism を `<main id="viewer-root">` に並べる | `ViewerLeasePanel`（`#lease-panel`。`remo:lease-changed from:#viewer-root` で `GET /viewer/lease` を再取得して `outerHTML` で差し替える）・`ViewerToolbar`（`#viewer-toolbar`。`change` で `POST /viewer/settings`、422 は `hx-target-422="this"`）・`ViewerOps`（`#viewer-ops`。操作権を持つときだけ `ClipboardPanel` と `KeyMenu` を描画し、リース系の応答に OOB で添えて更新する）・`ViewerRoot`（`<remo-screen-viewer>` を HTMX の対象の外に置き、`readonly` は描画時の操作権の有無）。エラーはホスト GUI と同じく `HX-Retarget: #alert-root` のインラインアラート。スライダー（画質・FPS）の横の数値と充填（`--_v`）は `app.ts` が `input` イベントで追従させる（読み込み時と `htmx:load` でも充填を合わせる） |
| GUI のページ・ハンドラ（§3） | dashboard・requests・clients・tokens・approvals・tasks・agent・audit・settings・update・poll・events | M1 は dashboard・requests・clients（詳細とトークン）・settings・poll・events・killswitch のみ（API 仕様 §7.5）。M1.5 で apps（起動許可アプリ。`handler/gui/apps.go`）を足した。監査（`handler/gui/audit.go`。`/audit`・`/audit/{id}`・`/audit/{id}/thumbnail`）は M3 の #72 で足した。設定は M3 の #73 で監査ログ・更新のグループを足した。承認（approvals。M3・#68 で実装。`handler/gui/approvals.go`。M4 で `safety_check`・`judge_action` の表示を足した）・タスク（`handler/gui/tasks.go`。M4）・更新（M3・#74）は実装済み。エージェント設定（`handler/gui/agent.go`。`/agent`・API キーの登録と削除）は M4 の #19 で足した。 |
| ホスト GUI の更新（§5.3） | `GET /poll`（本書のとおり） | 同じ。`GET /events`（SSE）は残すが GUI は購読しない。`htmx-ext-sse` は `static/package.json` に入れて `dist/js/sse.min.js` へコピーするが、レイアウトは読み込まない（未使用。ビルドの対象としては残る） |
| `static/package.json`（§8.2） | `lit`・`htmx-ext-*`・`@open-wc/testing`・`@web/test-runner`、`test` スクリプト | 依存は `htmx.org`・`htmx-ext-response-targets`・`htmx-ext-sse`・`lit`（#63。版は固定）、開発依存は `tailwindcss`・`@tailwindcss/cli`・`esbuild`・`typescript`・`concurrently`に、テストの `@open-wc/testing`・`@web/test-runner`・`@web/test-runner-playwright`・`@web/dev-server-esbuild`・`@types/mocha`・`@playwright/test`（#64。版は固定。`playwright` は 1 つの版だけ）を足した。スクリプトに `clean`（`build` の先頭で `dist` を消す）、`test`（Lit のテスト。`web-test-runner`）、`e2e`（Playwright。`bun --bun playwright test`）を足した。esbuild のエントリーは `src/app/` の 2 ファイルと `screen-viewer`（`src/components/screen-viewer/remo-screen-viewer.ts` → `dist/js/screen-viewer.js`。ES モジュール）。`define` の `__DEBUG__`（`--watch` のとき true）で、`lib/logger.ts` の本番のログをエラー・警告だけにする |
| 開発タスク名（§8.3） | `frontend:dev` | 同じ。GUI の見た目の確認用に `task gui:demo`（`internal/router/internal/guidemo`。偽の service を loopback で配信）を足した。スクリーンショットは `docs/screenshots/m1/` |
| ビルドと CI（§8・§9） | Playwright の E2E・Lit のテスト | M1 の CI は Go のビルド・vet・lint・test・import 規則・templ 生成の差分・フロントエンドのビルド。Lit のテストと E2E（Playwright）は、M2 の受け入れ条件ではなく、あとから CI の改善として #64 で別ジョブ `e2e` に足した（オーナーの決定。Chromium は `PLAYWRIGHT_BROWSERS_PATH=$RUNNER_TEMP/ms-playwright` へ `playwright install --with-deps chromium`。§9）。型検査（`bunx tsc -p .`）とビルドで `<remo-screen-viewer>` を検査する（`e2e/` は `bunx tsc -p e2e`）。Windows 実機の確認は [`docs/operations/smoke-windows.md`](../operations/smoke-windows.md) の手動手順 |

## 改訂履歴

| 版 | 日付 | 変更内容 | 変更理由 |
|---|------|---------|---------|
| 1.0 | 2026-10-29 | 初版作成（`overview.md` の「HALT の適用」から詳細を分離） | HALT の規約を 1 か所に集約する |
| 1.1 | 2026-10-29 | CSP（§7.1）を新設。ホイールの単位をノッチに確定（§6.2）。トークンのコピーの方式を確定（§7）。`wails3 dev` の `FRONTEND_DEVSERVER_URL` に関する記述を、ソースで確認した事実（`WAILS_VITE_PORT` での待ち受けが必須、カスタム Handler は転送されない）に訂正し、`frontend:dev` を esbuild の `serve` に確定（§8.3）。Playwright を ubuntu の別ジョブに確定（§9）。静的ファイルのキャッシュ・`lib/api.ts` を作らないことをユーザー承認済みとして確定（§2）。htmx の版の固定手順を明記（§8.1）。§11 を実機で検証する事項だけに改めた | 未決事項の決定 |
| 1.2 | 2026-10-29 | PR #2 のレビュー対応: §10 のトレースに、M1 のダッシュボードの範囲（強制剥奪ボタンは M2、`task_panel` と中断ボタンは M4）を明記 | M1 の実装者が迷わない仕様にするためのレビュー指摘の解消 |
| 1.3 | 2026-10-30 | GUI の実装（#12）に合わせて §8.3 に開発ビルドの `dist` の探し方とビルド ID の算出を追記 | 実装で確定した事項の反映 |
| 1.4 | 2026-10-30 | ホスト GUI の状態の更新を SSE から `GET /poll` のポーリング（3 秒ごと・OOB・版の隠し入力）に変更し、`sse` 拡張をレイアウトから外した（§1・§2・§5.3・§5.5・§11）。`GET /events` は残す | Wails v3.0.0 の Windows の AssetServer が `AssetOptions.Handler` の応答をバッファし、SSE が WebView に届かないため（#12） |
| 1.5 | 2026-10-30 | 開発タスク名を実在する `frontend:dev` に訂正（`dev:frontend` は誤り）。`hx-boost` のリンクの `hx-target-error` と、トークン表示の `hx-history="false"` を追記（§5.5・§7） | 実装のレビュー指摘（エラーページが表示されない・トークンの平文が履歴に残る）の反映 |
| 1.6 | 2026-10-30 | §9 の CI の記述を、`windows-latest` と Windows のジョブ・ubuntu のジョブから、Linux のセルフホストランナーと `GOOS=windows` のクロスコンパイルに更新。Lit のテストと Playwright は M2 と明記 | CI をセルフホストの Linux ランナーに統一（オーナー決定） |
| 1.7 | 2026-10-30 | §12「M1 実装での差分」を新設（リモートの UI・Lit・E2E が M2、`internal/web` の構成、GUI のページ、`htmx-ext-sse` の同梱と未使用、`static/package.json`、`gui:demo`・スクリーンショット・スモーク手順）。§3 のハンドラの依存規則に `tailnet` を追記 | M1 の実装との差分の文書化（オーナー決定） |
| 1.8 | 2026-10-30 | 起動許可アプリの画面（M1.5。FR-H12）を追加: §3 のディレクトリ構成（`apps`・`app_list`・`app_form`）、§5.4 のファイル選択のパターン（`hx-post="/apps/pick-file"`）、§5 の画面の方針（フォーム・注意書き・削除の確認・`/poll` の対象外・パスはホスト GUI だけに出す）、§10 のトレース | M1.5 の仕様追記（#16。オーナー決定 8 件） |
| 1.9 | 2026-10-30 | 起動許可アプリの画面の実装（#23）に合わせて、§5.4 のファイル選択の `hx-target` と `form_id`、§5 の `/apps` の応答（フラグメント・OOB・422・409）と構成、§10 のトレース、§12 のアトム（`textarea`）・ページを追記 | #23 の実装との整合 |
| 1.10 | 2026-11-01 | フロントエンド（`static/`）のパッケージマネージャを npm から bun に変更（§8.1・§8.2・§8.3・§9）。ロックファイルは `package-lock.json` から `bun.lock`、スクリプトは `bun run`・`bunx`、CI は `bun install --frozen-lockfile`。runner への bun の導入手順（sudo なし）を CI の中に持つ | TS/JS のパッケージマネージャは bun に固定する方針（#42） |
| 1.11 | 2026-11-01 | §5.4 に接続要求の履歴（「未処理」「履歴」のタブと、1 ページ 20 件のページ送り。固定の件数のページ分けを選んだ理由と `hx-get` の差し替え）を追加 | #44 |
| 1.12 | 2026-11-01 | §5.4 にログ画面（サイドバーの「ログ」。レベルの絞り込みと 1 ページ 50 件のページ送り、`#app-log` の差し替え、ファイルを開くボタンを持たない理由）を追加 | #45 |
| 1.13 | 2026-11-01 | §10 のトレースの GUI の強制剥奪ボタン（M2。`CanRevoke` のときだけ描画、`POST /lease/revoke`）を実装に合わせて更新 | #58 |
| 1.14 | 2026-11-01 | §12 に Web UI（`/viewer`。`handler/remote`・`layout/remote`・`organisms/viewer_*`・`pages/viewer`・待機・拒否・失効のページ）の実装と、`<remo-screen-viewer>` の成果物は #63 が出すこと、`app.ts` のスライダーの数値の追従を追記 | #62 |
| 1.15 | 2026-11-01 | §6.2 に IME とキー入力を受ける見えない入力要素、§6.4 に再接続の試行の数え直しを追記。§12 の差分表（`lit`・`lib/ws.ts`・`lib/logger.ts`・`components/`・esbuild のエントリー・Lit のテストと E2E を作らないこと）を更新 | #63 |
| 1.16 | 2026-11-01 | §6.2 の `readonly` を初期描画のヒントに限定し、入力の有効・無効は WebSocket の `lease`（`mine`）だけで決めると明記（操作権の取得後も `readonly` が残って入力が送られない不具合の修正） | #63 |
| 1.17 | 2026-11-01 | §6.2 の `remo:error` のトーストを、`code` から日本語にする（文言は HTMX のアクション失敗と揃え、表に無い `code` はサーバーの `message`。WebSocket の契約は変えない） | #63 |
| 1.18 | 2026-11-02 | §5.4 に監査ログ画面（`/audit`。絞り込み・「次へ」・詳細・サムネイル）、§12 の差分表の GUI のハンドラに `audit` を足した | #72 |
| 1.19 | 2026-11-02 | §5.4 に設定画面の監査ログ・更新のグループ（平文の注意書き・`audit.record_text` の警告・バイト単位の入力・`update.apply_mode` の選択）、§12 の差分表の GUI のハンドラに設定の M3 の項目を追記 | #73 |
| 1.20 | 2026-11-02 | §4.3 の `Can*` に承認待ちの扱い、§6.2 の「入力が有効」に `state: held` の条件、§12 に FR-L07（承認待ちのリースパネル・ダッシュボード）の実装を追記 | #67 |
| 1.21 | 2026-11-02 | §5.3 の `approval`・`approval-closed` と承認ダイアログの残り時間・`closeWindow`、§12 に FR-H03・H04・H05・S05（承認モードの選択・取消、承認ダイアログ）の実装を追記 | #68 |
| 1.22 | 2026-11-02 | §5.4 に更新画面（`/update`。#74）と、設定画面の更新のチャネル（`update.channel`）を追記 | #74 |
| 1.23 | 2026-11-02 | §5.4 にエージェント設定画面（`/agent`。#19）: 2 つの同意・伏せ字の入力欄（`atoms.SecretInput`）・キーのパネルと確認モーダル・`#agent-sections` の差し替え。§12 のトレースの GUI のページに `agent` を含める | #19 |
| 1.24 | 2026-11-02 | §10・§12 の `task_panel` と中断ボタン、タスク（`/tasks`）、承認ダイアログの `safety_check`・`judge_action` を M4 の実装（`TaskStatus` の共有部品・`#running-tasks` の `rev_tasks`・`approvalTexts`）に更新 | #19（M4 ホスト GUI・タスク） |
| 1.25 | 2026-11-02 | §4.3 に保持者 `agent` のときのタスクの要約（`TaskSummaries`・`view.ViewerTask`。指示・最終回答は出さない） | #19 のレビュー指摘（FR-W08） |
| 1.26 | 2026-11-02 | §5.4 の表に、狭い幅（`md` 未満）でサイドバーを本文の上に積むレイアウトを追記 | #51 |
| 1.27 | 2026-11-02 | §5.4 のログ画面に「ログフォルダーを開く」ボタン（`POST /logs/open-folder`。`hx-swap="none"` とトースト。開く場所は `app.LogReader` が固定し、パスを引数にしない）を追記。「フォルダーを開くボタンは持たない」を改めた | #54 |
| 1.28 | 2026-11-02 | §9 の Lit のテストと Playwright の E2E を実装に合わせて確定: M2 の受け入れ条件には含めず CI の改善として別ジョブ `e2e` で足す（Lit のテストも同ジョブ）、テスト専用サーバーの入口（`internal/app/e2e.go`・`cmd/puppet-remo-e2e`・`internal/tailnet/e2e.go`。いずれもビルドタグ `e2e`）、e2e ビルドだけの制御エンドポイント（loopback の IP リテラルにだけ bind）、Chromium の導入（`PLAYWRIGHT_BROWSERS_PATH`・`--with-deps` なし・sudo なし）。§3・§12 の差分表を更新 | #64（オーナーの決定） |
| 1.29 | 2026-11-02 | §9 の CI の実行環境を、セルフホストの Linux ランナーから GitHub のランナー（`ubuntu-latest`）に変更。Chromium は `--with-deps` 付きで導入 | 組織の runner グループがセルフホストの runner を公開リポジトリに許可しないため、リポジトリの公開に備える（オーナー決定） |
| 1.30 | 2026-11-02 | §5.4 に、エージェント設定画面の ChatGPT のプランのカード（状態駆動の表示・サインイン / 解除 / 使用量の管理 / 再開 / API キーへの切り替えの確認モーダル・初回の確認・`/poll` での反映）と、§10 のトレースを追記。設計のみ | #49 |
| 1.31 | 2026-11-02 | §9 の「tailnet の IP だけで Listen する」に、サインイン中だけ開く `127.0.0.1` のコールバック受信口の例外を追記 | #49（レビュー指摘） |
| 1.32 | 2026-11-05 | Ousiass 共通デザインガイドへの準拠（#90〜#95）: §8.5 を新設（トークン・フォント・形・アイコン・モーション・部品）、§6.3 のダークモードの実装、§5.2・§5.6 のエラーをトーストからインラインアラート（`#alert-root`）へ、強制剥奪の確認モーダル、§8.1・§8.2 のフォントのビルド | #90〜#95（ousiass-design-check） |
| 1.33 | 2026-11-05 | §8.5 のデザインガイドの適用の再点検（iter-2）: 常設の注意書きを `atoms.Notice`（アイコン + 本文色）に、表の日時の列を Mono に、フォームの間隔・余白スケール・角丸・ガターを揃えた。§5.4 の狭い幅のレイアウトを、ハンバーガー + 左ドロワーに変更（#51 の「本文の上に積む」を置き換え）。ページ送りの高さ 36・通知バッジ数・`.link` | #96・#97・#98・#100 |
| 1.34 | 2026-11-05 | §8.5 のデザインガイドの適用（#101〜#105）: 状態メッセージは `atoms.Notice`（状態色の文字だけの段落をやめる）、`FormField` の補足は 1 文だけ `text-xs text-mute`、2px などスケール外の余白の禁止（`spacing_scale_test.go`）、ビューアの接続オーバーレイにアイコン・スピナー・フェード、タスクの中断は確認モーダル、入力の disabled は opacity .5 | #101・#102・#103・#104・#105 |
| 1.35 | 2026-11-05 | §8.5 のデザインガイドの適用（#117・#118）: 見出しをサイズスケールに対応（カード・セクションの h2 は `text-2xl`・項目の h3 は `text-xl`・モーダルの見出しは `text-lg`）、ポート番号とトークンの平文を Mono（`atoms.InputProps.Mono`）、確認モーダルのスクラムのガター、フォームの項目間 16・ラベル→入力 8・カード内のまとまり同士 24・入れ子のパネルの padding 16 | #117・#118 |
| 1.36 | 2026-11-05 | レビューの指摘の反映（#128）: §5.6 に、確認モーダルの確定が失敗したときの扱い（失敗の応答にもモーダルを閉じる OOB を添える）と、アラートを表示領域に寄せる動作を追記。ミドルウェアの拒否のフラグメントにも `HX-Retarget: #alert-root` を付ける。§5.4・§10・§12（更新・ログ・アプリ・承認待ち・ビューアのエラー）と §5.2（Web の強制剥奪はトーストを返さない）の「トースト」を、エラーのインラインアラートに直す。§3 のディレクトリ構成に `atoms/range`・`molecules/empty_state`・`@fontsource-variable/*` を追加。§8.3 と §8.5 の順を直し、§8.5 を §8.4 に振り直す（§8.5 を指す過去の改訂履歴の行は当時の番号のまま） | #128 |
| 1.37 | 2026-11-05 | レビューの指摘の反映（#128）: §5.6 の確認モーダルを閉じる OOB は確定（GET 以外）の失敗の応答にだけ添える。`showErrorAlert` の同文言の抑止（退出中を除く）と、`clearWithFade` がフェード中の新しい子を残す動作を追記 | #128（レビュー指摘） |
| 1.38 | 2026-11-06 | スライダー（`atoms.Range`）をガイドの見た目にした（O11）: `app.css` の `input[type="range"]` でトラック・つまみ・フォーカスを明示し、Blink の充填は `app.ts` が `--_v` で更新する（§8.4・§12） | #134 |
| 1.39 | 2026-11-06 | デザインガイドの適用の再点検（#126・#127・#134〜#147。§8.4）: 監査・タスク・更新パネルの詳細表示の日時・ID・所要時間・件数の値を Mono（#126）。API キー・クリップボードの送信フォームの項目間 16px、アラートの閉じるボタンをゴーストのアイコンボタンに（#127）。ボタン列の間隔と項目名・値の行間を 8px に（#135）、操作権パネルとダッシュボードのリンク行を `gap-2` に（#137）、更新パネル・アラート・注意書き・引数列挙の間隔（#146）、一覧画面の絞り込み・表・ページ送りの縦の間隔を `space-y-4` に（#147）。`--mute` をライト `#6b6b6e`・ダーク `#8b8b8e` に分離し、基準コミットを `73d8cf6` に更新（#136）。接続要求タブの選択中の下線がタブ列の罫線に重なる `-mb-px`（#138）。補助テキスト内の `<code>` チップの文字色を `text-ink` にして AA を満たす（#139）。ダークの暗幕を `--bone` 系に、状態色の枠・地をガイドの式（`in srgb`）の `-line`・`-wash` に（#140）。モーダルの影の色をガイドの 1 値（0.06）に、ダークの再定義を削除（#141）。チェックボックスのチェックと select の矢印を Iconoir の SVG（data URI。`--icon-check`・`--select-arrow-light/dark`）に（#142）。`ConfirmModal.Destructive` で確定ボタンを破壊的な操作だけ危険に、チェックボックス・スライダーの disabled を opacity .5 に（#143）。ビューア（`:host(:focus-within)`）とチェックボックス（`--ring` 3px）のフォーカス表示、危険ボタンの混色（#144）。スピナーの回転を `--spinner-duration`（0.9s）に統一（#145） | #126・#127・#134〜#147 |
| 1.40 | 2026-11-03 | §5.4 の起動許可アプリ画面（`/apps`）に、起動の方式のパネル（ホワイトリスト〔既定〕/ ブラックリスト。切り替えの確認モーダル）と拒否リストのセクション（パス / 実行ファイル名・200 件・注意書き）、ルートの応答（`PUT /apps/mode`・`/apps/denied*`。ホスト GUI のルーターだけ）、§10 のトレースを追記 | #88 |
| 1.41 | 2026-11-08 | develop（#88。起動の方式のパネルと拒否リスト）と main（デザインガイド準拠 #90〜#95・#105）の合流: `LaunchModePanel`・`DeniedSection` を、色・余白・角丸・見出しをデザイントークン（`border-border`・`bg-surface`・`text-ink`・`text-mute`・`atoms.Notice`・`molecules.EmptyState`）に合わせた。`data-*` と文言は変えない。確認モーダル 2 つ（ブラックリスト方式への切り替え・拒否リストから外す）の確定ボタンは #143 の `Destructive`（危険色）にする（develop のモーダルは常に危険色だったので見た目を保ち、起点の `ButtonDanger` と色を合わせる） | #160 の競合解消 |
| 1.42 | 2026-11-09 | §6.2 に「対象ウィンドウ」（#157。ウィンドウの一覧・源はリースに従う・合成画像内の座標・`target` バナー・`halted` の間の入力・スコープ中の操作 UI）と `remo:reselect`・`remo:error` の `reason`、§9 に偽のデスクトップの E2E、§10 に FR-W10〜W14 を追加。実機未確認（成立性ゲート待ち。docs/operations/smoke-windows.md §3.10） | #157 |
| 1.43 | 2026-11-11 | デザイン・docs の統合 sweep（#129・#130・#131・#132・#133・#148〜#152・#154・#155・#55）: §8.4 に見出し付きカード・見出しの段・アラート題・題なしアラート・見出し構造と、待機ページのフォントの承認済みの逸脱を追記、§8.5 に Noto Sans JP のサブセット化（#130）、§8.6 にライセンス表記（#133）、§8.7 に案件ガイド（承認ダイアログ・操作中オーバーレイ。#131）を新設 |
| 1.44 | 2026-11-11 | デザインガイドの基準を `73d8cf6` から `a66e8514` に更新し、値が変わった箇所（`--font-mono` の日本語のフォールバック・ダークのモーダルの影 40%・`--z-popup`・スクロールバー 8px・フォーカスの実線リング・スピナーの reduced-motion・トーストの 3 秒の数え方・ドロワーの上限幅と出入り）を合わせた。スクロールバーはリモートビューアの画面（`<remo-screen-viewer>`）だけ外す。採用の印の無い #284・#285 の 3 点（主ボタンのホバー・ナビ項目の角丸・タブの高さ）は合わせない。§8.4 の「ガイドの更新」に一覧 | 同上（承認済み: 「アプリをガイドに合わせて」） |
| 1.45 | 2026-11-14 | ラベルと入力欄のすき間 `--gap-label` を 8px から、ガイド（基準 `a66e8514`）の 6px にそろえた（#171。ガイドは直さずアプリ側を直す）: §8.4 のフォームの間隔を「ラベル→入力 6（`mb-(--gap-label)`）」に、「合わせていない」リストから `--gap-label` を削除。`FormField`・クリップボードのラベルは `mb-2` をやめてトークンを参照する | #171 |
| 1.46 | 2026-11-14 | カードの見出し・ページ送り・ツールチップ（#166・#167・#169。§8.4）: 起動許可アプリ（起動の方式・拒否リスト・追加／編集フォーム）・監査ログとタスクの詳細・操作権のパネルを `molecules.Card` の題（lg 18）にそろえ、項目名の見出し（クライアント名・アプリ名・接続要求のデバイス名）は h3 の base 16 に決めた（クライアント詳細の名前はページの h1）。監査ログ・タスクのページ送りを `molecules.Pager` にした（前へは URL の `back` で戻る）。`title` 属性を `atoms.Tooltip`（`--tip-pad-*`）に置き換えた | #166・#167・#169 |
| 1.47 | 2026-11-18 | アプリのアイコンとロゴを Nefos Remote の v5c の素材に差し替え（#189。§8.4 のロゴ・favicon の行）: ヘッダーのテキストの製品名を `atoms.Lockup` に、`<head>` に favicon を追加。トレイは明るい・暗いタスクバー用の ICO を `internal/app` に置き、Wails の SetIcon・SetDarkModeIcon に渡す（SystemUsesLightTheme で選び、WM_SETTINGCHANGE の ImmersiveColorSet で追従する）。`build/icons`（SVG から PNG・ICO を作っていた生成スクリプト）は、素材をそのまま使うため廃止 |
| 1.48 | 2026-11-21 | 形・余白・線の指摘（#194。§8.4 の S の行）: 選択欄の右 padding を 36（`pr-9`。`--s-*` に無い）から `--s-8`（32）にし、矢印の位置を右 `--s-2` に。ブレークポイントを `--bp-sm/md/lg/xl`（`:root`）と `@theme` の `--breakpoint-*` に明示し（Tailwind の既定に暗黙に頼らない）、`tokens_css_test.go` が一致と `app.ts` の 768 を検査する | #194 |
| 1.49 | 2026-11-21 | モーションの指摘（#195。§8.4 の M の行）: スピナーは処理中表示なので reduced-motion でも回転を止めない（ガイド M3。app.css と Lit のビューアの `animation: none` を削除。1.34・1.39 などで「止める」とした記述を改める）。ビューア内のボタンにリップル（`data-ripple`・`composedPath()`）、ビューアのバナーにフェードイン・フェードアウトを付けた | #195 |
| 1.50 | 2026-11-21 | 部品の指摘（#196。§8.4 の O の行）: ビューア内のボタンを SemiBold・高さ 32（`atoms.Button` の Secondary・Small と同じ）に。スライダーのフォーカスは、ガイド要約の `--ring`（`--focus` の 40%）ではなく `--focus` の 3px の実線のまま（`--ring` は背景に対して 1.66:1（ライト）・2.08:1（ダーク）で、非テキストの 3:1 に届かない。「フォーカスの実線リング」の行のとおり、ガイドの更新で実線になった）。`app.css` のコメントの `--ring` をコードに合わせて直した | #196 |
| 1.51 | 2026-11-21 | スクロール領域のキーボード操作（#197。B6）: ログ表・接続要求の履歴・監査の引数表・タスクのステップ表・トークン一覧（横スクロール）と、承認の詳細・タスクの指示と最終回答・リリースノート（縦スクロール）に `atoms.ScrollRegion`（`tabindex="0"`・`role="region"`・`aria-label`）を付けた。§4.2 に規約を追記 | #197 |
| 1.52 | 2026-11-21 | タイポグラフィ（T）の再点検（#193。§8.4）: 桁を揃える数値の入力欄（`type="number"`）を `atoms.Input` が自動で Mono に、API キー行のラベルを Regular に、ライセンス全文を xs 12px から sm 14px の Mono に | #193 |
| 1.53 | 2026-11-21 | 形・余白・線の指摘（#200。ガイド S1）: ビューアの停止・通知バナー（`.banner.halted` / `.banner.notice`）に角丸 `--r-md` を付け、padding を 12 × 16（`--s-3` `--s-4`）にして `atoms.Alert` / `Notice` とそろえた（状態バナーの形の項を追加） | #200 |
| 1.54 | 2026-11-21 | モーションの指摘（#201。ガイド M1・M5）: モバイルナビのドロワー・スクラムの退出を 280ms・ease-out から `--motion-fade-out`（240ms）・`--ease-in` に（出現は `--motion-slow`・`--ease-out` のまま。出現は開いた状態、退出は既定の状態の `transition` に置く）。`.htmx-indicator` の出入りを、ホバー用の `--motion-base` から出現 `--motion-fade-in`・`--ease-out`／退出 `--motion-fade-out`・`--ease-in` に。§8.4 の M の行の下に項を追加。remotedemo + Playwright で、ライト・ダーク・reduced-motion の transition の値と途中の opacity を確認した | #201 |
| 1.55 | 2026-11-21 | 色（C6）の指摘（#198。§8.4 の規約）: 表の行（ログ・監査・タスクのステップ）の中の `text-mute` を、行のホバー（`--accent-soft` 地）で `--mute-on-soft` に切り替える（行に `group`・文字に `group-hover:text-mute-on-soft`）。`hover_row_contrast_test.go` を追加 | #198 |
| 1.56 | 2026-11-21 | タイポグラフィ（T3）の指摘（#199。§8.4 の T の行「操作のリンクは `text-sm`」の適用漏れ）: 実行中タスクのカードと一覧表のタスク ID のリンク（`tasks.templ`）を `font-mono text-xs link` から `font-mono text-sm link` に。`TestTaskIDLinksAreSmall` を追加 | #199 |
| 1.57 | 2026-11-21 | モーションの指摘（#202。ガイド M5・O1）: モバイルナビのドロワーの退出フェードが、リンクを押した直後の hx-boost の遷移でサイドバーの OOB 差し替え（`#sidebar-nav` 自体）に切られていたのを、枠（`#sidebar-nav`）は差し替えず、リンク群（`#sidebar-nav-links`）だけを OOB で返すように変更（`organisms.Sidebar(c)` + `SidebarLinks(c, oob)`、`layout.Boosted`）。§5.4 の狭い幅の行と §8.4 の M の行の下に規約を追記。remotedemo + Playwright（390px・タップ）で、遷移後も `#sidebar-nav` が同じ要素のまま opacity が約 240ms かけて 1→0 になり、`aria-current` が更新されることを確認した | #202 |
| 1.58 | 2026-11-21 | タイポグラフィ（T2・T5）の指摘（#205。§8.4）: `atoms.Alert` の題（`<strong>`）に base の強調の下線が付いていたので `no-underline` で外した（`TestAlertTitleHasNoUnderline`）。文中の日時・経過時間・件数（ダッシュボード・接続要求・更新パネル・エージェント・トークン発行・アプリ一覧・拒否リスト）の値だけを `font-mono` の `<span>` で包んだ（`TestSentenceValuesAreMono`・`TestTokenRevealExpiryIsMono`）。件数 `登録 N / M 件` は値を Mono にそろえる方針を §8.4 に書いた | #205 |
| 1.59 | 2026-11-21 | 部品（O10）の指摘（#203）: チェックボックスの ON が forced-colors（ハイコントラスト）で見えない問題を、Playwright の `forcedColors: 'active'` の実描画で確かめて直した。ON の地とチェックは同じ Canvas 色になっていた（推測が当たっていた）。`@media (forced-colors: active)` で ON の枠・地を `Highlight`、チェックを `HighlightText` に。§8.4 の表にチェックボックスの行を追加。`TestCheckedCheckboxSurvivesForcedColors` を追加 | #203 |
| 1.60 | 2026-11-21 | 形・余白・線（S5）の指摘（#204）: 題付き Card（セクション）を縦に並べる外枠を、24（`space-y-6`）から 48（`--gap-section-sm`。`space-y-12`）にした（タスクの詳細・監査ログの詳細・エージェント設定・起動許可アプリ・拒否リスト）。ガイドの `--gap-card-section` 24 は「カード内のまとまり同士」で、題付き Card はセクションだから。#166 は Card 同士を 24 にしたが、題の大きさをそろえる変更で、24 を選んだ理由はガイドになく、`--gap-grid-lg` 24 は横並びの `grid` の値なので根拠にならない。§8.4 S の行を直し、`TestTitledCardSectionsAreSeparatedByGapSectionSm`（旧 `TestDetailPagesSeparateCardsByGapCardSection`）・`TestAppsPageSeparatesSectionsByGapSectionSm` を追加 | #204 |
| 1.61 | 2026-11-21 | 色（C4・C6）の指摘（#206）: ビューアの停止・通知バナーに状態のアイコン（`xmark-circle`・`warning-triangle`）を文言の前へ足し、接続オーバーレイと同じ SVG を `remo-screen-viewer.ts` の 1 か所に持って共用した（§6 のバナーの段落）。ウィンドウ選択の空の案内文（`data-window-empty`）を `text-mute` から `text-ink` にした（空状態の主メッセージ。`molecules.EmptyState` と同じ） | #206 |
| 1.62 | 2026-11-21 | 部品・オーバーレイ（O3・O4）の指摘（#207）: トーストを `h-(--toast-h)`（40）・1 行（`truncate`）に固定し、置き場の `bottom-6` / `100vw-3rem` を `--toast-offset` に、`app.ts` の 3 秒を `--toast-duration` から読むようにした（読めないときの既定 3000ms は `tokens_css_test.go` が 3s と同じ値であることを固定）。Lit ビューアの `.sourcebar` / `.banner` の `z-index: 1` を `var(--z-dropdown)` にし、理由をコメントと §6 に書いた | #207 |
| 1.63 | 2026-11-21 | タイポグラフィ（T1・T3）の指摘（#209）: 文中・値のインライン `<code>` の書き方を、`app.css` の `code` ルール 1 か所にそろえた（Mono・`--accent-soft` 地・`--r-sm`・左右 4px・文字色 `--ink`・大きさは親に従う）。本文の説明文の中で 12px に縮んでいた `<code>`（監査・タスク・ライセンス・ログ）と、チップの有無が違っていた `<code>`（アプリ・起動許可）を、すべて `class` なしの `<code>` にそろえ、詳細表示・表・住所・注記の `<code>` からも `text-xs`・`px-2 py-1` などを外した。§8.4 に「文中の `<code>`」を追記し、`--font-mono` の Noto Sans JP の理由（承認済み。1.44）を T の行に書いた（値は変えない）。`TestInlineCodeHasOneStyleFromAppCSS`・`TestFontMonoKeepsTheApprovedJapaneseFallback` を追加、`TestMuteParagraphCodeChipsAreInk` を `TestMuteParagraphCodeChipsAreBare` に置き換え | #209 |
| 1.64 | 2026-11-21 | 形・余白・線（S2・S5）の指摘（#208）: ビューアの題付き Card の積み（`ViewerRoot` の `data-viewer-sections`。`#viewer-ops` の中も）とダッシュボードの実行中タスクの Card とグリッドの間（`data-dashboard-sections`）を 48（`--gap-section-sm`。`gap-12`）にした。題付き Card はセクションで、#204 でビューア・ダッシュボードを除いた理由（操作盤・ウィジェットの `grid`）は、Card 同士の縦の間隔の根拠にならないから。グリッド内の 16 はそのまま。空になる要素（`#viewer-ops`・`#running-tasks`）の分の隙間が入らないよう、`space-y` でなく `gap` と `empty:hidden`・`hidden` にした。ボタン列・インラインの `gap-3`（12）を `gap-2`（8。`--gap-inline`）に、拒否リストの編集フォームの `space-y-3` を `space-y-4`（16。`--gap-field`）にした（`app_launch_mode.templ`・`agent.templ`・`pager.templ`・`window_picker.templ`・`tasks.templ`）。リモートのヘッダーのガターを `px-4 md:px-6` にした。`TestViewerCardSectionsAreSeparatedByGapSectionSm`・`TestDashboardSeparatesCardAndGridByGapSectionSm`・`TestButtonRowsAndFormFieldsUseInlineAndFieldGaps`・`TestTemplsDoNotUseTwelvePixelGapsForButtonRowsAndFields` を追加。§8.4 S の行を直した | #208 |
| 1.65 | 2026-11-21 | タイポグラフィ（T5）の指摘（#210。§8.4 の「文中の値」）: クリップボード送信完了（`viewer_ops.templ` の `ClipboardSent`）の「（N 文字）」の値だけを `font-mono` の `<span>` で包んだ（`TestSentenceValuesAreMono` に追加。`remote/actions_test.go` の期待文字列を更新）。文中の他の件数・日時・秒数・版は包み済みで、残りは無い | #210 |
| 1.66 | 2026-11-21 | モーション（M5）の指摘（#211）: トークン発行の結果（`molecules.TokenReveal`）の枠を静かな `atoms.Notice` から `atoms.NoticeAnimated` に替え、出現に `motion-rise-in`、「閉じる」（`data-clear`）の退出に `motion-rise-out`（240ms）が付くようにした（エラー側 `TokenFieldError` だけアニメーションがあり、成功側が揃っていなかった）。`TestTokenRevealRisesIn` を追加。ほかの htmx 応答の Notice は、既に `NoticeAnimated` か、`TestStatusMessagesUseNotice` で静かな常設と決めたもの（`AppCard`・起動の方式・ポーリングで差し替わる領域）で、残りは無い | #211 |
| 1.67 | 2026-11-21 | タイポグラフィ（T5）の指摘（#213。§8.4 の T の行と「文中の値」）: 機械的な識別子（監査の詳細のイベント・ツール・エラーコード、監査一覧のイベントのリンク `link font-mono`、タスク詳細のステップのイベント名・エラーコード、ウィンドウ一覧・対象表示のプロセス名）を Mono にした。リース操作のパネルのタスク行は `dd` の `font-mono` を外し、ステップ・経過・上限・開始の値だけを `<span class="font-mono">` で包んだ（「（上限 」の日本語は Regular）。プロセス名・pid・window_id を 1 つの文字列にしたタスクの「対象」は Regular のまま。`TestAuditDetailShowsFieldsArgsAndThumbnail`・`TestViewerLeasePanelRendersOnlyAvailableActions` ほかを更新 | #213 |
| 1.68 | 2026-11-21 | 色（C4）の指摘（#212）: 中立のステータスピルを、状態の中立（`atoms.BadgeNeutral`: 空き・無効・最小化・失効・中断・確認中・ログの DEBUG）と状態でない表示（新設の `atoms.BadgeLabel`: 種別・経路・「あり」）に分けた。`BadgeNeutral` の文字は `text-ink` から `text-mute-on-soft` へ。`--mute` 文字の 10% 地は `--bone`・行ホバー上で AA に届かない（§8.4 C の「中立のバッジ」にコントラスト比を記載）ので、公開ページの `.pill.neu` に合わせた。`LeaseBadge`・承認ダイアログ・ダッシュボード・タスクの種別・経路・「あり」は `BadgeLabel` に替えた。`TestNeutralBadgeSeparatesStateFromLabel` を追加 | #212 |
| 1.69 | 2026-11-21 | タイポグラフィ（T5・T6）の指摘（#214。§8.4 の T の行）: 監査の詳細の「引数」表のキー・値と、タスクのステップの引数・アプリのログの属性（キー・値）を `font-mono` にした（機械的な識別子・数値。値が自由文になる項目を足すときは、キーは Mono のまま値だけ Regular にする方針を T の行に 1 文で明記。`TestKeyValueAttributesUseMono`）。待機ページ（`layout.NoticeStyle`）の見出しの見た目を `h1` の要素セレクタから役割クラス `.pg-t` に移し、4 種のページの `h1` に付けた（CSP のハッシュは文字列から自動で追従。`TestRemoteNoticeHeadingUsesARoleClass`）。あわせて、ショートカット送信メニューの無効なキーに残っていた標準の `title` 属性を `atoms.Tooltip` に置き換えた（#169 の取りこぼし。`TestKeyMenuDisabledKeyUsesATooltipNotTitle`。リポジトリの templ・Lit に `title=` は残らない） | #214 |
| 1.70 | 2026-11-21 | タイポグラフィ（T5）の指摘（#215。§8.4 の T の行と「文中の値」）: タスク詳細の「上限」「ステップ数」が値全体 Regular だった（`taskField` が文字列 1 つしか受けなかった）ので、枠を `taskRow`（値は children）に分け、「ステップ N ・ M 秒」「N（高速パス n ・ OpenAI m）」の数値だけを `<span class="font-mono">` で包んだ（日本語の文言は Regular）。リポジトリ全体の動的な値を洗い、同じ漏れだったクライアントの「承認済み（日時）」（`view.Client.FirstTimeApprovedAt` を足して日時だけ Mono）も直した。固定の補足文に埋めた数値（「1〜500。既定は 50」など）は動的な値ではなくガイドの規定の判断待ちなので変えない。`TestSentenceValuesAreMono` に 4 件追加、`tasks_test.go`・`clients_test.go` の期待を更新 | #215 |
| 1.71 | 2026-11-21 | タイポグラフィ（T1・T5）の指摘（#217。§8.4 の「文中の値の網羅」）: エージェントの API キー欄の説明の資格情報のターゲット名を `<code>`、ページ送りの「N ページ目」の N を `font-mono` の span にした。リポジトリ全体の `*.templ`（63 ファイル）の文中の `{ 値 }` を読み切り、同じ漏れだったショートカット送信の応答（`KeysSent`）のキーの組み合わせも `<code>` にした。再発を防ぐため、文中に素のまま埋めた値を検出する `TestSentenceEmbeddedValuesAreWrapped` を足した（名前・ラベルは理由つきの表で例外）。`pager_test.go`・`agent_test.go`・ページ送りを見る各ハンドラのテストの期待と、`TestSentenceValuesAreMono` を更新 | #217 |
| 1.72 | 2026-11-21 | 部品（O8）の指摘（#216。§8.4「手書きのチップ・ピルを作らない」）: 拒否リストの行の種別（パス／実行ファイル名）が手書きの `rounded-sm` チップ（枠なし）だったので `atoms.Badge(atoms.BadgeLabel, …)` に替えた（`data-denied-kind` は包む `<span>` に付ける）。リポジトリ全体の templ・Lit・CSS を洗い、ほかに手書きのラベルチップは無かった（残る `rounded-sm` / `rounded-full` はトースト・ログの絞り込みチップ・承認待ちの件数・サムネイルで、別部品なので理由を §8.4 に記載）。`TestDeniedRowKindUsesBadgeLabel`・`TestChipsAndPillsAreDrawnByBadge`（許可リスト方式）を追加 | #216 |
| 1.73 | 2026-11-21 | タイポグラフィ（T5）の指摘（#221。§8.4「値が無いときの文言は Mono の外」）: トークン一覧の「無期限」「未使用」と更新パネルの「未確認」が、日時の Mono の枠（`<td>`・`<dd class="font-mono">`）の中に出ていた。値の有無で `<td>`・`<dd>` を分け、文言は `text-mute` の Regular、日時は従来どおり `font-mono`。`views.go` は「無し」を空文字で渡す（`view.Token` の注記も更新）。`TestClientDetailPage`・`TestUpdatePageNeverChecked`・`TestTableDateTimeCellsUseMono` に文言が Mono の外であることの検査を追加 | #221 |
| 1.74 | 2026-11-21 | タイポグラフィ（T5）の指摘（#220・#222。§8.4 の T の行）: タスクの「対象」を `view.TaskTarget`（プロセス名・pid・window_id を別フィールド）にし、`tasks.templ` の `taskTarget` で識別子だけを Mono、周りの文言は Regular にした（ダッシュボードの `data-task-target` と詳細の「対象ウィンドウ」。ウィンドウのタイトルは載せないまま）。タスク詳細の「引き継ぎ理由」は `view.TaskDetail.Handoff` を `HandoffText`・`HandoffReason` に分け、理由コードだけを Mono にした（未知のコードはコードだけ）。`TestScopedTaskShowsTargetWithoutTitle`・`TestTaskDetailPage` の期待を更新し、`TestTaskDetailUnknownHandoffAndUnnamedTarget` を追加 | #220・#222 |
| 1.75 | 2026-11-21 | 形・余白・線（S2・S5）の見直し（#204・#208 の訂正。§8.4 の S の行）: 題付き Card を縦に積む間隔を、48（`--gap-section-sm`。`space-y-12`・`gap-12`）から部品どうしの 24（`--gap-grid-lg`。`space-y-6`・`gap-6`）に戻した。ガイドは部品どうし 16〜24・セクションどうし 48〜72 で、Card は部品。#204・#208 は Card をセクションと見たが、#166 の 24 にはこの根拠がある。ビューアはツールバー → 操作権 → 操作するウィンドウ → 映像のすべてを 24 に（以前は約 12・48・約 12）、ダッシュボードのグリッドも 16 から 24 に。48 はページの見出しで区切る節どうしだけ。監査ログの絞り込みの補足文（日時の RFC 3339 の例が `--ink` の 14px だった）を、どれも 1 文にして `FormField` の 1 文の書式（`mt-1 text-xs text-mute`）にそろえた。`TestTitledCardsAreSeparatedByGapGridLg`・`TestViewerPartsAreSeparatedByGapGridLg`・`TestAppsPageStacksCardsAtGapGridLg`・`TestDashboardSeparatesCardsByGapGridLg`・`TestAuditFilterHintsShareOneStyle` に置き換え | #204・#208 |
| 1.76 | 2026-11-23 | §8.2 の scripts の抜粋を実際の static/package.json に合わせた（test の引数を web-test-runner.config.mjs に任せる形に、e2e を追加） | #227 |
| 1.77 | 2026-11-27 | ツールチップ（#180・#181。§8.4 のツールチップの行）: Esc で閉じる（`app.ts` が `data-tip-dismissed` を付け、ホバー・フォーカスが外れるまで隠す。ドロワー・確認モーダルの Esc より先に受けて止めるので、1 回目はツールチップだけ。確認モーダルは Esc でも閉じるようにした）。hoverable（本文は `pointer-events` を受け、隙間は透明な橋でふさぐ）・persistent を確かめ、WCAG 1.4.13 からの逸脱の注記を外した。位置は出す側の真上（上端で入りきらなければ真下）にし、アンカー位置指定（`position-area`・`flip-block`）で横にずらさない（`position: fixed` なので表の枠で切れない）。`app.test.ts`・`viewer.spec.ts`（1280・390 幅）・`tokens_css_test.go` で検査 | #180・#181 |
| 1.78 | 2026-11-27 | 390 幅の一覧・ページ送り・項目カード（#178・#179・#184。§5.4 のページ送りの段落と §8.4 の見出し付きカードの節）: タスク一覧を sm 未満で 1 件 1 枚のカードの縦積みにした（3 段・line-clamp 2 行・カード全体が押せる・フォーカスリングはカードの外周。表は sm 以上のまま）。ページ送りは sm 未満で「‹ 前へ」「N ページ目」「次へ ›」を 1 行（3 列のグリッド）にし、ボタンの名前は `aria-label` に長い表示を残した。項目カード（クライアント・アプリ・接続要求・拒否リストの行・監査とタスクの詳細の枠）の余白を、直書きの `p-4` から見出し付きカードの本文と同じ `p-(--pad-card)`（24）に揃え、小さい枠（絞り込み・ツールバー）は `p-(--pad-card-sm)` にした。拒否リストの行の値が 390 幅で 1 文字ずつ縦に折れていたのを直した。デモサーバー（`remotedemo`）に `-task-history N`・`-pending-request`（確認用の種）を足した。スクリーンショットは `docs/screenshots/issue-178`・`issue-179`・`issue-184` | #178・#179・#184 |
| 1.79 | 2026-11-27 | 設定変更の `audit_unavailable`（503）のアラートを対象別の文言に一般化（`auditChangeFailure`。#182） | #182 |
| 1.80 | 2026-11-27 | 390 幅の見た目の修正（#181・#184。§8.4 のツールチップの行と項目カードの余白）: ツールチップ（`.tip` の `@supports (position-area: top)` 内）に `margin-inline: var(--s-4)` を足し、390 幅の左端の出す側でも本文が画面の端から 16px 空くようにした（実測で左端 16px）。拒否リストの行は見出し付きカードの中の入れ子なので、内側の余白を `p-(--pad-card-sm)`（16）にし（表示・編集とも）、sm 未満で「1 段目: バッジ＋値、2 段目: 編集・削除」の 2 段にして、2 つのボタンを 1 つの `flex gap-2 shrink-0` に包んで分かれないようにした（値は `text-sm`＝AppCard の値と同じ 14px）。`TestItemCardsUseThePadCardToken`・`TestBorderedSurfaceFramesUsePadCardTokens`・`TestDeniedRowKeepsActionsTogether`・`TestTooltipIsDismissableHoverableAndAnchoredAboveOrBelow` を更新・追加 | #181, #184 |
| 1.81 | 2026-11-27 | §5.4 のエージェント設定画面に Codex 経由のカード（`#codex-card`。エンジンの取得・サインイン・サインアウト・使用量の上限。`data-codex-state`・`data-codex-engine`）、接続方式の選択の 3 値（`chatgpt` ↔ `chatgpt-codex` は確認なし）、公式のカードのポリシー拒否と「Codex 経由で使う」の案内、`/poll` の `rev_codex` を追記し、ChatGPT のカードの「設計のみ・実装は未着手」を実装済みに直した。§10 のトレースを更新 | #247 |
| 1.82 | 2026-11-27 | デザインガイドの基準を `a66e8514` から `d430361` に更新し（§8.4。`app.css` の冒頭のコメントも）、アプリ画面の文字 3 段（ページタイトル 28 / 700・節 15 / 600・説明 13 / 400）を「アプリ画面の文字 3 段」に追記した。ページタイトルだけ合わせた: ホスト GUI の h1（13 ファイル 16 か所）を `text-3xl font-semibold`（40 / 600）から `text-page-title font-bold`（`--text-page-title: 1.75rem`・28 / 700）にし、700 はページタイトルだけと明記。承認ダイアログ・ビューアの sr-only・待機ページの h1 は据え置き。15 / 13 への寄せと面・部品の同期は後続 | #246 |
| 1.83 | 2026-11-28 | ページタイトル（h1）を 28 / 700 から 22 / 600 に下げた（PR #248 の追加指示）: `--text-page-title` を `1.375rem`・行間 `1.35` に、h1 のクラスを `font-bold` から `font-semibold` に、`TestPageTitleIsTwentyEightBold` を `TestPageTitleIsTwentyTwoSemibold`（22px・600・行間 1.35。`font-bold` はどのテンプレートにも使わない）に直した。カードの題 18 と本文 16 は変えない | #246 |
| 1.84 | 2026-11-28 | アプリ画面の文字を 5 段（22 / 600 / 1.35・16 / 600 / 1.5・15 / 600 / 1.5・14 / 400 / 1.7・13 / 400 / 1.6。brand-guide PR #97 の値）にそろえ、ウェイトを最大 600 に（`text-section`・`text-item`・`text-desc`・`text-tip`。`text-xs` と `text-xl` 以上を廃止。#261）。面と枠（カードはライトもダークも外枠・題下の線なし。`--line-soft` 1px は浮く面だけ。`--surface-sel`・`--line-soft`・`--r-card`・`--pad-card` 22・ピルのボタン・アラートの左帯の廃止。#262）。390 幅のヘッダーの折り返しの修正（#263）。リモートのビューアの面（`<remo-screen-viewer>` のホストと canvas の地）は `--surface`（映像が来る前の面が背景 `--bone` に溶けて境目が出なかったため。`--surface-sel` から変更。#262）。ビューアの接続状態の覆い（`.overlay`）は、地を `--bone` 85% から、そのテーマの `--surface` 85% に変え（ライト・ダークとも）、真ん中の印（スピナー・アイコン）と文言を `--surface-sel` のピル（`.overlay-pill`。枠なし。forced-colors だけ `CanvasText` 1px）に入れて浮かせた（ダーク 1280 の実測で、覆い対 背景 1.106 はカードと背景と同じ）。§8.4 の該当行と「アプリ画面の文字 5 段・面と枠・部品」の節を更新 | #261・#262・#263 |
| 1.85 | 2026-11-28 | 表の行まわり・字間・空の状態（#272。#271 の後追い。§8.4）: `td` の行間 1.7 → 1.5（`--table-body-leading`）・行頭の名前の列を 15 / 600・行の hover を `--accent-soft` → `--surface-sel`（`--table-row-hover`。`--mute-on-soft` への切り替えは継続）。字間をトークンにした（見出し・項目 `--tracking-heading` .01em・本文・説明 `--tracking-body` .02em・ナビ・ボタン `--tracking-ui` 0）。起動許可アプリと拒否リストの空の状態を枠なし（`molecules.EmptyStatePlain`・アイコン + 1 行）にした。forced-colors の表の行 hover は `Highlight` の輪郭。#184 は含めない | #272 |
| 1.86 | 2026-11-28 | forced-colors（ハイコントラスト）で消える主ボタン・ナビの現在地・ロゴをシステム色で出した（#282。§8.4）: 主ボタン `.btn-primary` を `ButtonText` の塗り・`ButtonFace` の字・1px の `ButtonText` の輪郭、ナビの `aria-current="page"` を `Highlight` / `HighlightText`、ロゴは地の板を持つ画像を隠して形だけのマスク（`lockup-mono.svg`・`symbol-mono.svg`）を `CanvasText` で塗る。ブラウザの文字の下の板（バックプレート）で字が消えないよう `forced-color-adjust: none` を付けた。Windows 実機のハイコントラストでは確かめていない（`smoke-windows.md` に手順）。行 hover 専用トークン `--row-hover`（ライト `#f5f5f4`・ダーク `#1e1e21`）を足し、`--table-row-hover` を置き換えた（#283）。ライトで hover した行の中立チップの輪郭が溶けるのを直した。`--mute` は `--row-hover` 上でライト 4.87・ダーク 4.89 と AA 4.5:1 を超えるので、表の行の中の `group-hover:text-mute-on-soft`（と行の `group`）を外した（タスクのカードの hover〔`--accent-soft` 地〕は残す） | #282 #283 |
| 1.87 | 2026-12-07 | アプリアイコン（`build/appicon.png`・`appicon.svg`・`windows/icon.ico`）と favicon（`static/src/brand/favicon.ico`）の枠を、Ousiass 共通のアプリアイコン枠（円弧の角丸 23.5%・地 `#1c1c1a`・影なし）に差し替えた（#289）。中のポインターは変えない。素材は加工せずそのまま置く（64px 以下は小さいサイズ用に描き直した素材）。トレイの ICO・`lockup-*.svg` は変えない。未使用で旧枠（6%・地 `#f5f5f4`）のままだった `build/appicon-small.svg` は削除した | #289 |
| 1.88 | 2026-12-08 | ダークをガイド最新版にそろえた（色 #293。§8.4）: ダークの地を `--page` `#0e0e0e` に光・フェード・粒（`.page-glow`）を重ねる形に、面を三段（浮かぶガラス `dark:glass`・ソフトガラス `dark:soft-glass`・不透明 `dark:opaque-surface`）に、トークンを `--bone` `#141413`・`--surface` `#1c1c1a`・`--surface-sel` `#2a2a2a`・`--row-hover` `#262624` と `--surface-border` ほか 4 つの新トークンに直した。行 hover 上の補助文字は `--mute-on-row`（ダークだけ `--mute-on-soft`）。ネイティブ窓の下地・操作中オーバーレイの札・待機ページの地も合わせた（待機ページは粒を省く逸脱）。ロゴの切り替え 360px を承認済みの逸脱に載せた（#295。形の変更は含めない） | #293 #295 |
| 1.89 | 2026-12-08 | ダークの残りの指摘を直した（#297・#298・#299。§4.2・§8.4）: 更新パネルの入れ子の面を `dark:bg-surface-sel`（補助文字は `dark:text-mute-on-soft`）、タスクのカードのホバーを `dark:hover:bg-(--row-hover)`、`soft-glass` が `border-style` を持たないことで空状態の破線をダークでも保つ、監査ログ・タスク一覧の表の枠に `atoms.ScrollRegion` を付けた。`overflow-auto` / `overflow-x-auto` の枠の付け忘れを `scroll_region_test.go` で検査する。ライトの見た目は変えない | #297 #298 #299 |
| 1.90 | 2026-12-08 | ダークの地がガイドより明るかったのを直した（#306。§8.4）: `.page-glow`（`position: fixed` の重ね合わせの文脈）に地の色が無く、粒の `mix-blend-mode: overlay` が透明の下地と混ざって白のまま乗り、光の当たらない所が `#191919` 前後（ガイドは `#0e0e0e` に粒）に浮いていた。`.page-glow` に `background-color: var(--page)` を足した。光・フェード・粒の値は変えない。待機ページ（粒なし・`body` が `--page`）は同じ原因でなく、変えない。ライトは `display: none` のまま変えない | #306 |
| 1.91 | 2026-12-08 | ダークのロックアップ・シンボル（`lockup-dark.svg`・`symbol-dark.svg`）の全面の地の板 `#050505` を取り除き、背景を透明にした（#301）。ガラスのヘッダーの上でロゴの周りに四角い板が見えていた。ロゴの形・色（プリズムを含む）・ライトの素材・forced-colors のマスクは変えない |
| 1.92 | 2026-12-14 | スクロールバー（B1・B2。#218）: 待機ページの `layout.NoticeStyle` に、`app.css` と同じ形のスクロールバーと `--mute` を足した（「承認済みの逸脱」はフォントだけのまま。§8.4 の B の行も追記）。タイポグラフィ（T1・T5。#219）: `app_form.templ`・`viewer_lease_panel.templ`・`agent.templ`・`settings.templ` の直書きの識別子を `<code>` で包み、再発防止に `TestHardcodedIdentifiersInSentencesAreWrapped` を追加（#217 の段に続く規約）。`FormField` の `hint` は対象外 | #218・#219 |
| 1.93 | 2026-12-14 | ダーク指摘の残りの形・文字・進捗バーを直した（§8.4）: ナビ項目・ハンバーガー・モーダルとアラートの × ・秘密入力の表示切り替えをピル（`rounded-full`）に、ライブ画面ビューアの状態バナーの角を `--r-card`（16）・小ボタンをピル（`--r-full`）にした（#295。ロゴの切り替え 360px は承認済みの逸脱のまま）。入力・選択・複数行の入力欄は 640px 未満で 16px（`max-sm:text-base`。iOS の自動拡大を防ぐ）、ChatGPT「使用中」の行は Regular にした（#294）。エンジン取得の `<progress>` を `app.css` で高さ 6px・トラック `--accent-soft`・充填 `--accent`（forced-colors は `Highlight`）にした（#296）。待機ページのスクロールバーは #218 で対応済みで、#291 の「ライトを変えないための逸脱」の段落（#294・#295・#296・#300）は、すべて解消したので削除した（#300） | #294・#295・#296・#300 |
| 1.94 | 2026-12-16 | ライブ操作の声（#313）: Lit を 2 つに（`<remo-screen-viewer>` と、ホスト GUI だけの `<remo-live-voice>`。§1.2・§2・§6.1・§6.5）、ディレクトリ構成（`handler/{gui,remote}` の live、`components/live-voice/`、`middleware/permissions`）、§7 の `Permissions-Policy`、§7.1 の CSP は変えない旨（AudioWorklet は同一オリジンの外部ファイル）、§8.1 の esbuild のエントリー、§9 のテスト、§10 のトレース、§11 の実機の確認項目 | #313 |
