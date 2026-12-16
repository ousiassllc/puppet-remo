package gui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/render"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/liveview"
	"github.com/ousiassllc/puppet-remo/internal/web/organisms"
	"github.com/ousiassllc/puppet-remo/internal/web/pages"
	"github.com/ousiassllc/puppet-remo/internal/web/view"
)

// このファイルはライブ操作（#313。FR-LV01〜LV11）の画面。タスクの開始・追加・停止は service.LiveAgent、声の入力は service.LiveVoice
// （OpenAI のリアルタイムの文字起こし）で、ここは描画と受け付けだけ。操作主体はいつもホスト（service.HostActor）。
// 声のルートはこのホスト GUI のルーターだけにあり、リモートのルーターには作らない（FR-LV08）。音声（PCM）は本文だけで受け、
// 応答・ログのどこにも出さない。

const (
	// maxVoiceChunkBytes は POST /live/voice/:id/audio の本文の上限（service.LiveVoice.Append の 1 回の上限と同じ 1 MiB）。
	maxVoiceChunkBytes = 1 << 20

	liveStoppedToast = "止めます。次の操作の前に止まります。"
	liveStopToast    = "停止を要求しました。"
)

// voiceReasonTexts は声を使えない理由（service.VoiceReason*）の説明と、解消できる画面への案内（FR-LV08〜LV11）。
var voiceReasonTexts = map[string]struct{ message, link, linkLabel string }{
	service.VoiceReasonAgentDisabled:  {"エージェントを使える状態ではないため、声は使えません。「エージェント」画面で、有効化・同意・接続方式を確認してください。", "/agent", "エージェントの設定を開く"},
	service.VoiceReasonConsentMissing: {"声を使うには、上の同意が必要です。", "", ""},
	service.VoiceReasonKeyMissing:     {"OpenAI の API キーを エージェント設定 で登録してください。（声の文字起こしは API キーだけで使えます）", "/agent", "エージェントの設定を開く"},
	service.VoiceReasonKillSwitch:     {"キルスイッチが発動中のため、声は使えません。", "", ""},
	service.VoiceReasonSessionInUse:   {"すでに声の入力が始まっています。", "", ""},
	// 声の入力を始めるときの OpenAI への接続の失敗（POST /live/voice が ErrAgentDisabled の detail.reason で返す）。
	service.VoiceErrorOpenAI:       {"OpenAI に接続できませんでした。通信の状態を確認して、もう一度押してください。", "", ""},
	service.VoiceErrorUnauthorized: {"API キーが拒否されました。エージェント設定で、OpenAI の API キーを確認してください。", "/agent", "エージェントの設定を開く"},
}

const voiceUnavailableFallback = "いまは声を使えません。"

// liveActor はライブ操作の操作主体（ホスト所有者）。
var liveActor = service.HostActor

// livePage はライブ操作のページ全体の表示。
func (h *Handler) livePage(ctx context.Context) view.LivePage {
	snap, has := h.d.Live.Live(ctx, liveActor)
	card := h.voiceCard(ctx)
	return view.LivePage{
		Chrome: h.chrome(ctx, view.NavLive), Modes: liveview.Modes(domain.LiveModeAct),
		Controls: liveview.Controls(snap, has), Panel: liveview.Panel(snap, has), Voice: &card,
	}
}

// voiceCard は声のカード。同意の有無は設定から、使えるかどうかは LiveVoice から読む。読めなかったときはカードは出し、
// 声を使えない扱いにする（ログに残す）。
func (h *Handler) voiceCard(ctx context.Context) view.LiveVoiceCard {
	card := view.LiveVoiceCard{}
	at, err := h.d.LiveVoiceSettings.VoiceConsent(ctx)
	if err != nil {
		h.log.Warn("read voice consent failed", "error", err)
	}
	card.Consent = at != nil
	card.ConsentAt = h.formatTimePtr(at, "")
	st, err := h.d.LiveVoice.Status(ctx)
	switch {
	case err != nil:
		h.log.Warn("read voice status failed", "error", err)
		card.Message = voiceUnavailableFallback
	case st.Available:
		card.Available = true
	default:
		card.Reason = st.Reason
		t, ok := voiceReasonTexts[st.Reason]
		card.Message, card.Link, card.LinkLabel = t.message, t.link, t.linkLabel
		if !ok {
			card.Message = voiceUnavailableFallback
		}
	}
	return card
}

// Live は GET /live（ライブ操作のページ）。
func (h *Handler) Live(c *gin.Context) {
	v := h.livePage(c.Request.Context())
	if fragmentRequest(c) {
		h.render(c, http.StatusOK, pages.LiveBoosted(v))
		return
	}
	h.render(c, http.StatusOK, pages.Live(v))
}

// LivePanel は GET /live/panel（1 秒ごとのポーリング。常にフラグメント）。クライアントが持つ版（panel_rev・ctl_rev）と同じなら 204 で、
// 何も差し替えない（押しかけたボタンを、変化のない更新で奪わない）。状態が変わったら状態を返し、実行の有無が変わったときは入力欄も OOB で添える。
func (h *Handler) LivePanel(c *gin.Context) {
	snap, has := h.d.Live.Live(c.Request.Context(), liveActor)
	panel, ctl := liveview.Panel(snap, has), liveview.Controls(snap, has)
	samePanel, sameCtl := c.Query("panel_rev") == panel.Rev, c.Query("ctl_rev") == ctl.Rev
	if samePanel && sameCtl {
		c.Status(http.StatusNoContent)
		return
	}
	if sameCtl {
		h.render(c, http.StatusOK, organisms.LivePanel(panel))
		return
	}
	h.render(c, http.StatusOK, organisms.LivePanel(panel), organisms.LiveControlsOOB(ctl))
}

// liveResult は開始・追加・停止の成功の応答: 入力欄（呼び出し元の #live-controls を差し替え）と状態（OOB）。
func (h *Handler) liveResult(c *gin.Context, toast string) {
	snap, has := h.d.Live.Live(c.Request.Context(), liveActor)
	comps := []templ.Component{organisms.LiveControls(liveview.Controls(snap, has)), organisms.LivePanelOOB(liveview.Panel(snap, has))}
	if toast != "" {
		comps = append(comps, organisms.ToastOOB(infoToast(toast)))
	}
	h.render(c, http.StatusOK, comps...)
}

// failLive は開始・追加・停止の失敗を、data-error-code（と data-error-reason）付きのインラインアラートで返す。
func (h *Handler) failLive(c *gin.Context, err error) {
	f := liveview.Fail(err)
	if f.Code == string(domain.CodeInternal) {
		h.log.Error("gui live action failed", "method", c.Request.Method, "path", c.Request.URL.Path, "error", err)
	}
	if f.Status == http.StatusBadRequest {
		f.Status = http.StatusUnprocessableEntity // 入力の不備は、他の GUI のフォームと同じ 422
	}
	alert := errorAlert(f.Code, f.Message)
	alert.Reason = f.Reason
	h.failAlert(c, f.Status, alert)
}

// StartLive は POST /live/start（フォーム: mode・text）。タスクを始める。mode の無い送信は「操作する」。
func (h *Handler) StartLive(c *gin.Context) {
	mode, ok := liveview.ParseMode(c.PostForm("mode"))
	if !ok {
		h.failLive(c, domain.ErrInvalidArgument)
		return
	}
	if _, err := h.d.Live.StartLive(c.Request.Context(), liveActor, service.LiveStartInput{Mode: mode, Prompt: strings.TrimSpace(c.PostForm("text"))}); err != nil {
		h.failLive(c, err)
		return
	}
	h.liveResult(c, "")
}

// SayLive は POST /live/say（フォーム: task_id・text）。実行中のタスクへ指示を足す。「止めて」の類は次の操作の前に止まる。
func (h *Handler) SayLive(c *gin.Context) {
	res, err := h.d.Live.Steer(c.Request.Context(), liveActor, c.PostForm("task_id"), strings.TrimSpace(c.PostForm("text")))
	if err != nil {
		h.failLive(c, err)
		return
	}
	toast := ""
	if res == service.SteerStopped {
		toast = liveStoppedToast
	}
	h.liveResult(c, toast)
}

// StopLive は POST /live/stop（フォーム: task_id）。確認なしで止める（1 つの操作。終わっていれば何もしない）。
func (h *Handler) StopLive(c *gin.Context) {
	if err := h.d.Live.Stop(c.Request.Context(), liveActor, c.PostForm("task_id")); err != nil {
		h.failLive(c, err)
		return
	}
	h.liveResult(c, liveStopToast)
}

// SetVoiceConsent は PUT /live/voice/consent（フォーム: consent。チェックがあれば同意、無ければ取り消し）。
// 記録・監査（live.voice_consent）は service が行い、応答は声のカードの描き直し。
func (h *Handler) SetVoiceConsent(c *gin.Context) {
	granted := checked(c, "consent")
	ctx := c.Request.Context()
	if err := h.d.LiveVoiceSettings.SetVoiceConsent(ctx, granted); err != nil {
		// 保存に失敗しても、ブラウザーのチェックは変わってしまっている。声のカードを保存済みの状態で描き直して、表示を実際に合わせる。
		h.fail(c, err, organisms.LiveVoiceCardOOB(h.voiceCard(ctx)))
		return
	}
	toast := "声の同意を取り消しました。"
	if granted {
		toast = "声の同意を記録しました。"
	}
	h.render(c, http.StatusOK, organisms.LiveVoiceCard(h.voiceCard(ctx)), organisms.ToastOOB(infoToast(toast)))
}

// ---- 声（JSON。<remo-live-voice> が呼ぶ） ----

// voiceStarted は POST /live/voice の成功の応答。
type voiceStarted struct {
	ID string `json:"id"`
}

// voiceSnapshot は GET /live/voice/:id の応答（service.VoiceSnapshot の写し）。Error は失敗の理由コード、ErrorMessage はその説明。
type voiceSnapshot struct {
	Seq          int                `json:"seq"`
	State        service.VoiceState `json:"state"`
	Partial      string             `json:"partial"`
	Heard        []string           `json:"heard"`
	TaskID       string             `json:"task_id"`
	Error        string             `json:"error"`
	ErrorMessage string             `json:"error_message,omitempty"`
}

// voiceProblem は声のルートの失敗の応答（problem+json。API 仕様 §2）。Detail は利用者向けの固定文、Reason は使えない理由のコード
// （service.VoiceReason*。あれば）。
type voiceProblem struct {
	Type   string      `json:"type"`
	Title  string      `json:"title"`
	Status int         `json:"status"`
	Detail string      `json:"detail"`
	Code   domain.Code `json:"code"`
	Reason string      `json:"reason,omitempty"`
}

// voiceErrorTexts は声の入力が終わった理由コード（VoiceSnapshot.Error。service.VoiceReason*・VoiceError*）の説明。
var voiceErrorTexts = map[string]string{
	service.VoiceErrorOpenAI:          "OpenAI との通信でエラーが起きたため、声の入力を終えました。",
	service.VoiceErrorUnauthorized:    "OpenAI が API キーを拒否したため、声の入力を終えました。エージェント設定で API キーを確認してください。",
	service.VoiceErrorIdle:            "音声が一定時間届かなかったため、声の入力を終えました。",
	service.VoiceErrorAgentDisabled:   "エージェントを使える状態ではなくなったため、声の入力を終えました。",
	service.VoiceReasonConsentMissing: "声の同意が取り消されたため、声の入力を終えました。",
	service.VoiceReasonKillSwitch:     "キルスイッチが発動したため、声の入力を終えました。",
}

// voiceErrorFallback は未知の理由コードの文。コード自体は利用者に見せない。
const voiceErrorFallback = "声の入力を終えました。"

func voiceErrorMessage(code string) string {
	if code == "" {
		return ""
	}
	if m, ok := voiceErrorTexts[code]; ok {
		return m
	}
	return voiceErrorFallback
}

// failVoice は声のルートの失敗を problem+json で返す。ステータスは domain.Code の対応表に従い、対象（セッション）が無いときは 404。
func (h *Handler) failVoice(c *gin.Context, err error) {
	p := voiceProblemFor(err)
	if p.Status >= http.StatusInternalServerError && p.Code == domain.CodeInternal {
		h.log.Error("gui voice action failed", "method", c.Request.Method, "path", c.Request.URL.Path, "error", err)
	}
	writeVoiceProblem(c, p)
}

func writeVoiceProblem(c *gin.Context, p voiceProblem) {
	c.Render(p.Status, render.Data{ContentType: "application/problem+json", Data: mustJSON(p)})
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // 文字列と数だけの値は、直列化に失敗しない
	}
	return b
}

func voiceProblemFor(err error) voiceProblem {
	if errors.Is(err, service.ErrNotFound) {
		return newVoiceProblem(http.StatusNotFound, domain.Code(codeNotFound), "声の入力が見つかりません。すでに終わっています。", "")
	}
	f := liveview.Fail(err)
	reason := f.Reason
	if t, ok := voiceReasonTexts[reason]; ok && f.Code == string(domain.CodeAgentDisabled) {
		f.Message = t.message
	}
	if f.Code == string(domain.CodeInvalidArgument) {
		f.Message = "音声を受け付けられませんでした。もう一度押してください。" // liveview の文は文字の指示（1〜10000 文字）の説明で、声には当たらない
	}
	return newVoiceProblem(f.Status, domain.Code(f.Code), f.Message, reason)
}

func newVoiceProblem(status int, code domain.Code, detail, reason string) voiceProblem {
	return voiceProblem{Type: "urn:puppet-remo:error:" + string(code), Title: detail, Status: status, Detail: detail, Code: code, Reason: reason}
}

// StartVoice は POST /live/voice（フォーム: mode）。声の入力を始めて {"id": …} を返す。使えないときは理由つきの problem+json。
func (h *Handler) StartVoice(c *gin.Context) {
	mode, ok := liveview.ParseMode(c.PostForm("mode"))
	if !ok {
		h.failVoice(c, domain.ErrInvalidArgument)
		return
	}
	id, err := h.d.LiveVoice.Start(c.Request.Context(), mode)
	if err != nil {
		h.failVoice(c, err)
		return
	}
	c.JSON(http.StatusOK, voiceStarted{ID: id})
}

// AppendVoice は POST /live/voice/:id/audio（本文: 16bit PCM・24kHz・モノラル・リトルエンディアン。application/octet-stream、1 MiB まで）。
// 受け取ったら 204。音声は応答にもログにも出さない。
func (h *Handler) AppendVoice(c *gin.Context) {
	if c.ContentType() != "application/octet-stream" {
		writeVoiceProblem(c, newVoiceProblem(http.StatusUnsupportedMediaType, domain.CodeInvalidArgument, "音声は application/octet-stream で送ってください。", ""))
		return
	}
	// 1 MiB を超える本文は、ルーターの LimitBody（router.GUIMaxBodyBytes）が先に 413（text/plain）で断る。ここへ届いた読み込みの失敗・空の本文は 400。
	pcm, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxVoiceChunkBytes))
	if err != nil || len(pcm) == 0 {
		h.failVoice(c, domain.ErrInvalidArgument)
		return
	}
	if err := h.d.LiveVoice.Append(c.Request.Context(), c.Param("id"), pcm); err != nil {
		h.failVoice(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// PollVoice は GET /live/voice/:id（声の入力の今の様子。画面が 300 ms ごとに取る）。
func (h *Handler) PollVoice(c *gin.Context) {
	s, err := h.d.LiveVoice.Poll(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.failVoice(c, err)
		return
	}
	heard := s.Heard
	if heard == nil {
		heard = []string{}
	}
	c.JSON(http.StatusOK, voiceSnapshot{
		Seq: s.Seq, State: s.State, Partial: s.Partial, Heard: heard, TaskID: s.TaskID, Error: s.Error, ErrorMessage: voiceErrorMessage(s.Error),
	})
}

// StopVoice は DELETE /live/voice/:id（声の入力を終える。実行中のタスクは止めない）。終わっていても 204。
func (h *Handler) StopVoice(c *gin.Context) {
	if err := h.d.LiveVoice.Stop(c.Request.Context(), c.Param("id")); err != nil && !errors.Is(err, service.ErrNotFound) {
		h.failVoice(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
