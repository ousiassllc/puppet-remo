package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/openai"
	"github.com/ousiassllc/puppet-remo/internal/repository"
)

// ---- 偽物 ----

// lvStream は VoiceStream の偽物。テストが Events に通知を流し、Append された音声を見る。
type lvStream struct {
	mu       sync.Mutex
	ev       chan openai.RealtimeEvent
	appended [][]byte
	closed   bool
}

func newLVStream() *lvStream { return &lvStream{ev: make(chan openai.RealtimeEvent, 64)} }

func (s *lvStream) Append(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return openai.ErrRealtimeClosed
	}
	s.appended = append(s.appended, append([]byte(nil), b...))
	return nil
}
func (s *lvStream) Events() <-chan openai.RealtimeEvent { return s.ev }
func (s *lvStream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ev)
	}
}
func (s *lvStream) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}
func (s *lvStream) emit(ev openai.RealtimeEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.ev <- ev
	}
}

type lvTranscriber struct {
	mu      sync.Mutex
	stream  *lvStream
	openErr error
	opens   int
	// preClosed なら、開いた直後に Events が閉じている（接続がすぐ切れる）ストリームを返す。
	preClosed bool
}

func (t *lvTranscriber) Open(context.Context) (VoiceStream, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.opens++
	if t.openErr != nil {
		return nil, t.openErr
	}
	t.stream = newLVStream()
	if t.preClosed {
		t.stream.Close()
	}
	return t.stream, nil
}

func (t *lvTranscriber) current() *lvStream {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stream
}

// lvCall は LiveAgent への呼び出し 1 件。
type lvCall struct {
	op     string // start | steer
	by     domain.Actor
	mode   domain.LiveMode
	taskID string
	text   string
}

type lvAgent struct {
	mu       sync.Mutex
	calls    chan lvCall
	startErr error
	steerErr error
	active   bool // Live が返す Active
	liveID   string
	n        int
}

func newLVAgent() *lvAgent { return &lvAgent{calls: make(chan lvCall, 32)} }

func (a *lvAgent) StartLive(_ context.Context, by domain.Actor, in LiveStartInput) (domain.Task, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls <- lvCall{op: "start", by: by, mode: in.Mode, text: in.Prompt}
	if a.startErr != nil {
		return domain.Task{}, a.startErr
	}
	a.n++
	a.active = true
	a.liveID = fmt.Sprintf("task-%d", a.n)
	return domain.Task{ID: a.liveID}, nil
}

func (a *lvAgent) Steer(_ context.Context, by domain.Actor, taskID, text string) (SteerResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls <- lvCall{op: "steer", by: by, taskID: taskID, text: text}
	if a.steerErr != nil {
		return "", a.steerErr
	}
	return SteerDelivered, nil
}

func (a *lvAgent) Stop(context.Context, domain.Actor, string) error { return nil }

func (a *lvAgent) Live(context.Context, domain.Actor) (LiveSnapshot, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.liveID == "" {
		return LiveSnapshot{}, false
	}
	return LiveSnapshot{TaskID: a.liveID, Active: a.active}, true
}

func (a *lvAgent) setActive(id string, active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.liveID, a.active = id, active
}

func (a *lvAgent) setErrors(start, steer error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.startErr, a.steerErr = start, steer
}

type lvSettings struct {
	mu     sync.Mutex
	cfg    AgentConfig
	keyReg bool
}

func (s *lvSettings) Config(context.Context) (AgentConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, nil
}
func (s *lvSettings) OpenAIKeyRegistered(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keyReg, nil
}
func (s *lvSettings) TypeSafeKeyRegistered(context.Context) (bool, error) { return false, nil }

type lvEnv struct {
	t        *testing.T
	svc      *LiveVoiceService
	tr       *lvTranscriber
	agent    *lvAgent
	set      *lvSettings
	store    *ctlSettings
	audit    *ctlAudit
	clock    *ctlClock
	timers   *ctlTimers
	kill     *flagKill
	bus      *Bus
	barriers int
}

// newLVEnv は音声の利用条件がそろった状態（エージェント有効・同意済み・キー登録済み・音声同意済み）の LiveVoiceService を作る。
func newLVEnv(t *testing.T) *lvEnv {
	t.Helper()
	clock := newCtlClock()
	consent := clock.Now()
	e := &lvEnv{
		t: t, tr: &lvTranscriber{}, agent: newLVAgent(), store: newCtlSettings(), audit: &ctlAudit{},
		clock: clock, timers: &ctlTimers{}, kill: &flagKill{}, bus: NewBus(),
		set: &lvSettings{cfg: AgentConfig{Enabled: true, ConsentAt: &consent}, keyReg: true},
	}
	e.store.put(SettingLiveVoiceConsentAt, fmt.Sprint(consent.UnixMilli()))
	svc, err := NewLiveVoiceService(LiveVoiceConfig{
		Settings: e.set, Store: e.store, Kill: e.kill, Agent: e.agent, Transcriber: e.tr, Audit: e.audit,
		Clock: clock, IDs: &seqIDs{}, Bus: e.bus, AfterFunc: e.timers.AfterFunc,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := svc.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return e
}

func (e *lvEnv) start(mode domain.LiveMode) string {
	e.t.Helper()
	id, err := e.svc.Start(context.Background(), mode)
	if err != nil {
		e.t.Fatalf("Start: %v", err)
	}
	return id
}

func (e *lvEnv) emit(ev openai.RealtimeEvent) { e.tr.current().emit(ev) }

func (e *lvEnv) delta(item, text string) {
	e.emit(openai.RealtimeEvent{Type: openai.RealtimeDelta, ItemID: item, Text: text})
}

func (e *lvEnv) completed(item, text string) {
	e.emit(openai.RealtimeEvent{Type: openai.RealtimeCompleted, ItemID: item, Text: text})
}

// barrier は、これまでに流した通知がすべて処理されるまで待つ（通知は順に処理される。状態を切り替える通知を流し、反映を待つ）。
func (e *lvEnv) barrier(id string) {
	e.t.Helper()
	e.barriers++
	typ, want := openai.RealtimeSpeechStarted, VoiceSpeaking
	if e.barriers%2 == 0 {
		typ, want = openai.RealtimeSpeechStopped, VoiceListening
	}
	e.emit(openai.RealtimeEvent{Type: typ})
	e.waitSnap(id, func(v VoiceSnapshot) bool { return v.State == want })
}

func (e *lvEnv) waitSnap(id string, cond func(VoiceSnapshot) bool) VoiceSnapshot {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, err := e.svc.Poll(context.Background(), id)
		if err != nil {
			e.t.Fatalf("Poll: %v", err)
		}
		if cond(v) {
			return v
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("condition not reached; snapshot = %+v", v)
		}
		time.Sleep(time.Millisecond) // 上限つきのポーリング（外部の goroutine の反映待ち）
	}
}

func (e *lvEnv) nextCall() lvCall {
	e.t.Helper()
	select {
	case c := <-e.agent.calls:
		return c
	case <-time.After(5 * time.Second):
		e.t.Fatal("no agent call")
		return lvCall{}
	}
}

func (e *lvEnv) noMoreCalls() {
	e.t.Helper()
	select {
	case c := <-e.agent.calls:
		e.t.Fatalf("unexpected agent call: %+v", c)
	default:
	}
}

func agentCode(err error) domain.Code { return domain.CodeOf(err) }

func errReason(err error) any {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Detail["reason"]
	}
	return nil
}

// ---- Status・Start ----

func TestLiveVoiceStatusReasons(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name   string
		mutate func(e *lvEnv)
		want   string // 空なら使える
	}{
		{"available", func(*lvEnv) {}, ""},
		{"kill switch wins", func(e *lvEnv) {
			e.kill.set(true)
			e.set.cfg.Enabled = false
		}, VoiceReasonKillSwitch},
		{"agent disabled", func(e *lvEnv) { e.set.cfg.Enabled = false }, VoiceReasonAgentDisabled},
		{"agent consent missing", func(e *lvEnv) { e.set.cfg.ConsentAt = nil }, VoiceReasonAgentDisabled},
		{"agent disabled before voice consent", func(e *lvEnv) {
			e.set.cfg.Enabled = false
			e.store.mu.Lock()
			delete(e.store.values, SettingLiveVoiceConsentAt)
			e.store.mu.Unlock()
		}, VoiceReasonAgentDisabled},
		{"voice consent missing", func(e *lvEnv) {
			e.store.mu.Lock()
			delete(e.store.values, SettingLiveVoiceConsentAt)
			e.store.mu.Unlock()
		}, VoiceReasonConsentMissing},
		{"invalid voice consent is absent", func(e *lvEnv) { e.store.put(SettingLiveVoiceConsentAt, `"yes"`) }, VoiceReasonConsentMissing},
		{"key missing", func(e *lvEnv) { e.set.keyReg = false }, VoiceReasonKeyMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			e.set.cfg.ConsentAt = &now
			tc.mutate(e)
			st, err := e.svc.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.Available != (tc.want == "") || st.Reason != tc.want {
				t.Errorf("status = %+v, want reason %q", st, tc.want)
			}
			if tc.want == "" && st.ConsentAt == nil {
				t.Error("ConsentAt must be reported")
			}
			_, err = e.svc.Start(context.Background(), domain.LiveModeAct)
			if tc.want == "" {
				if err != nil {
					t.Errorf("Start: %v", err)
				}
				return
			}
			if agentCode(err) != domain.CodeAgentDisabled || errReason(err) != tc.want {
				t.Errorf("Start error = %v (reason %v), want agent_disabled/%s", err, errReason(err), tc.want)
			}
			if e.tr.opens != 0 {
				t.Error("must not connect to OpenAI when voice is unavailable")
			}
		})
	}
}

func TestLiveVoiceStartRejectsBadMode(t *testing.T) {
	e := newLVEnv(t)
	if _, err := e.svc.Start(context.Background(), domain.LiveMode("fly")); agentCode(err) != domain.CodeInvalidArgument {
		t.Errorf("err = %v", err)
	}
}

func TestLiveVoiceSingleSession(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)

	st, _ := e.svc.Status(context.Background())
	if st.Available || st.Reason != VoiceReasonSessionInUse {
		t.Errorf("status while open = %+v", st)
	}
	_, err := e.svc.Start(context.Background(), domain.LiveModeGuide)
	if agentCode(err) != domain.CodeAgentDisabled || errReason(err) != VoiceReasonSessionInUse {
		t.Errorf("second Start = %v (reason %v)", err, errReason(err))
	}

	if err := e.svc.Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Status(context.Background()); !st.Available {
		t.Errorf("status after Stop = %+v", st)
	}
	if _, err := e.svc.Start(context.Background(), domain.LiveModeGuide); err != nil {
		t.Errorf("Start after Stop: %v", err)
	}
}

func TestLiveVoiceOpenFailureReasons(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"unauthorized", fmt.Errorf("dial: %w", openai.ErrUnauthorized), VoiceErrorUnauthorized},
		{"network", errors.New("dial tcp: connection refused"), VoiceErrorOpenAI},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			e.tr.openErr = tc.err
			_, err := e.svc.Start(context.Background(), domain.LiveModeAct)
			if agentCode(err) != domain.CodeAgentDisabled || errReason(err) != tc.want {
				t.Errorf("err = %v (reason %v), want %s", err, errReason(err), tc.want)
			}
			if st, _ := e.svc.Status(context.Background()); !st.Available {
				t.Errorf("a failed Start must not keep the slot: %+v", st)
			}
		})
	}
}

// ---- 文字起こし → タスク ----

func TestLiveVoicePartialStartsTaskOnce(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeGuide)

	e.delta("i1", "メモ帳")  // 3 文字: まだ始めない
	e.delta("i1", "を開いて") // 累積 7 文字: 始める
	c := e.nextCall()
	if c.op != "start" || c.mode != domain.LiveModeGuide || c.by != HostActor || c.text != "(voice, may be cut off) メモ帳を開いて" {
		t.Fatalf("call = %+v", c)
	}
	e.delta("i1", "ください") // 同じ発話では 2 回目を始めない
	e.barrier(id)
	e.noMoreCalls()
	v := e.waitSnap(id, func(v VoiceSnapshot) bool { return v.Partial == "メモ帳を開いてください" })
	if v.TaskID != "task-1" {
		t.Errorf("TaskID = %q", v.TaskID)
	}

	// 確定: 最初の発話の全文も Steer で届ける。
	e.completed("i1", " メモ帳を開いてください。")
	c = e.nextCall()
	if c.op != "steer" || c.taskID != "task-1" || c.by != HostActor || c.text != "The owner's complete utterance: メモ帳を開いてください。" {
		t.Fatalf("call = %+v", c)
	}
	v = e.waitSnap(id, func(v VoiceSnapshot) bool { return len(v.Heard) == 1 })
	if v.Partial != "" || v.Heard[0] != "メモ帳を開いてください。" {
		t.Errorf("snapshot = %+v", v)
	}
}

func TestLiveVoiceLaterUtterancesSteer(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.delta("i1", "最初の指示です")
	e.nextCall() // start
	e.completed("i1", "最初の指示です")
	e.nextCall() // steer

	e.delta("i2", "それを大きくして") // タスクが動いている: 始めない
	e.completed("i2", "それを大きくして")
	c := e.nextCall()
	if c.op != "steer" || c.taskID != "task-1" || c.text != "The owner's complete utterance: それを大きくして" {
		t.Fatalf("call = %+v", c)
	}
	e.barrier(id)
	e.noMoreCalls()
}

// 「止めて」の類の発話は前置きなしで Steer へ届ける（前置きがあると Steer の完全一致の判定に通らず止まらない）。
// 止める対象のタスクが無いときは、その発話で新しいタスクを始めない。
func TestLiveVoiceStopPhraseIsSteeredBare(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.completed("i1", "止めて") // タスクが無い: 何も始めない
	e.barrier(id)
	e.noMoreCalls()

	e.delta("i2", "メモ帳を開いて")
	e.nextCall() // start
	e.completed("i3", "ストップ！")
	c := e.nextCall()
	if c.op != "steer" || c.taskID != "task-1" || c.text != "ストップ！" || !domain.IsStopPhrase(c.text) {
		t.Fatalf("call = %+v, want a bare steer that is a stop phrase", c)
	}
}

func TestLiveVoiceCompletedStartsWhenNoTask(t *testing.T) {
	cases := []struct {
		name   string
		deltas string // 先に流す短い途中経過（始める長さに達しない）
	}{
		{"completed only", ""},
		{"too short for a partial start", "開いて"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			id := e.start(domain.LiveModeAct)
			if tc.deltas != "" {
				e.delta("i1", tc.deltas)
			}
			e.completed("i1", "開いて")
			c := e.nextCall()
			if c.op != "start" || c.text != "開いて" || c.mode != domain.LiveModeAct || c.by != HostActor {
				t.Fatalf("call = %+v", c)
			}
			v := e.waitSnap(id, func(v VoiceSnapshot) bool { return v.TaskID == "task-1" })
			if len(v.Heard) != 1 {
				t.Errorf("Heard = %v", v.Heard)
			}
			e.barrier(id)
			e.noMoreCalls()
		})
	}
}

func TestLiveVoiceSteerTaskNotFoundStartsNewTask(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.delta("i1", "最初の指示です")
	e.nextCall()
	e.agent.setErrors(nil, domain.ErrTaskNotFound) // タスクは終わっていた

	e.completed("i1", "最初の指示です")
	if c := e.nextCall(); c.op != "steer" {
		t.Fatalf("call = %+v", c)
	}
	c := e.nextCall()
	if c.op != "start" || c.text != "最初の指示です" {
		t.Fatalf("call = %+v", c)
	}
	e.waitSnap(id, func(v VoiceSnapshot) bool { return v.TaskID == "task-2" })
}

// 止める対象のタスクがもう終わっていた（Steer が ErrTaskNotFound）ときは、「止めて」だけで新しいタスクを始めない。
func TestLiveVoiceStopPhraseOnEndedTaskDoesNotStartTask(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.delta("i1", "最初の指示です")
	e.nextCall()
	e.agent.setErrors(nil, domain.ErrTaskNotFound)

	e.completed("i2", "止めて")
	if c := e.nextCall(); c.op != "steer" || c.text != "止めて" {
		t.Fatalf("call = %+v", c)
	}
	e.barrier(id)
	e.noMoreCalls()
	v := e.waitSnap(id, func(v VoiceSnapshot) bool { return len(v.Heard) == 1 })
	if v.Error != "" || v.State == VoiceClosed {
		t.Errorf("snapshot = %+v", v)
	}
}

// 「止めて」の類（とその途中）の文字では、タスクがなければ始めない。「ストップウォッチ」は始める。
func TestLiveVoicePartialStopPhraseDoesNotStartTask(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)

	e.delta("i1", "ストップ")
	e.delta("i1", "して") // 6 文字に達したが、止めて系の文
	e.barrier(id)
	e.noMoreCalls()
	e.completed("i1", "ストップして")
	e.barrier(id)
	e.noMoreCalls()
	if v, _ := e.svc.Poll(context.Background(), id); v.TaskID != "" {
		t.Errorf("TaskID = %q", v.TaskID)
	}

	e.delta("i2", "stop it")
	e.delta("i2", "!")
	e.barrier(id)
	e.noMoreCalls()

	// 同じ発話でも、止めて系でなくなるまで伸びたら始める。
	e.delta("i3", "ストップ")
	e.delta("i3", "ウォッチを開いて")
	if c := e.nextCall(); c.op != "start" || c.text != "(voice, may be cut off) ストップウォッチを開いて" {
		t.Fatalf("call = %+v", c)
	}
}

func TestVoiceDisplayText(t *testing.T) {
	for in, want := range map[string]string{
		voicePartialPrefix + "メモ帳を開いて":  "メモ帳を開いて",
		voiceCompletePrefix + "メモ帳を開いて": "メモ帳を開いて",
		"メモ帳を開いて":                       "メモ帳を開いて",
		"":                              "",
	} {
		if got := voiceDisplayText(in); got != want {
			t.Errorf("voiceDisplayText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLiveVoiceEndedTaskIsReplacedByNextUtterance(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.completed("i1", "一つ目")
	e.nextCall()
	e.agent.setActive("task-1", false) // 終了済み（直近のタスクとして残る）

	e.completed("i2", "二つ目")
	c := e.nextCall()
	if c.op != "start" || c.text != "二つ目" {
		t.Fatalf("call = %+v", c)
	}
	e.waitSnap(id, func(v VoiceSnapshot) bool { return v.TaskID == "task-2" })
}

func TestLiveVoicePartialDoesNotStartWhileHostTaskRuns(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.agent.setActive("typed-1", true) // ホストが文字で始めたタスク

	e.delta("i1", "もう少し右へ")
	e.barrier(id)
	e.noMoreCalls()
	e.completed("i1", "もう少し右へ")
	if c := e.nextCall(); c.op != "steer" || c.taskID != "typed-1" {
		t.Fatalf("call = %+v", c)
	}
}

func TestLiveVoiceBlankCompletedIsIgnored(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.delta("i1", "あ")
	e.completed("i1", "  ")
	e.barrier(id)
	e.noMoreCalls()
	v, _ := e.svc.Poll(context.Background(), id)
	if len(v.Heard) != 0 || v.Partial != "" {
		t.Errorf("snapshot = %+v", v)
	}
}

func TestLiveVoiceHeardIsCapped(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.agent.setActive("t", true)
	for i := range VoiceMaxHeard + 5 {
		e.completed(fmt.Sprintf("i%d", i), fmt.Sprintf("発話%d", i))
	}
	v := e.waitSnap(id, func(v VoiceSnapshot) bool {
		return len(v.Heard) == VoiceMaxHeard && v.Heard[VoiceMaxHeard-1] == fmt.Sprintf("発話%d", VoiceMaxHeard+4)
	})
	if v.Heard[0] != "発話5" {
		t.Errorf("oldest kept = %q", v.Heard[0])
	}
}

func TestLiveVoiceSpeechStateFollowsVAD(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.emit(openai.RealtimeEvent{Type: openai.RealtimeSpeechStarted})
	e.waitSnap(id, func(v VoiceSnapshot) bool { return v.State == VoiceSpeaking })
	e.emit(openai.RealtimeEvent{Type: openai.RealtimeSpeechStopped})
	e.waitSnap(id, func(v VoiceSnapshot) bool { return v.State == VoiceListening })
}

func TestLiveVoiceActionFailures(t *testing.T) {
	cases := []struct {
		name      string
		startErr  error
		wantClose bool
		wantError string
	}{
		{"kill switch closes", domain.ErrKillSwitchActive, true, VoiceReasonKillSwitch},
		{"agent disabled closes", domain.ErrAgentDisabled.WithDetail("reason", "openai_key_missing"), true, VoiceErrorAgentDisabled},
		{"lease held keeps listening", domain.ErrLeaseHeldByOther, false, string(domain.CodeLeaseHeldByOther)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			id := e.start(domain.LiveModeAct)
			e.agent.setErrors(tc.startErr, nil)
			e.completed("i1", "開いて")
			e.nextCall()
			v := e.waitSnap(id, func(v VoiceSnapshot) bool { return v.Error != "" })
			if v.Error != tc.wantError || (v.State == VoiceClosed) != tc.wantClose {
				t.Errorf("snapshot = %+v", v)
			}
			if tc.wantClose != e.tr.current().isClosed() {
				t.Errorf("stream closed = %v", e.tr.current().isClosed())
			}
		})
	}
}

// ---- OpenAI の失敗・終了 ----

func TestLiveVoiceRealtimeFailuresCloseSession(t *testing.T) {
	cases := []struct {
		name string
		ev   openai.RealtimeEvent
		want string
	}{
		{"error event", openai.RealtimeEvent{Type: openai.RealtimeError, Code: "server_error"}, VoiceErrorOpenAI},
		{"invalid key", openai.RealtimeEvent{Type: openai.RealtimeError, Code: "invalid_api_key"}, VoiceErrorUnauthorized},
		{"connection lost", openai.RealtimeEvent{Type: openai.RealtimeClosed}, VoiceErrorOpenAI},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			toasts, unsub := e.bus.Subscribe(TopicToast)
			defer unsub()
			id := e.start(domain.LiveModeAct)
			e.emit(tc.ev)
			v := e.waitSnap(id, func(v VoiceSnapshot) bool { return v.State == VoiceClosed })
			if v.Error != tc.want {
				t.Errorf("Error = %q, want %q", v.Error, tc.want)
			}
			if !e.tr.current().isClosed() {
				t.Error("the transcription stream must be closed")
			}
			select {
			case ev := <-toasts:
				if strings.Contains(ev.Data.(Toast).Message, "sk-") {
					t.Error("toast leaks a key")
				}
			case <-time.After(5 * time.Second):
				t.Error("no toast")
			}
			// 閉じたあとの Append は拒否される。Poll は最後の様子を返し続ける。
			if err := e.svc.Append(context.Background(), id, []byte{1, 2}); !errors.Is(err, ErrNotFound) {
				t.Errorf("Append after close = %v", err)
			}
			// 閉じてもエージェントは無効にしない（Disabler は持たない）。次の Start ができる。
			if _, err := e.svc.Start(context.Background(), domain.LiveModeAct); err != nil {
				t.Errorf("Start after a failure: %v", err)
			}
		})
	}
}

func TestLiveVoiceClosedSessionRetention(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.completed("i1", "開いて")
	e.nextCall()
	e.waitSnap(id, func(v VoiceSnapshot) bool { return len(v.Heard) == 1 })
	_ = e.svc.Stop(context.Background(), id)

	e.clock.Advance(VoiceClosedRetention - time.Second)
	if v, err := e.svc.Poll(context.Background(), id); err != nil || v.State != VoiceClosed || len(v.Heard) != 1 {
		t.Fatalf("Poll before retention ends = %+v, %v", v, err)
	}
	e.clock.Advance(time.Second)
	if _, err := e.svc.Poll(context.Background(), id); !errors.Is(err, ErrNotFound) {
		t.Errorf("Poll after retention = %v", err)
	}
}

func TestLiveVoiceNextStartDropsClosedSessions(t *testing.T) {
	e := newLVEnv(t)
	old := e.start(domain.LiveModeAct)
	_ = e.svc.Stop(context.Background(), old)
	e.start(domain.LiveModeAct)
	if _, err := e.svc.Poll(context.Background(), old); !errors.Is(err, ErrNotFound) {
		t.Errorf("Poll of the dropped session = %v", err)
	}
}

func TestLiveVoiceStopLeavesTaskRunning(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.delta("i1", "メモ帳を開いて")
	e.nextCall()
	if err := e.svc.Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(context.Background(), id); err != nil {
		t.Errorf("second Stop: %v", err)
	}
	if err := e.svc.Stop(context.Background(), "unknown"); err != nil {
		t.Errorf("Stop of an unknown session: %v", err)
	}
	e.noMoreCalls()
	if snap, _ := e.agent.Live(context.Background(), HostActor); !snap.Active {
		t.Error("Stop must not stop the task")
	}
}

// ---- Append ----

func TestLiveVoiceAppend(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	ctx := context.Background()

	if err := e.svc.Append(ctx, id, []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if got := e.tr.current().appended; len(got) != 1 || len(got[0]) != 4 {
		t.Errorf("appended = %v", got)
	}
	if err := e.svc.Append(ctx, id, make([]byte, MaxVoiceAppendBytes+1)); agentCode(err) != domain.CodeInvalidArgument {
		t.Errorf("oversize = %v", err)
	}
	if err := e.svc.Append(ctx, id, make([]byte, MaxVoiceAppendBytes)); err != nil {
		t.Errorf("exactly 1 MiB = %v", err)
	}
	if err := e.svc.Append(ctx, "nope", []byte{1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session = %v", err)
	}
	if _, err := e.svc.Poll(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Poll of an unknown session = %v", err)
	}
	_ = e.svc.Stop(ctx, id)
	if err := e.svc.Append(ctx, id, []byte{1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("closed session = %v", err)
	}
}

// 開いている間に、エージェントの無効・同意の取り消し・キーの削除があれば、Append が 1 秒おきに気づいてセッションを閉じる。
func TestLiveVoiceAppendRechecksRequirements(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(e *lvEnv)
		want   string
	}{
		{"agent disabled", func(e *lvEnv) { e.set.mu.Lock(); e.set.cfg.Enabled = false; e.set.mu.Unlock() }, VoiceErrorAgentDisabled},
		{"agent consent revoked", func(e *lvEnv) { e.set.mu.Lock(); e.set.cfg.ConsentAt = nil; e.set.mu.Unlock() }, VoiceReasonAgentDisabled},
		{"key deleted", func(e *lvEnv) { e.set.mu.Lock(); e.set.keyReg = false; e.set.mu.Unlock() }, VoiceReasonKeyMissing},
		{"voice consent deleted", func(e *lvEnv) { _ = e.store.Delete(context.Background(), SettingLiveVoiceConsentAt) }, VoiceReasonConsentMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			id := e.start(domain.LiveModeAct)
			ctx := context.Background()
			tc.mutate(e)

			// 1 秒たつまでは確かめない（確かめるのは 1 秒に 1 回まで）。
			e.clock.Advance(voiceRecheckInterval - time.Millisecond)
			if err := e.svc.Append(ctx, id, []byte{1}); err != nil {
				t.Fatalf("Append before the recheck interval = %v", err)
			}
			e.clock.Advance(time.Millisecond)
			if err := e.svc.Append(ctx, id, []byte{1}); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Append after the requirements are gone = %v", err)
			}
			v, err := e.svc.Poll(ctx, id)
			if err != nil || v.State != VoiceClosed || v.Error != tc.want || !e.tr.current().isClosed() {
				t.Errorf("snapshot = %+v, %v; want closed with %q", v, err, tc.want)
			}
			if err := e.svc.Append(ctx, id, []byte{1}); !errors.Is(err, ErrNotFound) {
				t.Errorf("Append to the closed session = %v", err)
			}
		})
	}
}

// 条件が変わらなければ、確かめ直しても閉じない。
func TestLiveVoiceAppendRecheckKeepsHealthySession(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	for range 3 {
		e.clock.Advance(2 * voiceRecheckInterval)
		if err := e.svc.Append(context.Background(), id, []byte{1}); err != nil {
			t.Fatalf("Append = %v", err)
		}
	}
	if v, _ := e.svc.Poll(context.Background(), id); v.State == VoiceClosed {
		t.Errorf("snapshot = %+v", v)
	}
}

// 接続がすぐ切れても、live.voice_start の行が live.voice_stop より先になる。
func TestLiveVoiceAuditStartPrecedesStop(t *testing.T) {
	for range 50 {
		e := newLVEnv(t)
		e.tr.preClosed = true
		e.start(domain.LiveModeAct)
		deadline := time.Now().Add(5 * time.Second)
		for len(e.audit.Entries()) < 2 {
			if time.Now().After(deadline) {
				t.Fatalf("entries = %+v", e.audit.Entries())
			}
			time.Sleep(time.Millisecond) // 上限つきのポーリング（受信の goroutine の反映待ち）
		}
		entries := e.audit.Entries()
		if entries[0].Event != "live.voice_start" || entries[1].Event != "live.voice_stop" {
			t.Fatalf("entries = %+v", entries)
		}
	}
}

func TestLiveVoiceAppendUnderKillSwitchClosesSession(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.kill.set(true)
	if err := e.svc.Append(context.Background(), id, []byte{1, 2}); !errors.Is(err, domain.ErrKillSwitchActive) {
		t.Fatalf("Append = %v", err)
	}
	v, _ := e.svc.Poll(context.Background(), id)
	if v.State != VoiceClosed || v.Error != VoiceReasonKillSwitch || !e.tr.current().isClosed() {
		t.Errorf("snapshot = %+v", v)
	}
}

func TestLiveVoiceKillSwitchEventClosesSession(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	e.kill.set(true)
	e.bus.Publish(Event{Topic: TopicKillSwitch})
	v := e.waitSnap(id, func(v VoiceSnapshot) bool { return v.State == VoiceClosed })
	if v.Error != VoiceReasonKillSwitch || !e.tr.current().isClosed() {
		t.Errorf("snapshot = %+v", v)
	}
}

// ---- 無音 ----

func TestLiveVoiceIdleTimeout(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	if e.timers.Last() != VoiceIdleTimeout {
		t.Fatalf("idle timer = %v", e.timers.Last())
	}

	// 4 分後に音声が届けば、満了しても閉じず、残りの時間で張り直す。
	e.clock.Advance(4 * time.Minute)
	if err := e.svc.Append(context.Background(), id, []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute + time.Second) // 最初のタイマーの満了（最後の Append からは 61 秒）
	e.timers.FireAll()
	if v, _ := e.svc.Poll(context.Background(), id); v.State == VoiceClosed {
		t.Fatal("closed although audio arrived within the last 5 minutes")
	}
	if got, want := e.timers.Last(), VoiceIdleTimeout-time.Minute-time.Second; got != want {
		t.Errorf("re-armed for %v, want %v", got, want)
	}

	e.clock.Advance(VoiceIdleTimeout)
	e.timers.FireAll()
	v, _ := e.svc.Poll(context.Background(), id)
	if v.State != VoiceClosed || v.Error != VoiceErrorIdle || !e.tr.current().isClosed() {
		t.Errorf("snapshot = %+v", v)
	}
}

func TestLiveVoiceStopCancelsIdleTimer(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	_ = e.svc.Stop(context.Background(), id)
	if n := e.timers.Active(); n != 0 {
		t.Errorf("active timers = %d", n)
	}
}

// ---- 監査 ----

func TestLiveVoiceAuditStartStopWithoutContent(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeGuide)
	e.completed("i1", "パスワードは秘密の文字列です")
	e.nextCall()
	e.waitSnap(id, func(v VoiceSnapshot) bool { return len(v.Heard) == 1 })
	_ = e.svc.Stop(context.Background(), id)

	entries := e.audit.Entries()
	if len(entries) != 2 || entries[0].Event != "live.voice_start" || entries[1].Event != "live.voice_stop" {
		t.Fatalf("entries = %+v", entries)
	}
	for _, en := range entries {
		if en.Kind != "live" || en.ActorType != domain.ActorHost || en.Result != auditOK {
			t.Errorf("entry = %+v", en)
		}
		if strings.Contains(string(en.DetailJSON), "秘密") {
			t.Errorf("detail leaks the transcript: %s", en.DetailJSON)
		}
		var d map[string]any
		if err := json.Unmarshal(en.DetailJSON, &d); err != nil || d["mode"] != "guide" {
			t.Errorf("detail = %s", en.DetailJSON)
		}
	}
}

func TestVoiceConsentRoundTripAndAudit(t *testing.T) {
	e := newLVEnv(t)
	ctx := context.Background()
	e.store.mu.Lock()
	delete(e.store.values, SettingLiveVoiceConsentAt)
	e.store.mu.Unlock()
	if at, err := e.svc.VoiceConsent(ctx); err != nil || at != nil {
		t.Fatalf("initial consent = %v, %v", at, err)
	}

	if err := e.svc.SetVoiceConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	at, err := e.svc.VoiceConsent(ctx)
	if err != nil || at == nil || !at.Equal(e.clock.Now().Truncate(time.Millisecond)) {
		t.Fatalf("consent = %v, %v", at, err)
	}
	var ms int64
	raw, _, _ := e.store.Get(ctx, SettingLiveVoiceConsentAt)
	if err := json.Unmarshal(raw, &ms); err != nil || ms != e.clock.Now().UnixMilli() {
		t.Errorf("stored %s, want epoch ms %d", raw, e.clock.Now().UnixMilli())
	}
	if err := e.svc.SetVoiceConsent(ctx, true); err != nil { // 変化なし: 監査の行を増やさない
		t.Fatal(err)
	}
	if err := e.svc.SetVoiceConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	if at, _ := e.svc.VoiceConsent(ctx); at != nil {
		t.Errorf("consent after revoke = %v", at)
	}
	if err := e.svc.SetVoiceConsent(ctx, false); err != nil {
		t.Fatal(err)
	}

	rows := e.audit.SyncEntries()
	if len(rows) != 2 {
		t.Fatalf("audit rows = %+v", rows)
	}
	for i, granted := range []bool{true, false} {
		en := rows[i]
		var d map[string]any
		_ = json.Unmarshal(en.DetailJSON, &d)
		if en.Event != "live.voice_consent" || en.Kind != "live" || en.ActorType != domain.ActorHost || en.Result != auditOK || d["granted"] != granted {
			t.Errorf("row %d = %+v (%s)", i, en, en.DetailJSON)
		}
	}
}

func TestVoiceConsentRevokeClosesOpenSession(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	if err := e.svc.SetVoiceConsent(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	v, _ := e.svc.Poll(context.Background(), id)
	if v.State != VoiceClosed || v.Error != VoiceReasonConsentMissing || !e.tr.current().isClosed() {
		t.Errorf("snapshot = %+v", v)
	}
	if st, _ := e.svc.Status(context.Background()); st.Reason != VoiceReasonConsentMissing {
		t.Errorf("status = %+v", st)
	}
}

func TestVoiceConsentIsRolledBackWhenAuditFails(t *testing.T) {
	cases := []struct {
		name    string
		granted bool
	}{{"grant", true}, {"revoke", false}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newLVEnv(t)
			ctx := context.Background()
			if tc.granted {
				e.store.mu.Lock()
				delete(e.store.values, SettingLiveVoiceConsentAt)
				e.store.mu.Unlock()
			}
			before, _ := e.svc.VoiceConsent(ctx)
			var id string
			if !tc.granted {
				id = e.start(domain.LiveModeAct)
			}
			e.audit.SetSyncErr(errors.New("disk full"))
			err := e.svc.SetVoiceConsent(ctx, tc.granted)
			if agentCode(err) != domain.CodeAuditUnavailable {
				t.Fatalf("err = %v", err)
			}
			after, _ := e.svc.VoiceConsent(ctx)
			if (before == nil) != (after == nil) {
				t.Errorf("consent not restored: before %v after %v", before, after)
			}
			if id != "" {
				if v, _ := e.svc.Poll(ctx, id); v.State == VoiceClosed {
					t.Error("a failed revoke must not close the session")
				}
			}
		})
	}
}

// ---- 終了 ----

func TestLiveVoiceCloseStopsSessionsAndGoroutines(t *testing.T) {
	e := newLVEnv(t)
	id := e.start(domain.LiveModeAct)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.svc.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !e.tr.current().isClosed() {
		t.Error("stream not closed")
	}
	if v, _ := e.svc.Poll(context.Background(), id); v.State != VoiceClosed {
		t.Errorf("snapshot = %+v", v)
	}
	if _, err := e.svc.Start(context.Background(), domain.LiveModeAct); err == nil {
		t.Error("Start after Close must fail")
	}
}

func TestNewLiveVoiceServiceRequiresDependencies(t *testing.T) {
	if _, err := NewLiveVoiceService(LiveVoiceConfig{}); err == nil {
		t.Error("want an error")
	}
}

var _ repository.Settings = (*ctlSettings)(nil)
