package middleware

import "net/http"

// Permissions-Policy（#313。FR-LV08）。ブラウザの機能（マイクなど）を、そのページが使えるかを決める。
// ホスト GUI（プロセス内の WebView）は、声のカード（<remo-live-voice>）が自分のオリジンのマイクを使うので microphone=(self)。
// リモートの Web UI（tailnet の http）は、マイクを使う画面を持たないので、マイク・カメラ・位置情報をすべて禁じる。
const (
	PermissionsPolicyGUI    = "microphone=(self)"
	PermissionsPolicyRemote = "microphone=(), camera=(), geolocation=()"
)

// PermissionsPolicy は応答に Permissions-Policy ヘッダー value を付ける。CSP と同じく、ミドルウェア連鎖の最外に置く
// （連鎖の拒否・静的ファイル・404 にも付く）。
func PermissionsPolicy(value string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Permissions-Policy", value)
			next.ServeHTTP(w, r)
		})
	}
}
