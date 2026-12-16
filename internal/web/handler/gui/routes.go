package gui

import (
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/ousiassllc/puppet-remo/internal/service"
)

var errNoRoute = fmt.Errorf("no such route: %w", service.ErrNotFound)

// Register は GUI のルートを r に登録する（API 仕様 §7）。静的ファイル（/static）は呼び出し側（router）が配信する。
// /wails/* は Wails のランタイム用に予約されているため、登録しない。
func (h *Handler) Register(r gin.IRoutes) {
	// ページ（M1）
	r.GET("/", h.Dashboard)
	r.GET("/requests", h.Requests)
	r.GET("/requests/history", h.RequestsHistory)
	r.GET("/logs", h.Logs)
	// 監査ログの閲覧（M3。FR-AU05、FR-H08）。GUI ルーターだけにあり、リモートのルーターには同名の経路を作らない
	r.GET("/audit", h.Audit)
	r.GET("/audit/:id", h.AuditDetail)
	r.GET("/audit/:id/thumbnail", h.AuditThumbnail)
	// エージェントのタスク（M4。FR-H10）。GUI ルーターだけにある
	// ライブ操作（#313。FR-LV01〜LV11）。声のルート（/live/voice*）はこの GUI ルーターだけにあり、リモートのルーターには作らない（FR-LV08）
	r.GET("/live", h.Live)
	r.GET("/live/panel", h.LivePanel)
	r.GET("/live/voice/:id", h.PollVoice)
	r.GET("/tasks", h.Tasks)
	r.GET("/tasks/:id", h.TaskDetail)
	r.GET("/clients", h.Clients)
	r.GET("/clients/:id", h.ClientDetail)
	r.GET("/settings", h.Settings)
	r.GET("/update", h.Update)
	// 同梱する第三者のライセンスの全文（#133）。設定の画面から開く。GUI ルーターだけにあり、リモートには出さない
	r.GET("/licenses", h.Licenses)
	r.GET("/apps", h.Apps)
	r.GET("/apps/new", h.AppNew)
	r.GET("/apps/denied", h.Denied)
	r.GET("/apps/denied/:id/edit", h.DeniedEdit)
	r.GET("/apps/:id/edit", h.AppEdit)
	r.GET("/agent", h.AgentSettings)
	r.GET("/events", h.Events)
	r.GET("/poll", h.Poll)
	r.GET("/killswitch", h.KillSwitchPanel)

	// 接続要求・クライアント・トークン
	r.POST("/requests/:id/approve", h.ApproveRequest)
	r.POST("/requests/:id/deny", h.DenyRequest)
	r.PATCH("/clients/:id", h.UpdateClient)
	r.POST("/clients/:id/approval/reset", h.ResetApproval)
	r.DELETE("/clients/:id", h.DeleteClient)
	r.POST("/clients/:id/tokens", h.IssueToken)
	r.DELETE("/clients/:id/tokens/:token_id", h.RevokeToken)

	// 破壊的な操作の確認モーダル（サーバーが描画し、確定のボタンだけが実際の操作を送る。§5.4）
	r.GET("/clients/:id/delete/confirm", h.ConfirmDeleteClient)
	r.GET("/clients/:id/tokens/:token_id/revoke/confirm", h.ConfirmRevokeToken)
	r.GET("/agent/api-key/delete/confirm", h.ConfirmDeleteOpenAIKey)
	r.GET("/agent/fastpath/api-key/delete/confirm", h.ConfirmDeleteTypeSafeKey)
	r.GET("/agent/connection/api-key/confirm", h.ConfirmAPIKeyConnection)
	r.GET("/agent/chatgpt/signout/confirm", h.ConfirmChatGPTSignOut)
	r.GET("/agent/chatgpt/welcome", h.ChatGPTWelcome)
	r.GET("/agent/chatgpt/models", h.ChatGPTModels)
	r.GET("/agent/codex/signout/confirm", h.ConfirmCodexSignOut)
	r.GET("/agent/codex/models", h.CodexModels)
	r.GET("/killswitch/release/confirm", h.ConfirmReleaseKillSwitch)
	r.GET("/apps/:id/delete/confirm", h.ConfirmDeleteApp)
	r.GET("/apps/mode/confirm", h.ConfirmLaunchMode)
	r.GET("/apps/denied/:id/delete/confirm", h.ConfirmDeleteDenied)
	r.GET("/update/apply/confirm", h.ConfirmApplyUpdate)

	// 起動許可アプリ（M1.5。FR-H12）。許可リストを書き換える経路は、この GUI ルーターだけにある（NFR-S20）
	r.POST("/apps", h.CreateApp)
	r.PUT("/apps/:id", h.UpdateApp)
	r.DELETE("/apps/:id", h.DeleteApp)
	r.POST("/apps/pick-file", h.PickAppFile)
	// 起動の方式の切り替えと拒否リスト（#88。FR-H12）。これらもこの GUI ルーターだけにある（NFR-S20）
	r.PUT("/apps/mode", h.SetLaunchMode)
	r.POST("/apps/denied", h.CreateDenied)
	r.PUT("/apps/denied/:id", h.UpdateDenied)
	r.DELETE("/apps/denied/:id", h.DeleteDenied)

	// ログフォルダーを開く（#54。FR-H13）。パスは受け取らない（開く場所は service.AppLog の実装が固定する）
	r.POST(logOpenFolderURL, h.OpenLogFolder)

	// 承認ダイアログ（M3。FR-H05）。専用の Wails ウィンドウの中身と、許可・拒否
	r.GET("/approvals/:id", h.ApprovalDialog)
	r.POST("/approvals/:id/allow", h.AllowApproval)
	r.POST("/approvals/:id/deny", h.DenyApproval)

	// リース（M2。FR-L06）。ホスト所有者の強制剥奪
	r.GET("/lease/revoke/confirm", h.ConfirmRevokeLease)
	r.POST("/lease/revoke", h.RevokeLease)

	// タスクの中断（M4。FR-H02・H10）。ホスト所有者の中断のボタン。破壊的なので確認モーダルを経る
	r.GET("/tasks/:id/cancel/confirm", h.ConfirmCancelTask)
	r.POST("/tasks/:id/cancel", h.CancelTask)

	// ライブ操作の開始・追加・停止と、声の同意・入力（#313）
	r.POST("/live/start", h.StartLive)
	r.POST("/live/say", h.SayLive)
	r.POST("/live/stop", h.StopLive)
	r.PUT("/live/voice/consent", h.SetVoiceConsent)
	r.POST("/live/voice", h.StartVoice)
	r.POST("/live/voice/:id/audio", h.AppendVoice)
	r.DELETE("/live/voice/:id", h.StopVoice)

	// キルスイッチ・設定
	r.POST("/killswitch/trigger", h.TriggerKillSwitch)
	r.POST("/killswitch/release", h.ReleaseKillSwitch)
	r.PUT("/settings", h.SaveSettings)

	// 更新（M3。FR-H09）。署名検証済みの新版の確認と適用
	r.POST("/update/check", h.CheckUpdate)
	r.POST("/update/apply", h.ApplyUpdate)

	// エージェント設定（M4。FR-H11）。API キーは PUT の本文だけで受け、応答に出さない（NFR-S14）
	r.PUT("/agent", h.SaveAgent)
	r.PUT("/agent/api-key", h.SetOpenAIKey)
	r.DELETE("/agent/api-key", h.DeleteOpenAIKey)
	r.PUT("/agent/fastpath", h.SaveFastpath)
	r.PUT("/agent/fastpath/api-key", h.SetTypeSafeKey)
	r.DELETE("/agent/fastpath/api-key", h.DeleteTypeSafeKey)

	// ChatGPT のプランの接続方式（#247。FR-G25〜G30・FR-H11）。接続方式の切り替え・サインイン・Codex のエンジンの操作は、この GUI ルーターだけにある。
	// どのルートも、トークン・認可コード・開く URL を受け取らない（NFR-S13・S21）
	r.PUT("/agent/connection", h.SetConnection)
	r.POST("/agent/chatgpt/signin", h.ChatGPTSignIn)
	r.POST("/agent/chatgpt/signin/cancel", h.ChatGPTCancelSignIn)
	r.DELETE("/agent/chatgpt", h.ChatGPTSignOut)
	r.POST("/agent/chatgpt/resume", h.ChatGPTResume)
	r.POST("/agent/chatgpt/open-usage", h.OpenChatGPTUsage)
	r.PUT("/agent/chatgpt", h.SaveChatGPTModel)
	r.POST("/agent/chatgpt/welcome/dismiss", h.DismissChatGPTWelcome)
	r.POST("/agent/codex/install", h.CodexInstall)
	r.POST("/agent/codex/install/cancel", h.CodexCancelInstall)
	r.POST("/agent/codex/signin", h.CodexSignIn)
	r.POST("/agent/codex/signin/cancel", h.CodexCancelSignIn)
	r.DELETE("/agent/codex", h.CodexSignOut)
	r.POST("/agent/codex/resume", h.CodexResume)
	r.PUT("/agent/codex", h.SaveCodexModel)
}
