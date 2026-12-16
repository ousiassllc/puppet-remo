package remote

import (
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/gin-gonic/gin"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/atoms"
	"github.com/ousiassllc/puppet-remo/internal/web/liveview"
	"github.com/ousiassllc/puppet-remo/internal/web/middleware"
	"github.com/ousiassllc/puppet-remo/internal/web/organisms"
	"github.com/ousiassllc/puppet-remo/internal/web/pages"
	"github.com/ousiassllc/puppet-remo/internal/web/view"
)

// このファイルはリモートのライブ操作（#313。FR-LV01〜LV07）。文字だけで、声（マイク・文字起こし）はホスト GUI の画面だけにある（FR-LV08）。
// タスクの開始・追加・停止は service.LiveAgent。操作主体は、接続したクライアント本人（Kind web・ClientID・Label）。
//
// X-Viewer-Id は使わない: viewer_id は WebSocket のセッション用で、接続していないと 5 分で失効するため、ビューアの画面と別のこのページ
// （長く開いたままにする）の入口には向かない。service.LiveAgent は ClientID で本人を判定する。

const (
	liveStoppedToast = "止めます。次の操作の前に止まります。"
	liveStopToast    = "停止を要求しました。"
)

// liveActor は連鎖が認可したクライアント本人の操作主体。連鎖を通っていない（クライアントが無い）リクエストは 403 whois_failed。
func (h *Handler) liveActor(c *gin.Context) (domain.Actor, bool) {
	client, ok := middleware.ClientFrom(c.Request.Context())
	if !ok {
		h.failMessage(c, http.StatusForbidden, string(domain.CodeWhoisFailed), "接続元を特定できませんでした。")
		return domain.Actor{}, false
	}
	label := client.DisplayName
	if label == "" {
		label = client.LoginName
	}
	return domain.Actor{Kind: domain.ActorWeb, ClientID: client.ID, Label: label}, true
}

// Live は GET /live（ライブ操作のページ。文字だけ。声が使えない理由を data-voice-reason="host_only" で出す）。
func (h *Handler) Live(c *gin.Context) {
	who, ok := h.liveActor(c)
	if !ok {
		return
	}
	snap, has := h.d.Live.Live(c.Request.Context(), who)
	v := view.LivePage{
		Modes: liveview.Modes(domain.LiveModeAct), Controls: liveview.Controls(snap, has), Panel: liveview.Panel(snap, has),
		HostOnlyNote: liveview.HostOnlyNote,
	}
	h.render(c, http.StatusOK, pages.RemoteLive(v))
}

// LivePanel は GET /live/panel（1 秒ごとのポーリング。常にフラグメント）。クライアントが持つ版（panel_rev・ctl_rev）と同じなら 204 で、
// 何も差し替えない。状態が変わったら状態を返し、実行の有無が変わったときは入力欄も OOB で添える。
func (h *Handler) LivePanel(c *gin.Context) {
	who, ok := h.liveActor(c)
	if !ok {
		return
	}
	snap, has := h.d.Live.Live(c.Request.Context(), who)
	panel, ctl := liveview.Panel(snap, has), liveview.Controls(snap, has)
	samePanel, sameCtl := c.Query("panel_rev") == panel.Rev, c.Query("ctl_rev") == ctl.Rev
	switch {
	case samePanel && sameCtl:
		c.Header("Cache-Control", "no-store")
		c.Status(http.StatusNoContent)
	case sameCtl:
		h.render(c, http.StatusOK, organisms.LivePanel(panel))
	default:
		h.render(c, http.StatusOK, organisms.LivePanel(panel), organisms.LiveControlsOOB(ctl))
	}
}

// liveResult は開始・追加・停止の成功の応答: 入力欄（呼び出し元の #live-controls を差し替え）と状態（OOB）。
func (h *Handler) liveResult(c *gin.Context, who domain.Actor, toast string) {
	snap, has := h.d.Live.Live(c.Request.Context(), who)
	comps := []templ.Component{organisms.LiveControls(liveview.Controls(snap, has)), organisms.LivePanelOOB(liveview.Panel(snap, has))}
	if toast != "" {
		comps = append(comps, organisms.ToastOOB(view.Toast{Message: toast}))
	}
	h.render(c, http.StatusOK, comps...)
}

// failLive は開始・追加・停止の失敗を、data-error-code（と data-error-reason）付きのインラインアラートで返す。
func (h *Handler) failLive(c *gin.Context, err error) {
	f := liveview.Fail(err)
	if f.Code == string(domain.CodeInternal) {
		h.log.Error("web live action failed", "method", c.Request.Method, "path", c.Request.URL.Path, "error", err)
	}
	h.failAlert(c, f.Status, atoms.AlertProps{Tone: atoms.AlertDanger, Code: f.Code, Reason: f.Reason, Heading: "エラー", Message: f.Message, Dismissible: true})
}

// StartLive は POST /live/start（フォーム: mode・text）。タスクを始める。mode の無い送信は「操作する」。
func (h *Handler) StartLive(c *gin.Context) {
	who, ok := h.liveActor(c)
	if !ok {
		return
	}
	if !h.parseForm(c) {
		return
	}
	modeValue, _ := formValue(c, "mode")
	mode, ok := liveview.ParseMode(modeValue)
	if !ok {
		h.failLive(c, domain.ErrInvalidArgument)
		return
	}
	text, _ := formValue(c, "text")
	if _, err := h.d.Live.StartLive(c.Request.Context(), who, service.LiveStartInput{Mode: mode, Prompt: strings.TrimSpace(text)}); err != nil {
		h.failLive(c, err)
		return
	}
	h.liveResult(c, who, "")
}

// SayLive は POST /live/say（フォーム: task_id・text）。実行中のタスクへ指示を足す。「止めて」の類は次の操作の前に止まる。
func (h *Handler) SayLive(c *gin.Context) {
	who, ok := h.liveActor(c)
	if !ok {
		return
	}
	if !h.parseForm(c) {
		return
	}
	taskID, _ := formValue(c, "task_id")
	text, _ := formValue(c, "text")
	res, err := h.d.Live.Steer(c.Request.Context(), who, taskID, strings.TrimSpace(text))
	if err != nil {
		h.failLive(c, err)
		return
	}
	toast := ""
	if res == service.SteerStopped {
		toast = liveStoppedToast
	}
	h.liveResult(c, who, toast)
}

// StopLive は POST /live/stop（フォーム: task_id）。確認なしで止める（1 つの操作。終わっていれば何もしない）。
func (h *Handler) StopLive(c *gin.Context) {
	who, ok := h.liveActor(c)
	if !ok {
		return
	}
	if !h.parseForm(c) {
		return
	}
	taskID, _ := formValue(c, "task_id")
	if err := h.d.Live.Stop(c.Request.Context(), who, taskID); err != nil {
		h.failLive(c, err)
		return
	}
	h.liveResult(c, who, liveStopToast)
}
