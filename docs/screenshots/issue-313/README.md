# Issue #313: ライブ操作モード

ホスト GUI は `internal/router/internal/guidemo`（偽の service・架空のデータ。`-live idle|running|guide|failed|voice_consent_missing|voice_key_missing`）、
リモートの Web UI は `-tags e2e` のテスト専用サーバー（`cmd/puppet-remo-e2e`。偽の platform・台本つきの偽のモデル・偽の OpenAI Realtime）を、
Chromium（幅 1100・全面）で撮影した。ライト・ダークは `prefers-color-scheme`。実際の OpenAI・Windows 実機は使っていない
（マイク・オーバーレイの印の描画は実機スモーク `docs/operations/smoke-windows.md` §4.22・未確認）。
`-before-` は origin/develop（#313 の前）の同じ画面。`/live` は新しい画面なので、前は無い（ナビに項目が無い）。

| ファイル | 内容 |
|---------|------|
| `host-dashboard-{before,after}-{light,dark}.png` | ホスト GUI のダッシュボード（ナビに「ライブ操作」が増えた） |
| `host-live-before-{light,dark}.png` | 変更前の `/live`（無い。404 の画面） |
| `host-live-idle-after-*.png` | 待機。やり方の選択・指示欄・声のカード（同意済み・マイクのボタン） |
| `host-live-running-after-*.png` | 実行中。届けた指示・画面の印の数・停止ボタン |
| `host-live-guide-after-*.png` | 教えるだけ（操作しない）モード |
| `host-live-failed-after-*.png` | 失敗の表示 |
| `host-live-voice-consent-missing-after-*.png` | 声の同意が無いとき（同意フォームと理由） |
| `host-live-voice-key-missing-after-*.png` | OpenAI の API キーが未登録のとき（理由と案内） |
| `remote-viewer-{before,after}-*.png` | tailnet 側のビューア（ライブ操作へのリンクが増えた） |
| `remote-live-after-*.png` | tailnet 側の `/live`。声が使えない理由（ホストの PC の画面だけ）が出る |
| `remote-live-running-after-*.png` | tailnet 側で実行中に口を挟んだところ |
