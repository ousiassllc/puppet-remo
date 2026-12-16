package remote_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/handler/remote/remotetest"
	"github.com/ousiassllc/puppet-remo/internal/web/liveview"
	"github.com/ousiassllc/puppet-remo/internal/web/middleware"
)

// このファイルはリモートのライブ操作（#313。文字だけ）のテスト。声はホスト GUI の画面だけ（FR-LV08）。

func running(f *remotetest.Fakes) {
	f.Live.Snapshot = service.LiveSnapshot{TaskID: "T1", Mode: domain.LiveModeAct, Status: domain.TaskRunning, StepCount: 1, Heard: []string{"メモ帳を開いて"}, Active: true}
	f.Live.Has = true
}

func TestLivePageIsTextOnlyAndExplainsWhyVoiceIsUnavailable(t *testing.T) {
	r := newRig(t)
	res := r.get("/live")
	status(t, res, http.StatusOK)
	contains(t, res,
		`data-voice-reason="host_only"`, liveview.HostOnlyNote,
		`data-live-form="start"`, `hx-post="/live/start"`, `name="mode"`, "教えるだけ（操作しない）", `id="live-panel"`,
		// ヘッダーのナビ: ビューアへ戻れる。ライブ操作が現在のページ。
		`data-remote-nav`, `href="/viewer"`, `href="/live"`, `aria-current="page"`,
	)
	// マイクのボタン・声のカード・声のルートへの参照は、リモートのページには無い。
	lacks(t, res, "remo-live-voice", "live-voice.js", "/live/voice", "live-voice-card", "同意")
	// ビューアの映像のスクリプトも読み込まない。
	lacks(t, res, "screen-viewer.js")
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestViewerPageLinksToTheLivePage(t *testing.T) {
	r := newRig(t)
	res := r.get("/viewer")
	status(t, res, http.StatusOK)
	contains(t, res, `data-remote-nav`, `href="/live"`, "ライブ操作", "screen-viewer.js")
}

func TestLiveVoiceRoutesDoNotExistOnTheRemoteUI(t *testing.T) {
	r := newRig(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/live/voice/voice-1"},
		{http.MethodPost, "/live/voice"},
		{http.MethodPost, "/live/voice/voice-1/audio"},
		{http.MethodDelete, "/live/voice/voice-1"},
		{http.MethodPut, "/live/voice/consent"},
	} {
		if res := r.do(tc.method, tc.path, url.Values{}, middleware.CSRFHeader, "1"); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", tc.method, tc.path, res.StatusCode)
		}
	}
	if len(r.f.Live.Starts) != 0 {
		t.Error("nothing must have started")
	}
}

func TestStartLiveActsAsTheConnectedClient(t *testing.T) {
	tests := []struct {
		name     string
		form     url.Values
		wantMode domain.LiveMode
	}{
		{"act is the default", url.Values{"text": {" メモ帳を開いて "}}, domain.LiveModeAct},
		{"guide passes through", url.Values{"mode": {"guide"}, "text": {" メモ帳を開いて "}}, domain.LiveModeGuide},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			res := r.post("/live/start", tt.form, hx...)
			status(t, res, http.StatusOK)
			if len(r.f.Live.Starts) != 1 || r.f.Live.Starts[0].Mode != tt.wantMode || r.f.Live.Starts[0].Prompt != "メモ帳を開いて" {
				t.Fatalf("starts = %+v", r.f.Live.Starts)
			}
			// 主体は接続したクライアント本人（ClientID・表示名。web）。viewer_id には頼らない（WebSocket が無いと 5 分で失効する）。
			by := r.f.Live.By[0]
			if by.Kind != domain.ActorWeb || by.ClientID != testClient.ID || by.Label != testClient.DisplayName {
				t.Errorf("acting as %+v, want the web client %s", by, testClient.ID)
			}
			contains(t, res, `data-live-form="say"`, "data-live-stop", `id="live-panel"`, `hx-swap-oob="true"`)
			lacks(t, res, "remo-live-voice")
		})
	}
}

func TestLiveActionErrors(t *testing.T) {
	tests := []struct {
		name       string
		set        func(*remotetest.Fakes)
		target     string
		form       url.Values
		wantStatus int
		wantCode   string
		wantText   string
	}{
		{"agent disabled for this client", func(f *remotetest.Fakes) { f.Live.StartErr = domain.ErrAgentDisabled }, "/live/start", url.Values{"text": {"x"}},
			http.StatusConflict, "agent_disabled", "エージェントを使える状態ではありません"},
		{"lease held by other", func(f *remotetest.Fakes) { f.Live.StartErr = domain.ErrLeaseHeldByOther }, "/live/start", url.Values{"text": {"x"}},
			http.StatusConflict, "lease_held_by_other", "ほかのセッションが操作権を保持している"},
		{"kill switch", func(f *remotetest.Fakes) { f.Live.StartErr = domain.ErrKillSwitchActive }, "/live/start", url.Values{"text": {"x"}},
			http.StatusServiceUnavailable, "kill_switch_active", "キルスイッチが発動中です"},
		{"empty text", nil, "/live/start", url.Values{"text": {" "}},
			http.StatusBadRequest, "invalid_argument", "入力内容を確認してください"},
		{"unknown mode", nil, "/live/start", url.Values{"mode": {"fly"}, "text": {"x"}},
			http.StatusBadRequest, "invalid_argument", "入力内容を確認してください"},
		{"say to someone else's task", nil, "/live/say", url.Values{"task_id": {"nope"}, "text": {"x"}},
			http.StatusNotFound, "task_not_found", "すでに終わっています"},
		{"stop unknown task", nil, "/live/stop", url.Values{"task_id": {"nope"}},
			http.StatusNotFound, "task_not_found", "すでに終わっています"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(f *remotetest.Fakes) {
				if tt.set != nil {
					tt.set(f)
				}
			})
			res := r.post(tt.target, tt.form, hx...)
			failed(t, res, tt.wantStatus, tt.wantCode)
			contains(t, res, tt.wantText)
		})
	}
}

func TestSayAndStopLive(t *testing.T) {
	r := newRig(t, running)
	res := r.post("/live/say", url.Values{"task_id": {"T1"}, "text": {" 保存して "}}, hx...)
	status(t, res, http.StatusOK)
	if got := r.f.Live.Steers; len(got) != 1 || got[0] != "保存して" {
		t.Errorf("steers = %q", got)
	}
	contains(t, res, "保存して", `data-live-form="say"`)

	res = r.post("/live/say", url.Values{"task_id": {"T1"}, "text": {"ストップ"}}, hx...)
	status(t, res, http.StatusOK)
	contains(t, res, "止めます。次の操作の前に止まります。", `data-live-form="start"`)

	// 終わっているタスクの停止も成功（冪等）。1 つの操作で、確認のモーダルは無い。
	res = r.post("/live/stop", url.Values{"task_id": {"T1"}}, hx...)
	status(t, res, http.StatusOK)
	contains(t, res, "停止を要求しました。", `data-live-form="start"`)
}

func TestLivePanelPollOnlySwapsWhatChanged(t *testing.T) {
	r := newRig(t, running)
	first := r.get("/live/panel", hx...)
	status(t, first, http.StatusOK)
	contains(t, first, `id="live-panel"`, `hx-trigger="every 1s"`)
	v := url.Values{}
	for _, m := range regexp.MustCompile(`name="(panel_rev|ctl_rev)" value="([^"]*)"`).FindAllStringSubmatch(first.Body, -1) {
		v.Set(m[1], m[2])
	}
	if !v.Has("panel_rev") || !v.Has("ctl_rev") {
		t.Fatalf("revisions missing: %v", v)
	}
	status(t, r.get("/live/panel?"+v.Encode(), hx...), http.StatusNoContent)

	r.f.Live.Snapshot.Active, r.f.Live.Snapshot.Status = false, domain.TaskCompleted
	ended := r.get("/live/panel?"+v.Encode(), hx...)
	status(t, ended, http.StatusOK)
	contains(t, ended, `data-live-state="ended"`, `id="live-controls"`, `hx-swap-oob="true"`, `data-live-form="start"`)
	if strings.Contains(ended.Body, "<html") {
		t.Error("the poll must return a fragment")
	}
}

// postRaw は本文と Content-Type を指定して POST する（フォーム以外の本文・上限を超える本文を送るため）。
func (r *rig) postRaw(target, contentType string, body io.Reader) resp {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://"+testIP+":8765"+target, body)
	req.RemoteAddr = peer
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(middleware.CSRFHeader, "1")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	res := rec.Result()
	res.Request = req
	b, err := io.ReadAll(res.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	_ = res.Body.Close()
	return resp{Response: res, Body: string(b)}
}

// リモートの /live/* の POST も、ほかのフォームと同じ 1 MiB の本文の上限（parseForm）を持つ。上限を超える本文は、何も実行せず 400。
func TestLivePostsRejectABodyOverTheFormLimit(t *testing.T) {
	over := strings.Repeat("a", 1<<20)
	for _, tc := range []struct{ target, field string }{
		{"/live/start", "text"}, {"/live/say", "text"}, {"/live/stop", "task_id"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			r := newRig(t, running)
			form := url.Values{"task_id": {"T1"}, tc.field: {over}}
			res := r.postRaw(tc.target, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
			failed(t, res, http.StatusBadRequest, "invalid_argument")
			if len(r.f.Live.Starts) != 0 || len(r.f.Live.Steers) != 0 || len(r.f.Live.Stops) != 0 {
				t.Errorf("nothing must reach the service: starts=%d steers=%d stops=%d", len(r.f.Live.Starts), len(r.f.Live.Steers), len(r.f.Live.Stops))
			}
		})
	}
}

// マルチパートの本文は読まない（c.PostForm は 32 MiB までメモリに読み、超えるとディスクへ書き出す）。フォームの項目としても見えない。
func TestLivePostsDoNotReadMultipartBodies(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("text", "メモ帳を開いて")
	_ = mw.WriteField("mode", "act")
	_ = mw.Close()
	r := newRig(t)
	res := r.postRaw("/live/start", mw.FormDataContentType(), &body)
	failed(t, res, http.StatusBadRequest, "invalid_argument")
	if len(r.f.Live.Starts) != 0 {
		t.Errorf("a multipart field must not be read: %+v", r.f.Live.Starts)
	}
}
