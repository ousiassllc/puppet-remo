//go:build e2e

package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/service/agenttest"
)

// このファイルは E2E のライブ操作（#313）の偽物: 台本つきの OpenAI の Model（Responses API）と、偽の OpenAI Realtime（文字起こしの WebSocket）。
// どちらも loopback・プロセス内で、実際の OpenAI へは何も送らない。Realtime の接続先は app.Config.RealtimeBaseURL で差し替え、
// 台本の Model は app.Config.OpenAIModel で差し込む。偽のキー（存在の目印だけ）は偽の SecretStore に入れ、値は何にも使わない。

const (
	// e2eAPIKeyMarker は偽の SecretStore に入れる OpenAI キーの目印（登録されていることを示すだけ。実在のキーではない）。
	e2eAPIKeyMarker = "e2e-dummy-key-presence-marker-only"
	// e2eDefaultTranscript は偽の Realtime が返す、確定した発話の既定の文。
	e2eDefaultTranscript = "メモ帳を開いて今日の日付を書いて"
	// e2eRealtimePartialAfter は偽の Realtime が、最初の途中の文字を返すまでに受け取る音声のチャンク（append）の数。
	e2eRealtimePartialAfter = 2

	// e2eLiveClickAt はライブ操作の台本がクリックする座標（縮小座標。偽のモニターは縮小しないので物理座標と同じ。偽アプリ T の本文の中）。
	e2eLiveClickX, e2eLiveClickY = 300, 250
	// e2eLiveTypedText は台本が偽アプリに入力する文字。
	e2eLiveTypedText = "2026-12-16"
)

// e2eLive はライブ操作の偽物の状態（台本・実行の観測・偽の Realtime）。
type e2eLive struct {
	mu      sync.Mutex
	script  string // act（既定。印→クリック→入力→最終回答）| block（印のあと、release か取り消しまでモデルが応えない）| confirm（最初にオーナーの承認を求める）
	hist    *agenttest.History
	n       int
	blocked bool
	notes   []string
	release chan struct{}

	rt *e2eRealtime
}

func newE2ELive() *e2eLive {
	return &e2eLive{script: "act", release: make(chan struct{}), rt: &e2eRealtime{transcript: e2eDefaultTranscript, finish: make(chan struct{}, 1)}}
}

// reset はテスト間の初期化。
func (l *e2eLive) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.script, l.hist, l.n, l.blocked, l.notes = "act", nil, 0, false, nil
	l.release = make(chan struct{})
	l.rt.reset()
}

// advance は履歴（タスクごとに新しい）の同一性で、台本の進み具合を数え直す。
func (l *e2eLive) advance(h *agenttest.History) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h != l.hist {
		l.hist, l.n = h, 0
	}
	l.n++
	return l.n
}

// Step は service.AgentModel（openai.Model）の偽物。オーナーの追加の指示（"Owner:" で始まる履歴の文）が届いていたら、すぐ最終回答で
// それを返す（方向を変えた確認）。無ければ台本どおり: 印 → （block ならここで待つ）→ クリック → 入力 → 最終回答。
func (l *e2eLive) Step(ctx context.Context, in agenttest.StepInput) (agenttest.StepOutput, error) {
	n := l.advance(in.History)
	var owner []string
	for _, note := range in.History.UserNotes() {
		if strings.HasPrefix(note, "Owner:") {
			owner = append(owner, strings.TrimSpace(strings.TrimPrefix(note, "Owner:")))
		}
	}
	l.mu.Lock()
	l.notes = owner
	script, release := l.script, l.release
	l.mu.Unlock()
	if len(owner) > 0 {
		return agenttest.Final("受け取りました: " + strings.Join(owner, " / ")), nil
	}
	click := func(id string, ops ...domain.Op) (agenttest.StepOutput, error) {
		return agenttest.Call(id, ops...), nil
	}
	switch n {
	case 1:
		if script == "confirm" { // 取り返しのつかない操作の前に、オーナーの承認を求める（承認されると 2 手目で実行する）
			return agenttest.ConfirmWithOwner("call_live_confirm", "メッセージを送信する"), nil
		}
		at := domain.Point{X: e2eLiveClickX, Y: e2eLiveClickY}
		return agenttest.Annotate("call_live_ann", domain.Mark{Kind: domain.MarkCircle, At: at, Text: "ここ"}), nil
	case 2:
		if script == "block" {
			l.setBlocked(true)
			defer l.setBlocked(false)
			select {
			case <-release:
			case <-ctx.Done():
				return agenttest.StepOutput{}, ctx.Err()
			}
		}
		return click("call_live_click", domain.Click{At: &domain.Point{X: e2eLiveClickX, Y: e2eLiveClickY}, Button: domain.ButtonLeft, Count: 1, Monitor: domain.MonitorPrimary})
	case 3:
		return click("call_live_type", domain.TypeText{Text: e2eLiveTypedText})
	}
	return agenttest.Final("書きました: " + e2eLiveTypedText), nil
}

func (l *e2eLive) setBlocked(b bool) {
	l.mu.Lock()
	l.blocked = b
	l.mu.Unlock()
}

// e2eRealtime は偽の OpenAI Realtime（文字起こしの WebSocket）。受け取った音声のチャンクを数え、決まった数で
// speech_started・途中の文字・確定した文を返す。受け取った音声の中身・Authorization の値は保存しない（件数と、Bearer が付いていたかだけ）。
type e2eRealtime struct {
	mu         sync.Mutex
	transcript string
	conns      int
	appends    int
	bytes      int
	bearer     bool
	updated    bool // transcription_session.update を受け取った
	// finish は確定した文を返す合図（POST /live/realtime/finish）。待っている接続の数だけ 1 回ずつ受け取る。
	finish chan struct{}
}

func (r *e2eRealtime) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.transcript, r.conns, r.appends, r.bytes, r.bearer, r.updated = e2eDefaultTranscript, 0, 0, 0, false, false
	select {
	case <-r.finish:
	default:
	}
}

func (r *e2eRealtime) setTranscript(s string) {
	r.mu.Lock()
	r.transcript = s
	r.mu.Unlock()
}

func (r *e2eRealtime) snapshot() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return map[string]any{"connections": r.conns, "appends": r.appends, "audio_bytes": r.bytes, "bearer": r.bearer, "session_updated": r.updated}
}

// ServeHTTP は Realtime の WebSocket の握手とやり取り。音声のチャンクが e2eRealtimePartialAfter 個届くと speech_started と途中の文字を返し、
// 確定した文（completed）は finish（制御エンドポイント POST /live/realtime/finish）が来たときに返す（途中の文字が画面に残る間を、テストが決められる）。
func (r *e2eRealtime) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	r.mu.Lock()
	r.conns++
	r.bearer = strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ")
	text := r.transcript
	r.mu.Unlock()
	runes := []rune(text)
	partial := string(runes[:min(len(runes), 7)])
	send := func(v map[string]any) bool {
		b, _ := json.Marshal(v)
		return c.Write(req.Context(), websocket.MessageText, b) == nil
	}

	msgs := make(chan []byte)
	go func() {
		defer close(msgs)
		for {
			_, b, err := c.Read(req.Context())
			if err != nil {
				return
			}
			select {
			case msgs <- b:
			case <-req.Context().Done():
				return
			}
		}
	}()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-r.finish:
			ok := send(map[string]any{"type": "input_audio_buffer.speech_stopped", "item_id": "item_e2e_1"}) &&
				send(map[string]any{"type": "conversation.item.input_audio_transcription.completed", "item_id": "item_e2e_1", "transcript": text})
			if !ok {
				return
			}
		case b, ok := <-msgs:
			if !ok {
				return
			}
			var m struct {
				Type  string `json:"type"`
				Audio string `json:"audio"`
			}
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			switch m.Type {
			case "transcription_session.update":
				r.mu.Lock()
				r.updated = true
				r.mu.Unlock()
			case "input_audio_buffer.append":
				r.mu.Lock()
				r.appends++
				r.bytes += len(m.Audio)
				n := r.appends
				r.mu.Unlock()
				if n == e2eRealtimePartialAfter {
					ok := send(map[string]any{"type": "input_audio_buffer.speech_started", "item_id": "item_e2e_1"}) &&
						send(map[string]any{"type": "conversation.item.input_audio_transcription.delta", "item_id": "item_e2e_1", "delta": partial})
					if !ok {
						return
					}
				}
			}
		}
	}
}

// e2eRealtimeServer は偽の Realtime を loopback の空きポートで待ち受け、その ws:// の URL と、止める関数を返す。
func e2eRealtimeServer(r *e2eRealtime) (baseURL string, closeFn func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String() + "/v1/realtime", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = srv.Close()
	}, nil
}

// liveHandlers はライブ操作の偽物を操作・観測する制御エンドポイント（loopback のみ。e2eServer.handler が登録する）。
func (s *e2eServer) liveHandlers(mux *http.ServeMux) {
	mux.HandleFunc("POST /live/script", s.liveScript)
	mux.HandleFunc("POST /live/release", s.liveRelease)
	mux.HandleFunc("GET /live/model", s.liveState)
	mux.HandleFunc("GET /live/marks", s.liveMarks)
	mux.HandleFunc("POST /live/realtime", s.liveRealtimeScript)
	mux.HandleFunc("GET /live/realtime", s.liveRealtimeState)
	mux.HandleFunc("POST /live/realtime/finish", s.liveRealtimeFinish)
	mux.HandleFunc("GET /live/approvals", s.liveApprovals)
	mux.HandleFunc("POST /live/approvals/resolve", s.liveResolveApproval)
}

// liveScript は台本を選ぶ（name=act|block|confirm）。次のタスクから効く。
func (s *e2eServer) liveScript(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name != "act" && name != "block" && name != "confirm" {
		writeErr(w, http.StatusBadRequest, errBadScript)
		return
	}
	s.live.mu.Lock()
	s.live.script = name
	s.live.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"script": name})
}

// liveRelease は block の台本の待ちを解く（以後の待ちは無い）。
func (s *e2eServer) liveRelease(w http.ResponseWriter, _ *http.Request) {
	s.live.mu.Lock()
	select {
	case <-s.live.release:
	default:
		close(s.live.release)
	}
	s.live.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"released": true})
}

// liveState はモデルの観測: 呼ばれた回数・応答を待っているか・履歴に届いたオーナーの指示。
func (s *e2eServer) liveState(w http.ResponseWriter, _ *http.Request) {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	notes := s.live.notes
	if notes == nil {
		notes = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": s.live.n, "blocked": s.live.blocked, "owner_notes": notes})
}

// liveMarks はオーバーレイ（偽の Windows）に出ている印。座標は物理座標。
func (s *e2eServer) liveMarks(w http.ResponseWriter, _ *http.Request) {
	shown, marks := s.windows.MarksShown()
	out := make([]map[string]any, 0, len(marks))
	for _, m := range marks {
		item := map[string]any{"kind": string(m.Kind), "x": m.At.X, "y": m.At.Y, "text": m.Text}
		if m.To != nil {
			item["to_x"], item["to_y"] = m.To.X, m.To.Y
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"shown": shown, "marks": out, "calls": len(s.windows.MarkCalls())})
}

// liveRealtimeScript は偽の Realtime が返す確定した発話を決める（text。次の接続から効く）。
func (s *e2eServer) liveRealtimeScript(w http.ResponseWriter, r *http.Request) {
	text := r.URL.Query().Get("text")
	if text == "" {
		writeErr(w, http.StatusBadRequest, errBadScript)
		return
	}
	s.live.rt.setTranscript(text)
	writeJSON(w, http.StatusOK, map[string]string{"transcript": text})
}

// liveApprovals は承認待ちの要求（ホストの承認ダイアログに出るもの）。内容は kind と、操作主体の種別だけ（Detail は返さない）。
func (s *e2eServer) liveApprovals(w http.ResponseWriter, _ *http.Request) {
	pending := s.app.approval.Pending()
	out := make([]map[string]string, 0, len(pending))
	for _, p := range pending {
		out = append(out, map[string]string{"id": p.ID, "kind": p.Kind, "actor": string(p.Who.Kind), "detail": p.Detail})
	}
	writeJSON(w, http.StatusOK, out)
}

// liveResolveApproval は先頭の承認待ちを許可・拒否する（ホストの承認ダイアログの「許可」「拒否」と同じ Approval.Resolve。allow=1|0）。
func (s *e2eServer) liveResolveApproval(w http.ResponseWriter, r *http.Request) {
	pending := s.app.approval.Pending()
	if len(pending) == 0 {
		writeErr(w, http.StatusNotFound, errNoApproval)
		return
	}
	if err := s.app.approval.Resolve(pending[0].ID, r.URL.Query().Get("allow") == "1"); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": true})
}

// liveRealtimeFinish は、聞いている発話を確定させる（completed を返させる）。
func (s *e2eServer) liveRealtimeFinish(w http.ResponseWriter, _ *http.Request) {
	select {
	case s.live.rt.finish <- struct{}{}:
	default:
	}
	writeJSON(w, http.StatusOK, map[string]bool{"finishing": true})
}

func (s *e2eServer) liveRealtimeState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.live.rt.snapshot())
}

// resetLive はテスト間の初期化: 実行中のタスクを中断し、終わるまで待ち（上限つき）、台本・偽の Realtime・声の同意を初期に戻す。
func (s *e2eServer) resetLive(ctx context.Context) error {
	s.app.agent.CancelAll("e2e_reset")
	deadline := time.Now().Add(3 * time.Second)
	for s.app.agent.RunningTasks() > 0 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	s.live.reset()
	s.windows.HideMarks()
	if at, err := s.app.live.VoiceConsent(ctx); err != nil {
		return err
	} else if at != nil {
		return s.app.live.SetVoiceConsent(ctx, false)
	}
	return nil
}

var (
	errNoApproval = errString("no pending approval")
	errBadScript  = errString("script must be act, block or confirm, and text must not be empty")

	_ service.AgentModel = (*e2eLive)(nil)
)

type errString string

func (e errString) Error() string { return string(e) }
