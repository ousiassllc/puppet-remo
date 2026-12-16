package gui_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/handler/gui/guitest"
)

// このファイルはライブ操作（#313）の画面（/live）と、声の JSON のルート（/live/voice*）のテスト。

// running はタスクが実行中の状態にする（届けた指示 1 つ）。
func running(f *guitest.Fakes) {
	f.Live.Snapshot = service.LiveSnapshot{TaskID: "T1", Mode: domain.LiveModeAct, Status: domain.TaskRunning, StepCount: 2, Marks: 1, Heard: []string{"メモ帳を開いて"}, Active: true}
	f.Live.Has = true
}

func TestLivePageShowsTheFormsAndTheVoiceCard(t *testing.T) {
	r := newRig(t)
	res := r.get("/live")
	status(t, res, http.StatusOK)
	contains(t, res,
		`data-live-form="start"`, `hx-post="/live/start"`, `name="mode"`, `value="act" checked`, `value="guide"`, "教えるだけ（操作しない）",
		`<remo-live-voice start-url="/live/voice"`, `hx-put="/live/voice/consent"`, "OpenAI",
		`data-live-state="none"`, `aria-current="page"`, "ライブ操作",
	)
	lacks(t, res, `data-live-form="say"`, `data-live-stop`, `data-voice-reason`)

	// サイドバーの遷移（hx-boost）は #main の中身だけ。
	frag := r.get("/live", "HX-Request", "true", "HX-Boosted", "true")
	status(t, frag, http.StatusOK)
	contains(t, frag, `data-live-form="start"`)
	lacks(t, frag, "<html")
}

func TestLivePageWhileATaskIsRunningOffersSayAndAlwaysVisibleStop(t *testing.T) {
	r := newRig(t, running)
	res := r.get("/live")
	status(t, res, http.StatusOK)
	contains(t, res, `data-live-form="say"`, `hx-post="/live/say"`, `value="T1"`, `hx-post="/live/stop"`, "data-live-stop", `data-live-state="active"`, "メモ帳を開いて", "実行中")
	lacks(t, res, `data-live-form="start"`)
	// 停止は 1 つの操作: 確認のモーダルを経ない。
	lacks(t, res, "/live/stop/confirm")
}

func TestLivePageVoiceCardStates(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(*guitest.Fakes)
		want     []string
		wantNone []string
	}{
		{"consent missing", func(f *guitest.Fakes) {
			f.LiveVoiceSettings.At = nil
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonConsentMissing}
		}, []string{`data-voice-reason="voice_consent_missing"`, "声を使うには、上の同意が必要です", `data-voice-consent="false"`}, []string{"<remo-live-voice"}},
		{"key missing", func(f *guitest.Fakes) {
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonKeyMissing}
		}, []string{`data-voice-reason="openai_key_missing"`, "OpenAI の API キーを エージェント設定 で登録してください", `href="/agent"`}, []string{"<remo-live-voice"}},
		{"agent disabled", func(f *guitest.Fakes) {
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonAgentDisabled}
		}, []string{`data-voice-reason="agent_disabled"`, "エージェントを使える状態ではない"}, []string{"<remo-live-voice"}},
		{"kill switch", func(f *guitest.Fakes) {
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonKillSwitch}
		}, []string{`data-voice-reason="kill_switch"`, "キルスイッチが発動中"}, []string{"<remo-live-voice"}},
		{"session in use", func(f *guitest.Fakes) {
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonSessionInUse}
		}, []string{`data-voice-reason="voice_session_in_use"`, "すでに声の入力が始まっています"}, []string{"<remo-live-voice"}},
		{"unknown reason", func(f *guitest.Fakes) {
			f.LiveVoice.StatusV = service.VoiceStatus{Reason: "something_new"}
		}, []string{`data-voice-reason="something_new"`, "いまは声を使えません"}, []string{"<remo-live-voice"}},
		{"status unreadable", func(f *guitest.Fakes) { f.LiveVoice.StatusErr = errors.New("boom") },
			[]string{"いまは声を使えません"}, []string{"<remo-live-voice", "boom"}},
		{"available", func(*guitest.Fakes) {}, []string{"<remo-live-voice", `data-voice-consent="true"`, "同意した日時"}, []string{"data-voice-reason"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(f *guitest.Fakes) {
				consent := f.Clock.Now()
				f.LiveVoiceSettings.At = &consent
			}, tt.setup)
			res := r.get("/live")
			status(t, res, http.StatusOK)
			contains(t, res, tt.want...)
			lacks(t, res, tt.wantNone...)
		})
	}
}

func TestStartLive(t *testing.T) {
	tests := []struct {
		name     string
		form     url.Values
		wantMode domain.LiveMode
	}{
		{"act is the default", url.Values{"text": {" メモ帳を開いて "}}, domain.LiveModeAct},
		{"act", url.Values{"mode": {"act"}, "text": {"メモ帳を開いて"}}, domain.LiveModeAct},
		{"guide passes through", url.Values{"mode": {"guide"}, "text": {"メモ帳を開いて"}}, domain.LiveModeGuide},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			res := r.post("/live/start", tt.form, hx...)
			status(t, res, http.StatusOK)
			if len(r.f.Live.Starts) != 1 {
				t.Fatalf("starts = %d", len(r.f.Live.Starts))
			}
			got := r.f.Live.Starts[0]
			if got.Mode != tt.wantMode || got.Prompt != "メモ帳を開いて" {
				t.Errorf("start input = %+v, want mode %q and the trimmed prompt", got, tt.wantMode)
			}
			if by := r.f.Live.By[0]; by.Kind != domain.ActorHost {
				t.Errorf("acting as %+v, want the host", by)
			}
			// 入力欄は「足す」に替わり、状態（#live-panel）が OOB で添えられる。
			contains(t, res, `id="live-controls"`, `data-live-form="say"`, "data-live-stop", `hx-swap-oob="true"`, `id="live-panel"`, "メモ帳を開いて")
		})
	}
}

func TestLiveActionErrorsAreAlertsWithTheirCodes(t *testing.T) {
	disabled := domain.NewError(domain.CodeAgentDisabled, "disabled", map[string]any{"reason": "chatgpt_not_signed_in"})
	tests := []struct {
		name       string
		set        func(*guitest.Fakes)
		do         func(*rig) resp
		wantStatus int
		wantCode   string
		wantText   string
	}{
		{"agent disabled", func(f *guitest.Fakes) { f.Live.StartErr = disabled },
			func(r *rig) resp { return r.post("/live/start", url.Values{"text": {"x"}}, hx...) },
			http.StatusConflict, "agent_disabled", "エージェントを使える状態ではありません"},
		{"lease held by other", func(f *guitest.Fakes) { f.Live.StartErr = domain.ErrLeaseHeldByOther },
			func(r *rig) resp { return r.post("/live/start", url.Values{"text": {"x"}}, hx...) },
			http.StatusConflict, "lease_held_by_other", "ほかのセッションが操作権を保持している"},
		{"kill switch", func(f *guitest.Fakes) { f.Live.StartErr = domain.ErrKillSwitchActive },
			func(r *rig) resp { return r.post("/live/start", url.Values{"text": {"x"}}, hx...) },
			http.StatusServiceUnavailable, "kill_switch_active", "キルスイッチが発動中です"},
		{"empty text", nil,
			func(r *rig) resp { return r.post("/live/start", url.Values{"text": {"  "}}, hx...) },
			http.StatusUnprocessableEntity, "invalid_argument", "入力内容を確認してください"},
		{"unknown mode", nil,
			func(r *rig) resp { return r.post("/live/start", url.Values{"mode": {"fly"}, "text": {"x"}}, hx...) },
			http.StatusUnprocessableEntity, "invalid_argument", "入力内容を確認してください"},
		{"say to a task that is gone", nil,
			func(r *rig) resp { return r.post("/live/say", url.Values{"task_id": {"nope"}, "text": {"x"}}, hx...) },
			http.StatusNotFound, "task_not_found", "すでに終わっています"},
		{"stop an unknown task", nil,
			func(r *rig) resp { return r.post("/live/stop", url.Values{"task_id": {"nope"}}, hx...) },
			http.StatusNotFound, "task_not_found", "すでに終わっています"},
		{"unexpected failure hides the cause", func(f *guitest.Fakes) { f.Live.StartErr = errors.New("db password leaked") },
			func(r *rig) resp { return r.post("/live/start", url.Values{"text": {"x"}}, hx...) },
			http.StatusInternalServerError, "internal", "内部エラーが発生しました"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(f *guitest.Fakes) {
				if tt.set != nil {
					tt.set(f)
				}
			})
			res := tt.do(r)
			status(t, res, tt.wantStatus)
			contains(t, res, `data-error-code="`+tt.wantCode+`"`, tt.wantText)
			lacks(t, res, "db password leaked")
			if got := res.Header.Get("HX-Retarget"); got != "#alert-root" {
				t.Errorf("HX-Retarget = %q, want #alert-root", got)
			}
		})
	}
}

func TestStartLiveFailureCarriesTheDetailReason(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		f.Live.StartErr = domain.NewError(domain.CodeAgentDisabled, "disabled", map[string]any{"reason": "chatgpt_not_signed_in"})
	})
	contains(t, r.post("/live/start", url.Values{"text": {"x"}}, hx...), `data-error-reason="chatgpt_not_signed_in"`)
}

func TestSayLiveDeliversTheTextAndStopPhrasesStop(t *testing.T) {
	r := newRig(t, running)
	res := r.post("/live/say", url.Values{"task_id": {"T1"}, "text": {" 次は保存して "}}, hx...)
	status(t, res, http.StatusOK)
	if got := r.f.Live.Steers; len(got) != 1 || got[0] != "次は保存して" {
		t.Errorf("steers = %q", got)
	}
	contains(t, res, `data-live-form="say"`, "次は保存して")
	lacks(t, res, "止めます")

	// 「止めて」の類は決め打ちで止まり、入力欄は「始める」に戻る。
	res = r.post("/live/say", url.Values{"task_id": {"T1"}, "text": {"止めて"}}, hx...)
	status(t, res, http.StatusOK)
	contains(t, res, "止めます。次の操作の前に止まります。", `data-live-form="start"`)
	lacks(t, res, `data-live-form="say"`)
}

func TestStopLiveStopsWithoutAConfirmationAndIsIdempotent(t *testing.T) {
	r := newRig(t, running)
	res := r.post("/live/stop", url.Values{"task_id": {"T1"}}, hx...)
	status(t, res, http.StatusOK)
	contains(t, res, `data-live-form="start"`, "停止を要求しました。", `data-live-state="ended"`)
	lacks(t, res, "data-live-stop")
	if got := r.f.Live.Stops; len(got) != 1 || got[0] != "T1" {
		t.Errorf("stops = %q", got)
	}
	// 終わっているタスクを、もう一度止めても成功。
	status(t, r.post("/live/stop", url.Values{"task_id": {"T1"}}, hx...), http.StatusOK)
}

var revPattern = regexp.MustCompile(`name="(panel_rev|ctl_rev)" value="([^"]*)"`)

// revs は応答の本文から、クライアントが次の poll に付ける版（panel_rev・ctl_rev）を読む。
func revs(t *testing.T, body string) url.Values {
	t.Helper()
	v := url.Values{}
	for _, m := range revPattern.FindAllStringSubmatch(body, -1) {
		v.Set(m[1], m[2])
	}
	if !v.Has("panel_rev") || !v.Has("ctl_rev") {
		t.Fatalf("no revisions in the body: %v\n%s", v, body)
	}
	return v
}

func TestLivePanelPollOnlySwapsWhatChanged(t *testing.T) {
	r := newRig(t, running)
	first := r.get("/live/panel", hx...)
	status(t, first, http.StatusOK)
	contains(t, first, `id="live-panel"`, `hx-trigger="every 1s"`, "ステップ")
	lacks(t, first, "<html")
	v := revs(t, first.Body)

	// 何も変わらなければ 204（押しかけたボタンを奪わない）。
	same := r.get("/live/panel?"+v.Encode(), hx...)
	status(t, same, http.StatusNoContent)

	// 指示が増えた: 状態だけ差し替える（実行中のままなので入力欄は触らない）。
	r.f.Live.Snapshot.Heard = append(r.f.Live.Snapshot.Heard, "ついでにコピーして")
	r.f.Live.Snapshot.Marks = 3
	changed := r.get("/live/panel?"+v.Encode(), hx...)
	status(t, changed, http.StatusOK)
	contains(t, changed, "ついでにコピーして")
	lacks(t, changed, `id="live-controls"`)

	// タスクが終わった: 状態に加えて、入力欄を「始める」に OOB で差し替える。
	r.f.Live.Snapshot.Active, r.f.Live.Snapshot.Status = false, domain.TaskCompleted
	r.f.Live.Snapshot.Result = "書きました"
	ended := r.get("/live/panel?"+v.Encode(), hx...)
	status(t, ended, http.StatusOK)
	contains(t, ended, `data-live-state="ended"`, "書きました", `id="live-controls"`, `hx-swap-oob="true"`, `data-live-form="start"`)
}

func TestLivePanelShowsAnEndedTasksErrorWithTheExistingWording(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		f.Live.Snapshot = service.LiveSnapshot{TaskID: "T1", Mode: domain.LiveModeGuide, Status: domain.TaskDenied, ErrorCode: "approval_denied", Heard: []string{"支払って"}}
		f.Live.Has = true
	})
	res := r.get("/live/panel", hx...)
	contains(t, res, `data-live-error="approval_denied"`, "ホストが承認を拒否した", "承認が拒否された", "教えるだけ（操作しない）")
	// 結果（最終回答）は無いので、モデルの申告の注意は出さない。
	lacks(t, res, "data-live-result")
}

func TestSetVoiceConsentRecordsAndRerendersTheCard(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { f.LiveVoiceSettings.At = nil })
	res := r.do(http.MethodPut, "/live/voice/consent", url.Values{"consent": {"on"}}, hx...)
	status(t, res, http.StatusOK)
	if got := r.f.LiveVoiceSettings.Calls; len(got) != 1 || !got[0] {
		t.Fatalf("calls = %v, want [true]", got)
	}
	contains(t, res, `id="live-voice-card"`, `data-voice-consent="true"`, "声の同意を記録しました。")

	// チェックを外した送信（consent なし）は取り消し。
	res = r.do(http.MethodPut, "/live/voice/consent", url.Values{}, hx...)
	status(t, res, http.StatusOK)
	if got := r.f.LiveVoiceSettings.Calls; len(got) != 2 || got[1] {
		t.Fatalf("calls = %v, want [true false]", got)
	}
	contains(t, res, `data-voice-consent="false"`, "声の同意を取り消しました。")
	lacks(t, res, "同意した日時")
}

func TestSetVoiceConsentFailureIsAnAlert(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		f.LiveVoiceSettings.WriteErr = domain.NewError(domain.CodeAuditUnavailable, "audit down", nil)
	})
	res := r.do(http.MethodPut, "/live/voice/consent", url.Values{"consent": {"on"}}, hx...)
	status(t, res, http.StatusServiceUnavailable)
	contains(t, res, `data-error-code="audit_unavailable"`)
}

// ---- 声の JSON ----

func (r *rig) raw(method, target, contentType string, body []byte) (int, string, http.Header) {
	r.t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	b, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return rec.Code, string(b), rec.Header()
}

func decode(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	return m
}

func TestStartVoiceReturnsTheSessionID(t *testing.T) {
	r := newRig(t)
	code, body, hdr := r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=guide"))
	if code != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("status %d, content type %q\n%s", code, hdr.Get("Content-Type"), body)
	}
	if id := decode(t, body)["id"]; id != "voice-1" {
		t.Errorf("id = %v", id)
	}
	if got := r.f.LiveVoice.Modes; len(got) != 1 || got[0] != domain.LiveModeGuide {
		t.Errorf("modes = %v, want [guide]", got)
	}
}

func TestStartVoiceUnavailableIsAProblemWithTheReason(t *testing.T) {
	tests := []struct {
		reason, wantDetail string
	}{
		{service.VoiceReasonKeyMissing, "OpenAI の API キーを エージェント設定 で登録してください"},
		{service.VoiceReasonConsentMissing, "声を使うには、上の同意が必要です"},
		{service.VoiceReasonKillSwitch, "キルスイッチが発動中のため、声は使えません"},
		{service.VoiceErrorOpenAI, "OpenAI に接続できませんでした"},
		{service.VoiceErrorUnauthorized, "API キーが拒否されました"},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			r := newRig(t, func(f *guitest.Fakes) { f.LiveVoice.StatusV = service.VoiceStatus{Reason: tt.reason} })
			code, body, hdr := r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
			if code != http.StatusConflict || hdr.Get("Content-Type") != "application/problem+json" {
				t.Fatalf("status %d, content type %q\n%s", code, hdr.Get("Content-Type"), body)
			}
			p := decode(t, body)
			if p["code"] != "agent_disabled" || p["reason"] != tt.reason || !strings.Contains(p["detail"].(string), tt.wantDetail) {
				t.Errorf("problem = %v", p)
			}
		})
	}
}

func TestStartVoiceRejectsAnUnknownMode(t *testing.T) {
	r := newRig(t)
	code, body, _ := r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=fly"))
	if code != http.StatusBadRequest || decode(t, body)["code"] != "invalid_argument" {
		t.Errorf("status %d\n%s", code, body)
	}
	if len(r.f.LiveVoice.Modes) != 0 {
		t.Error("an invalid mode must not start a session")
	}
}

func TestAppendVoiceAudio(t *testing.T) {
	pcm := bytes.Repeat([]byte{0x01, 0x02}, 2400)
	start := func(r *rig) {
		t.Helper()
		if code, body, _ := r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act")); code != http.StatusOK {
			t.Fatalf("start: %d %s", code, body)
		}
	}
	tests := []struct {
		name        string
		session     string
		contentType string
		body        []byte
		wantStatus  int
		wantAudio   int
	}{
		{"accepted", "voice-1", "application/octet-stream", pcm, http.StatusNoContent, 1},
		{"content type parameters are ignored", "voice-1", "application/octet-stream; charset=binary", pcm, http.StatusNoContent, 1},
		{"exactly the 1 MiB limit", "voice-1", "application/octet-stream", make([]byte, 1<<20), http.StatusNoContent, 1},
		// 413（text/plain）は、ハンドラの前のルーターの LimitBody が返す（router の TestGUIVoiceAudioBodyLimit）。ハンドラだけでも、超過は音声を受けずに断る。
		{"over the limit", "voice-1", "application/octet-stream", make([]byte, 1<<20+1), http.StatusBadRequest, 0},
		{"wrong content type", "voice-1", "audio/wav", pcm, http.StatusUnsupportedMediaType, 0},
		{"no content type", "voice-1", "", pcm, http.StatusUnsupportedMediaType, 0},
		{"form content type is not audio", "voice-1", "application/x-www-form-urlencoded", pcm, http.StatusUnsupportedMediaType, 0},
		{"empty body", "voice-1", "application/octet-stream", nil, http.StatusBadRequest, 0},
		{"unknown session", "nope", "application/octet-stream", pcm, http.StatusNotFound, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			start(r)
			code, body, hdr := r.raw(http.MethodPost, "/live/voice/"+tt.session+"/audio", tt.contentType, tt.body)
			if code != tt.wantStatus {
				t.Fatalf("status = %d, want %d\n%s", code, tt.wantStatus, body)
			}
			if code >= 400 && hdr.Get("Content-Type") != "application/problem+json" {
				t.Errorf("an error must be problem+json, got %q", hdr.Get("Content-Type"))
			}
			if code == http.StatusNoContent && body != "" {
				t.Errorf("204 must have no body, got %d bytes", len(body))
			}
			if got := len(r.f.LiveVoice.Audio); got != tt.wantAudio {
				t.Errorf("audio chunks reaching the service = %d, want %d", got, tt.wantAudio)
			}
		})
	}
}

func TestAppendVoiceHandsTheExactBytesToTheService(t *testing.T) {
	r := newRig(t)
	r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
	want := []byte{0x00, 0x80, 0xff, 0x7f, 0x01, 0x00}
	if code, body, _ := r.raw(http.MethodPost, "/live/voice/voice-1/audio", "application/octet-stream", want); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	if got := r.f.LiveVoice.Audio; len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Errorf("audio = %v, want %v", got, want)
	}
}

func TestPollVoiceJSONShape(t *testing.T) {
	r := newRig(t)
	r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))

	// 途中の文字だけ・確定なし: heard は null でなく空の配列。
	r.f.LiveVoice.Snap = service.VoiceSnapshot{Seq: 2, State: service.VoiceSpeaking, Partial: "メモ帳を"}
	code, body, hdr := r.raw(http.MethodGet, "/live/voice/voice-1", "", nil)
	if code != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("status %d %q\n%s", code, hdr.Get("Content-Type"), body)
	}
	m := decode(t, body)
	if m["seq"] != float64(2) || m["state"] != "speaking" || m["partial"] != "メモ帳を" || m["task_id"] != "" || m["error"] != "" {
		t.Errorf("snapshot = %v", m)
	}
	if heard, ok := m["heard"].([]any); !ok || len(heard) != 0 {
		t.Errorf("heard = %#v, want an empty array", m["heard"])
	}
	if _, has := m["error_message"]; has {
		t.Error("error_message must be omitted when there is no error")
	}

	// 確定した発話・タスク・終わった理由。
	r.f.LiveVoice.Snap = service.VoiceSnapshot{Seq: 9, State: service.VoiceClosed, Heard: []string{"こんにちは", "メモ帳を開いて"}, TaskID: "T1", Error: "openai_error"}
	_, body, _ = r.raw(http.MethodGet, "/live/voice/voice-1", "", nil)
	m = decode(t, body)
	if m["state"] != "closed" || m["task_id"] != "T1" || m["error"] != "openai_error" || !strings.Contains(m["error_message"].(string), "OpenAI との通信でエラー") {
		t.Errorf("snapshot = %v", m)
	}
	if heard := m["heard"].([]any); len(heard) != 2 || heard[1] != "メモ帳を開いて" {
		t.Errorf("heard = %v", heard)
	}

	// 知らないセッションは 404（problem+json）。
	code, body, _ = r.raw(http.MethodGet, "/live/voice/nope", "", nil)
	if code != http.StatusNotFound || decode(t, body)["code"] != "not_found" {
		t.Errorf("unknown session: %d %s", code, body)
	}
}

func TestStopVoiceIsIdempotent(t *testing.T) {
	r := newRig(t)
	r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
	if code, body, _ := r.raw(http.MethodDelete, "/live/voice/voice-1", "", nil); code != http.StatusNoContent || body != "" {
		t.Fatalf("delete: %d %q", code, body)
	}
	if got := r.f.LiveVoice.Stopped; len(got) != 1 || got[0] != "voice-1" {
		t.Errorf("stopped = %v", got)
	}
	// すでに終わった（サービスが ErrNotFound を返す）セッションも 204。
	r.f.LiveVoice.StopErr = service.ErrNotFound
	if code, _, _ := r.raw(http.MethodDelete, "/live/voice/voice-1", "", nil); code != http.StatusNoContent {
		t.Errorf("delete of a finished session: %d", code)
	}
	// それ以外の失敗は隠さない（内部の文言は出さない）。
	r.f.LiveVoice.StopErr = errors.New("socket on fire")
	code, body, _ := r.raw(http.MethodDelete, "/live/voice/voice-1", "", nil)
	if code != http.StatusInternalServerError || strings.Contains(body, "socket on fire") {
		t.Errorf("delete failure: %d %s", code, body)
	}
}

// 声の入力が終わった理由コード（サービスが VoiceSnapshot.Error に入れる値）は、すべて固定の説明になる。生のコードは出さない。
func TestPollVoiceExplainsEveryClosingReasonWithoutTheRawCode(t *testing.T) {
	tests := []struct{ code, want string }{
		{service.VoiceReasonConsentMissing, "声の同意が取り消された"},
		{service.VoiceReasonKillSwitch, "キルスイッチが発動した"},
		{service.VoiceErrorIdle, "一定時間届かなかった"},
		{service.VoiceErrorOpenAI, "OpenAI との通信でエラー"},
		{service.VoiceErrorUnauthorized, "API キーを拒否した"},
		{service.VoiceErrorAgentDisabled, "エージェントを使える状態ではなくなった"},
		{"something_new", "声の入力を終えました。"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			r := newRig(t)
			r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
			r.f.LiveVoice.Snap = service.VoiceSnapshot{Seq: 1, State: service.VoiceClosed, Error: tt.code}
			_, body, _ := r.raw(http.MethodGet, "/live/voice/voice-1", "", nil)
			m := decode(t, body)
			msg, _ := m["error_message"].(string)
			if !strings.Contains(msg, tt.want) || strings.Contains(msg, tt.code) {
				t.Errorf("error_message = %q, want it to contain %q and not the code %q", msg, tt.want, tt.code)
			}
		})
	}
}

// 知らない・閉じたセッションへの GET・POST（音声）は、本物のサービスと同じ service.ErrNotFound（を包んだ値）で 404。
// 文字の指示の文（1〜10000 文字）ではなく、声の入力が終わったことを伝える。
func TestUnknownVoiceSessionIsNotFoundWithAVoiceMessage(t *testing.T) {
	r := newRig(t)
	r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
	for _, tc := range []struct{ name, method, path, contentType string }{
		{"poll", http.MethodGet, "/live/voice/gone", ""},
		{"audio", http.MethodPost, "/live/voice/gone/audio", "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body, hdr := r.raw(tc.method, tc.path, tc.contentType, []byte{1, 2})
			p := decode(t, body)
			if code != http.StatusNotFound || hdr.Get("Content-Type") != "application/problem+json" || p["code"] != "not_found" {
				t.Fatalf("%d %q %s", code, hdr.Get("Content-Type"), body)
			}
			if detail := p["detail"].(string); !strings.Contains(detail, "声の入力が見つかりません") || strings.Contains(detail, "1〜10000") {
				t.Errorf("detail = %q", detail)
			}
		})
	}
	if len(r.f.LiveVoice.Audio) != 0 {
		t.Error("audio for an unknown session must not be accepted")
	}
}

// 声のルートの入力の不備は、文字の指示の文（1〜10000 文字）を出さない。
func TestVoiceInvalidArgumentDoesNotMentionTheTextLimit(t *testing.T) {
	r := newRig(t)
	r.f.LiveVoice.AppendErr = domain.ErrInvalidArgument
	r.raw(http.MethodPost, "/live/voice", "application/x-www-form-urlencoded", []byte("mode=act"))
	code, body, _ := r.raw(http.MethodPost, "/live/voice/voice-1/audio", "application/octet-stream", []byte{1, 2})
	if code != http.StatusBadRequest || strings.Contains(decode(t, body)["detail"].(string), "1〜10000") {
		t.Errorf("%d %s", code, body)
	}
}

// 同意の保存に失敗したら、アラートに加えて声のカードを保存済みの状態で描き直す（チェックの表示を実際に合わせる）。
func TestSetVoiceConsentFailureRerendersTheCardWithTheStoredState(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		at := f.Clock.Now()
		f.LiveVoiceSettings.At = &at
		f.LiveVoiceSettings.WriteErr = domain.NewError(domain.CodeAuditUnavailable, "audit down", nil)
	})
	// チェックを外した送信（取り消し）が失敗: 保存されているのは「同意済み」のまま。
	res := r.do(http.MethodPut, "/live/voice/consent", url.Values{}, hx...)
	status(t, res, http.StatusServiceUnavailable)
	contains(t, res, `data-error-code="audit_unavailable"`, `id="live-voice-card"`, `hx-swap-oob="true"`, `data-voice-consent="true"`, "同意した日時")
	if got := res.Header.Get("HX-Retarget"); got != "#alert-root" {
		t.Errorf("HX-Retarget = %q, want #alert-root", got)
	}
}
