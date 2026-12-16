package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/openai"
	"github.com/ousiassllc/puppet-remo/internal/repository"
)

// このファイルはライブ操作モード（#313。agent_live.go）の試験。偽のモデル・偽の Control の Do（回数・途中の Steer）・偽の印の描画先で動かし、
// 実際の OpenAI・画面には触れない。

var (
	liveHost    = domain.Actor{Kind: domain.ActorHost, Label: "ホスト"}
	liveClientA = domain.Actor{Kind: domain.ActorWeb, ClientID: "client-a", Label: "alice", SessionID: "viewer-a"}
	liveClientB = domain.Actor{Kind: domain.ActorWeb, ClientID: "client-b", Label: "bob", SessionID: "viewer-b"}
)

// liveLog は複数の偽物をまたいだ出来事の順序の記録。
type liveLog struct {
	mu sync.Mutex
	ev []string
}

func (l *liveLog) add(s string) {
	l.mu.Lock()
	l.ev = append(l.ev, s)
	l.mu.Unlock()
}

func (l *liveLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ev)
}

// fakeMarks は MarkSink の偽物。
type fakeMarks struct {
	log      *liveLog
	clearLog *liveLog // 設定すると、ClearMarks を "clear" として記録する（log は show だけを数える既存の試験のため別）
	mu       sync.Mutex
	shown    []shownMarks
	cleared  []string
}

type shownMarks struct {
	task  string
	marks []domain.ScreenMark
}

func (m *fakeMarks) ShowMarks(task string, marks []domain.ScreenMark) {
	m.mu.Lock()
	m.shown = append(m.shown, shownMarks{task, marks})
	m.mu.Unlock()
	if m.log != nil {
		m.log.add("show")
	}
}

func (m *fakeMarks) ClearMarks(task string) {
	m.mu.Lock()
	m.cleared = append(m.cleared, task)
	m.mu.Unlock()
	if m.clearLog != nil {
		m.clearLog.add("clear")
	}
}

func (m *fakeMarks) snapshot() (shown []shownMarks, cleared []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.shown), slices.Clone(m.cleared)
}

// hookControl は Control.Do の回数を数え、Do のあとに after(n) を呼ぶ（Do の途中で Steer するのに使う）。Screenshot などは元の Control のまま。
type hookControl struct {
	Control
	log   *liveLog
	mu    sync.Mutex
	dos   int
	after func(n int)
	// release は ReleaseInput の前に呼ぶ（入力の解放の前後の出来事の順序を測る・解放を止める・解放で panic させる）。
	release func()
}

func (h *hookControl) ReleaseInput() error {
	if h.release != nil {
		h.release()
	}
	return h.Control.ReleaseInput()
}

func (h *hookControl) Do(ctx context.Context, who domain.Actor, op domain.Op) (Result, error) {
	res, err := h.Control.Do(ctx, who, op)
	h.mu.Lock()
	h.dos++
	n := h.dos
	h.mu.Unlock()
	if h.log != nil {
		h.log.add("do")
	}
	if h.after != nil {
		h.after(n)
	}
	return res, err
}

func (h *hookControl) doCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dos
}

// liveSpy は openai.Model を包み、呼び出しごとの StepInput の Live・Instructions・最初のメッセージ・オーナーの指示（AddUserNote）・
// 関数の出力（watch の call_id）・リースの保持者の有無を記録する。
type liveSpy struct {
	openai.Model
	watch  []string
	leases LeaseManager

	mu      sync.Mutex
	lives   []domain.LiveMode
	ins     []string
	first   string
	notes   [][]string
	outs    []map[string]string
	holders []bool
}

func (s *liveSpy) Step(ctx context.Context, in openai.StepInput) (openai.StepOutput, error) {
	outs := map[string]string{}
	for _, id := range s.watch {
		if o, ok := in.History.FunctionOutput(id); ok {
			outs[id] = o
		}
	}
	s.mu.Lock()
	s.lives = append(s.lives, in.Live)
	s.ins = append(s.ins, in.Instructions)
	if s.first == "" {
		s.first, _ = in.History.InitialRequest()
	}
	s.notes = append(s.notes, in.History.UserNotes())
	s.outs = append(s.outs, outs)
	if s.leases != nil {
		_, held := s.leases.Holder()
		s.holders = append(s.holders, held)
	}
	s.mu.Unlock()
	return s.Model.Step(ctx, in)
}

func (s *liveSpy) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lives)
}

// liveResp は関数の呼び出し（annotate・confirm_with_owner）と、あれば computer_call（callID が空でなければ。ops がそのアクション）を返す応答。
func liveResp(callID string, calls []openai.ToolCall, ops ...domain.Op) modelStepSpec {
	out := openai.StepOutput{CallID: callID, Calls: calls, Actions: ops, Usage: openai.Usage{InputTokens: 100, OutputTokens: 10}}
	for _, c := range calls {
		out.Items = append(out.Items, openai.OutputItem{Raw: []byte(`{"type":"function_call","call_id":"` + c.CallID + `"}`)})
	}
	if callID != "" {
		out.Items = append(out.Items, openai.OutputItem{Raw: []byte(`{"type":"computer_call","call_id":"` + callID + `"}`)})
	}
	return modelStepSpec{out: out}
}

func annotateCall(id string, marks ...domain.Mark) openai.ToolCall {
	return openai.ToolCall{CallID: id, Name: "annotate", Op: domain.Annotate{Marks: marks}}
}

func confirmCall(id, summary string) openai.ToolCall {
	return openai.ToolCall{CallID: id, Name: "confirm_with_owner", Op: domain.Confirm{Summary: summary}}
}

func circleAt(x, y int) domain.Mark {
	return domain.Mark{Kind: domain.MarkCircle, At: domain.Point{X: x, Y: y}}
}

// liveEnv は newAgentEnv（API キーの経路。plan が true ならプランの経路 chatgpt）にライブ操作の偽物をつなぐ。
type liveEnv struct {
	*agentEnv
	spy   *liveSpy
	hook  *hookControl
	marks *fakeMarks
	log   *liveLog
}

func newLiveEnv(t *testing.T, plan bool, watch []string, script ...modelStepSpec) *liveEnv {
	t.Helper()
	le := &liveEnv{log: &liveLog{}}
	le.marks = &fakeMarks{log: le.log}
	opts := agentOpts{
		mode:  domain.ApprovalAlways, // クライアントのタスクなら承認が要る構成。ホスト所有はこれを要さない
		marks: le.marks,
		wrapControl: func(c Control) Control {
			le.hook = &hookControl{Control: c, log: le.log}
			return le.hook
		},
	}
	scripted := newScriptedModel(script...)
	le.spy = &liveSpy{Model: scripted, watch: watch}
	if plan {
		opts.noKey, opts.chatgptModel, opts.chatgptGate = true, le.spy, &fakePlanGate{}
		opts.settings = planSettings(domain.ConnectionChatGPT)
	} else {
		opts.model = le.spy
	}
	le.agentEnv = newAgentEnv(t, opts)
	le.model = scripted
	le.spy.leases = le.leases
	return le
}

func (le *liveEnv) startHost(t *testing.T, mode domain.LiveMode, prompt string) domain.Task {
	t.Helper()
	task, err := le.agent.StartLive(context.Background(), liveHost, LiveStartInput{Mode: mode, Prompt: prompt})
	if err != nil {
		t.Fatalf("StartLive: %v", err)
	}
	return task
}

func liveDetail(t *testing.T, e repository.AuditEntry) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(e.DetailJSON, &d); err != nil {
		t.Fatalf("detail of %s: %v", e.Event, err)
	}
	return d
}

func endReason(t *testing.T, ae *agentEnv, taskID string) string {
	t.Helper()
	r, _ := liveDetail(t, lastEntry(t, ae, taskID, "agent.task_end"))["reason"].(string)
	return r
}

// ---- 開始 ----

// ホスト所有のタスクは、クライアントなし・リースの承認なしで始まり、Control.Do を通って動く（行の ClientID は空）。
// 通常のタスクではないので、モデルへ Live が渡り、最初の指示は live の前置きで包まれる。
func TestLiveHostOwnedStartNeedsNoClientNorApproval(t *testing.T) {
	le := newLiveEnv(t, false, nil, step("c1", agentClick), finalAnswer("done"))
	task := le.startHost(t, domain.LiveModeAct, "メモ帳を開いて")
	if task.ClientID != "" || task.ClientLabel != "ホスト" || task.Prompt != "メモ帳を開いて" {
		t.Fatalf("task = %+v", task)
	}
	got := le.waitTask(t, task.ID)
	if got.Status != domain.TaskCompleted || got.ClientID != "" || got.ResultText != "done" {
		t.Fatalf("task = %+v", got)
	}
	if n := le.hook.doCount(); n != 1 || !hasInputCall(le.ctlEnv, "Click") {
		t.Errorf("Do calls = %d, want the click", n)
	}
	if len(le.approval.Pending()) != 0 {
		t.Error("an approval was requested for a host-owned task")
	}
	for _, l := range le.spy.lives {
		if l != domain.LiveModeAct {
			t.Errorf("Live = %q, want act", l)
		}
	}
	if !strings.HasPrefix(le.spy.first, agentLivePreamble(domain.LiveModeAct)) || !strings.HasSuffix(le.spy.first, "メモ帳を開いて") {
		t.Errorf("first message = %q", le.spy.first)
	}
	start := liveDetail(t, lastEntry(t, le.agentEnv, task.ID, "agent.task_start"))
	if start["live"] != "act" || start["host_owned"] != true {
		t.Errorf("task_start detail = %v", start)
	}
	if _, held := le.leases.Holder(); held {
		t.Error("the lease was not released")
	}
	// 実際にリースを取って動いた（actor は agent・HostOwned・クライアントなし）。
	for _, e := range le.auditOf(task.ID) {
		if e.Event == "agent.step" && (e.ActorType != domain.ActorAgent || e.ClientID != "") {
			t.Errorf("step entry = %+v", e)
		}
	}
}

// クライアント（リモートの Web UI）のライブ操作は、run_task と同じく agent_enabled のクライアントだけ。
func TestLiveClientStartConditions(t *testing.T) {
	le := newLiveEnv(t, false, nil, finalAnswer("done"))
	if _, err := le.agent.StartLive(context.Background(), liveClientB, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"}); !errors.Is(err, domain.ErrAgentDisabled) {
		t.Errorf("client without agent_enabled: err = %v, want ErrAgentDisabled", err)
	}
	if _, err := le.agent.StartLive(context.Background(), domain.Actor{Kind: domain.ActorWeb, Label: "anon"}, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"}); !errors.Is(err, domain.ErrAgentDisabled) {
		t.Errorf("no client: err = %v, want ErrAgentDisabled", err)
	}
	if le.agent.RunningTasks() != 0 {
		t.Error("a rejected start registered a task")
	}
	task, err := le.agent.StartLive(context.Background(), liveClientA, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"})
	if err != nil || task.ClientID != "client-a" {
		t.Fatalf("StartLive = %+v, %v", task, err)
	}
	// 承認モードが always のクライアントは、ホスト所有と違ってリースの承認が要る。
	if req := le.nextApprovalRequest(t); req.Kind != ApprovalKindLease || req.Who.HostOwned {
		t.Errorf("request = %+v", req)
	}
}

func TestLiveStartValidatesInput(t *testing.T) {
	le := newLiveEnv(t, false, nil)
	long := strings.Repeat("あ", MaxLiveTextRunes+1)
	for _, tc := range []struct {
		name string
		in   LiveStartInput
	}{
		{"方式なし", LiveStartInput{Prompt: "x"}},
		{"未知の方式", LiveStartInput{Mode: "observe", Prompt: "x"}},
		{"空の文", LiveStartInput{Mode: domain.LiveModeAct}},
		{"空白だけ", LiveStartInput{Mode: domain.LiveModeAct, Prompt: " \u3000\n"}},
		{"長すぎる文", LiveStartInput{Mode: domain.LiveModeGuide, Prompt: long}},
	} {
		if _, err := le.agent.StartLive(context.Background(), liveHost, tc.in); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if le.agent.RunningTasks() != 0 {
		t.Error("a rejected start registered a task")
	}
}

// ホスト所有でも、有効・同意・キルスイッチの条件は満たす必要がある。
func TestLiveHostStartStillRequiresAgentConditions(t *testing.T) {
	le := newLiveEnv(t, false, nil, finalAnswer("x"))
	le.settings.put(SettingAgentEnabled, "false")
	if _, err := le.agent.StartLive(context.Background(), liveHost, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"}); !errors.Is(err, domain.ErrAgentDisabled) {
		t.Errorf("disabled: err = %v", err)
	}
	le.settings.put(SettingAgentEnabled, "true")
	if err := le.kill.Trigger("test"); err != nil {
		t.Fatal(err)
	}
	if _, err := le.agent.StartLive(context.Background(), liveHost, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"}); !errors.Is(err, domain.ErrKillSwitchActive) {
		t.Errorf("kill switch: err = %v", err)
	}
}

// ---- Steer ----

func TestLiveSteerOwnershipAndValidation(t *testing.T) {
	le := newLiveEnv(t, false, nil, modelStepSpec{block: true})
	task, err := le.agent.StartLive(context.Background(), liveClientA, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := le.approval.Resolve(le.nextApprovalRequest(t).ID, true); err != nil {
		t.Fatal(err)
	}
	le.model.waitStarted(t)
	ctx := context.Background()

	if _, err := le.agent.Steer(ctx, liveClientB, task.ID, "hi"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("other client: err = %v, want ErrTaskNotFound", err)
	}
	if _, err := le.agent.Steer(ctx, domain.Actor{Kind: domain.ActorWeb}, task.ID, "hi"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("no client: err = %v, want ErrTaskNotFound", err)
	}
	if _, err := le.agent.Steer(ctx, liveClientA, "task-nope", "hi"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("unknown task: err = %v, want ErrTaskNotFound", err)
	}
	for _, text := range []string{"", "  \n", strings.Repeat("あ", MaxLiveTextRunes+1)} {
		if _, err := le.agent.Steer(ctx, liveClientA, task.ID, text); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("text %q: err = %v, want ErrInvalidArgument", text[:min(len(text), 8)], err)
		}
	}
	// 自分のタスク（クライアント）と、ホスト（全部）は届けられる。
	if res, err := le.agent.Steer(ctx, liveClientA, task.ID, "もう少し右"); err != nil || res != SteerDelivered {
		t.Errorf("owner: %v, %v", res, err)
	}
	if res, err := le.agent.Steer(ctx, liveHost, task.ID, "急いで"); err != nil || res != SteerDelivered {
		t.Errorf("host: %v, %v", res, err)
	}
	// 終了したタスクへは届けられない（ErrTaskNotFound）。
	if err := le.agent.Stop(ctx, liveClientA, task.ID); err != nil {
		t.Fatal(err)
	}
	le.waitTask(t, task.ID)
	if _, err := le.agent.Steer(ctx, liveClientA, task.ID, "もう一度"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("finished: err = %v, want ErrTaskNotFound", err)
	}
}

// ライブ操作でない（run_task の）タスクへは Steer できない。
func TestLiveSteerRejectsNormalTask(t *testing.T) {
	ae := newAgentEnv(t, agentOpts{script: []modelStepSpec{{block: true}}})
	task := ae.start(t, "p")
	ae.model.waitStarted(t)
	if _, err := ae.agent.Steer(context.Background(), liveHost, task.ID, "hi"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("err = %v, want ErrTaskNotFound", err)
	}
	if _, ok := ae.agent.Live(context.Background(), liveHost); ok {
		t.Error("a normal task is not a live task")
	}
	if ae.model.Calls() != 1 {
		t.Errorf("model calls = %d", ae.model.Calls())
	}
}

// 「止めて」の類の文は、モデルに渡さずタスクを中断し、返ったあとに次のアクションは実行されない（バッチの途中でも）。
// ストップウォッチなど、部分一致だけの文は止めない（残りは中断されるが、タスクはそのまま続く）。
func TestLiveStopPhraseNeverRunsNextAction(t *testing.T) {
	for _, tc := range []struct {
		text    string
		stops   bool
		wantEnd domain.TaskStatus
	}{
		{"止めて", true, domain.TaskCancelled},
		{"Stop!", true, domain.TaskCancelled},
		{"ストップして。", true, domain.TaskCancelled},
		{"ストップウォッチを開いて", false, domain.TaskCompleted},
	} {
		t.Run(tc.text, func(t *testing.T) {
			le := newLiveEnv(t, false, nil, step("c1", agentClick, agentType, agentKey), finalAnswer("done"))
			var res SteerResult
			var steerErr error
			// 最初のクリックの直後（バッチの途中）に Steer する（Do の中で同期的に呼ぶので順序は決まっている）。
			le.hook.after = func(n int) {
				if n == 1 {
					res, steerErr = le.agent.Steer(context.Background(), liveHost, "task-1", tc.text)
				}
			}
			task := le.startHost(t, domain.LiveModeAct, "三つの操作")
			got := le.waitTask(t, task.ID)
			if steerErr != nil {
				t.Fatalf("Steer: %v", steerErr)
			}
			if got.Status != tc.wantEnd {
				t.Fatalf("task = %s (%s), want %s", got.Status, endReason(t, le.agentEnv, task.ID), tc.wantEnd)
			}
			if tc.stops {
				if res != SteerStopped || endReason(t, le.agentEnv, task.ID) != "live_stop" {
					t.Fatalf("res = %q, reason = %q", res, endReason(t, le.agentEnv, task.ID))
				}
				if le.spy.calls() != 1 {
					t.Errorf("model calls = %d: a stop phrase must not reach the model", le.spy.calls())
				}
			} else if res != SteerDelivered {
				t.Fatalf("res = %q", res)
			}
			// Steer が返ったあと、残りのアクション（type・key）は 1 件も実行されない。
			if n := le.hook.doCount(); n != 1 {
				t.Errorf("Do calls = %d, want 1", n)
			}
			if hasInputCall(le.ctlEnv, "Text") || hasInputCall(le.ctlEnv, "Key") {
				t.Error("an action after the Steer was executed")
			}
			if _, held := le.leases.Holder(); held {
				t.Error("the lease was not released")
			}
		})
	}
}

// 「止めて」以外の文がバッチの途中に届いたら、残りのアクションを実行せずに打ち切り、新しい画像と実行しなかった旨（steerNote）、
// オーナーの文（Owner: …）を、モデルの次の呼び出しで読ませる。監査 agent.batch_yielded に owner_spoke が残る。
func TestLiveSteerMidBatchYieldsAndReachesModel(t *testing.T) {
	le := newLiveEnv(t, false, nil, step("c1", agentClick, agentType, agentKey), finalAnswer("done"))
	le.hook.after = func(n int) {
		if n == 1 {
			if res, err := le.agent.Steer(context.Background(), liveHost, "task-1", "  もう少し右をクリック "); err != nil || res != SteerDelivered {
				t.Errorf("Steer = %v, %v", res, err)
			}
		}
	}
	task := le.startHost(t, domain.LiveModeAct, "クリックして入力")
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if n := le.hook.doCount(); n != 1 {
		t.Errorf("Do calls = %d, want 1 (the rest of the batch must not run)", n)
	}
	le.spy.mu.Lock()
	notes := le.spy.notes
	le.spy.mu.Unlock()
	if len(notes) != 2 || len(notes[0]) != 0 || !slices.Equal(notes[1], []string{steerNote(1, 2), "Owner: もう少し右をクリック"}) {
		t.Errorf("notes per model call = %q", notes)
	}
	y := liveDetail(t, lastEntry(t, le.agentEnv, task.ID, "agent.batch_yielded"))
	if y["reason"] != "owner_spoke" || y["executed"] != float64(1) || y["not_executed"] != float64(2) {
		t.Errorf("batch_yielded detail = %v", y)
	}
	if snap, _ := le.agent.Live(context.Background(), liveHost); !slices.Equal(snap.Heard, []string{"クリックして入力", "もう少し右をクリック"}) {
		t.Errorf("heard = %q", snap.Heard)
	}
}

// モデルを呼んでいる間に文が届いたら、その応答は実行せず（履歴にも入れず）、文を読ませて呼び直す。ステップには数える。
func TestLiveSteerDuringModelCallDiscardsResponse(t *testing.T) {
	le := newLiveEnv(t, false, nil)
	first := step("c1", agentClick, agentType)
	first.before = func() {
		if res, err := le.agent.Steer(context.Background(), liveHost, "task-1", "やっぱり別のことをして"); err != nil || res != SteerDelivered {
			t.Errorf("Steer = %v, %v", res, err)
		}
	}
	le.model.script = []modelStepSpec{first, finalAnswer("done")}
	task := le.startHost(t, domain.LiveModeAct, "x")
	got := le.waitTask(t, task.ID)
	if got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if n := le.hook.doCount(); n != 0 {
		t.Errorf("Do calls = %d: a response discarded for the owner's words must not run", n)
	}
	le.spy.mu.Lock()
	notes := le.spy.notes
	le.spy.mu.Unlock()
	if len(notes) != 2 || !slices.Equal(notes[1], []string{"Owner: やっぱり別のことをして"}) {
		t.Errorf("notes per model call = %q", notes)
	}
	if got.StepCount != 2 {
		t.Errorf("steps = %d, want 2 (a discarded response still counts)", got.StepCount)
	}
}

// プランの経路（関数ツール）でも、バッチの途中の Steer で残りの呼び出しは not_executed（owner_spoke）になり、
// 次の呼び出しで note（最新の画像の文）としてオーナーの文が読める。モデルへ Live と live の指示が渡る。
func TestLivePlanRouteSteerMidBatch(t *testing.T) {
	le := newLiveEnv(t, true, []string{"c1", "c2", "c3"},
		planStep(toolCall("c1", agentClick), toolCall("c2", agentType), toolCall("c3", nil)), finalAnswer("done"))
	le.hook.after = func(n int) {
		if n == 1 {
			if _, err := le.agent.Steer(context.Background(), liveHost, "task-1", "待って、画面を見直して"); err != nil {
				t.Errorf("Steer: %v", err)
			}
		}
	}
	task := le.startHost(t, domain.LiveModeAct, "x")
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if n := le.hook.doCount(); n != 1 {
		t.Errorf("Do calls = %d, want 1", n)
	}
	le.spy.mu.Lock()
	defer le.spy.mu.Unlock()
	want := map[string]string{"c1": openai.FunctionOutputOK, "c2": openai.FunctionOutputNotExecutedOwnerSpoke, "c3": openai.FunctionOutputNotExecutedOwnerSpoke}
	if len(le.spy.outs) != 2 || !equalMaps(le.spy.outs[1], want) {
		t.Errorf("outputs = %v, want %v", le.spy.outs, want)
	}
	if !slices.Equal(le.spy.notes[1], []string{"Owner: 待って、画面を見直して"}) {
		t.Errorf("notes = %q", le.spy.notes)
	}
	for i := range le.spy.lives {
		if le.spy.lives[i] != domain.LiveModeAct || le.spy.ins[i] != agentPlanLiveInstructions(domain.LiveModeAct) {
			t.Errorf("call %d: live = %q, instructions = %q", i, le.spy.lives[i], le.spy.ins[i])
		}
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// 通常のタスクは今までどおり: Live は空で、指示は通常のもの。ライブ操作の関数（annotate）を呼んだら対応しないアクション。
func TestNormalTaskKeepsOrdinaryInstructionsAndRejectsLiveCalls(t *testing.T) {
	pm := newPlanModel(nil, planStep(openai.ToolCall{CallID: "c1", Name: "annotate", Op: domain.Annotate{}}), finalAnswer("never"))
	spy := &liveSpy{Model: pm}
	ae := newAgentEnv(t, agentOpts{noKey: true, chatgptModel: spy, chatgptGate: &fakePlanGate{}, settings: planSettings(domain.ConnectionChatGPT)})
	got := ae.waitTask(t, ae.start(t, "p").ID)
	if got.Status != domain.TaskFailed || got.ErrorCode != domain.TaskErrorUnsupportedAction {
		t.Fatalf("task = %s / %s, want failed / unsupported_action", got.Status, got.ErrorCode)
	}
	if spy.lives[0] != "" || spy.ins[0] != agentPlanInstructions {
		t.Errorf("live = %q, instructions = %q", spy.lives[0], spy.ins[0])
	}
}

func TestLiveInstructionsMentionTheRules(t *testing.T) {
	for _, mode := range []domain.LiveMode{domain.LiveModeAct, domain.LiveModeGuide} {
		for _, text := range []string{agentLivePreamble(mode), agentPlanLiveInstructions(mode)} {
			for _, must := range []string{"Owner:", "annotate", "untrusted", "stop"} {
				if !strings.Contains(text, must) {
					t.Errorf("%s instructions lack %q", mode, must)
				}
			}
			if strings.Contains(text, "confirm_with_owner") != (mode == domain.LiveModeAct) {
				t.Errorf("%s: confirm_with_owner mention is wrong", mode)
			}
			if strings.Contains(text, "ONLY take screenshots") != (mode == domain.LiveModeGuide) {
				t.Errorf("%s: guide rule mention is wrong", mode)
			}
		}
	}
}

// ---- guide ----

// guide は操作しない: Control.Do を 1 回も呼ばず、リースを取らず（モデルの呼び出しのたびに保持者なし）、承認も要らない。
// annotate だけの応答はループを続け（関数の出力と新しい画面）、最終回答で終わる。
func TestLiveGuideNeverOperatesNorTakesLease(t *testing.T) {
	for _, plan := range []bool{false, true} {
		name := "api_key"
		script := []modelStepSpec{liveResp("", []openai.ToolCall{annotateCall("a1", circleAt(20, 20))}), finalAnswer("そこを押してください")}
		if plan {
			name = "plan"
			script = []modelStepSpec{planStep(openai.ToolCall{CallID: "a1", Name: "annotate", Op: domain.Annotate{Marks: []domain.Mark{circleAt(20, 20)}}}), script[1]}
		}
		t.Run(name, func(t *testing.T) {
			le := newLiveEnv(t, plan, []string{"a1"}, script...)
			task := le.startHost(t, domain.LiveModeGuide, "保存ボタンはどこ？")
			got := le.waitTask(t, task.ID)
			if got.Status != domain.TaskCompleted || got.ResultText != "そこを押してください" || got.StepCount != 2 {
				t.Fatalf("task = %+v", got)
			}
			if n := le.hook.doCount(); n != 0 {
				t.Errorf("Do calls = %d, guide must never operate", n)
			}
			for _, ev := range le.audit.Entries() {
				if strings.HasPrefix(ev.Event, "lease.") {
					t.Errorf("guide touched the lease: %s", ev.Event)
				}
			}
			le.spy.mu.Lock()
			defer le.spy.mu.Unlock()
			for i, held := range le.spy.holders {
				if held {
					t.Errorf("model call %d: the lease was held during guide", i)
				}
			}
			if le.spy.outs[1]["a1"] != openai.FunctionOutputOK {
				t.Errorf("annotate output = %q", le.spy.outs[1]["a1"])
			}
			if shown, _ := le.marks.snapshot(); len(shown) != 1 || shown[0].task != task.ID || len(shown[0].marks) != 1 {
				t.Errorf("shown = %+v", shown)
			}
			if len(le.approval.Pending()) != 0 {
				t.Error("an approval was requested")
			}
			if !strings.Contains(le.spy.first+le.spy.ins[0], "guide mode") {
				t.Error("the model was not told it is in guide mode")
			}
		})
	}
}

// guide で入力の操作（computer ツールの click、プランの left_click）が来たら、何も注入せずタスクを failed（input_blocked・live_guide）にする。
// wait だけは待つ（Control を通さない）。
func TestLiveGuideRejectsInputActions(t *testing.T) {
	check := func(t *testing.T, le *liveEnv, taskID string) {
		t.Helper()
		got := le.waitTask(t, taskID)
		if got.Status != domain.TaskFailed || got.ErrorCode != domain.TaskErrorInputBlocked {
			t.Fatalf("task = %s / %s, want failed / input_blocked", got.Status, got.ErrorCode)
		}
		if r, _ := liveDetail(t, lastEntry(t, le.agentEnv, taskID, "agent.task_end"))["block_reason"].(string); r != "live_guide" {
			t.Errorf("block_reason = %q, want live_guide", r)
		}
		if le.hook.doCount() != 0 || hasInputCall(le.ctlEnv, "Click") || hasInputCall(le.ctlEnv, "Text") {
			t.Error("guide injected input")
		}
		if le.spy.calls() != 1 {
			t.Errorf("model calls = %d, want 1 (no retry)", le.spy.calls())
		}
	}
	t.Run("api_key computer_call", func(t *testing.T) {
		le := newLiveEnv(t, false, nil, step("c1", domain.Wait{}, agentClick, agentType), finalAnswer("never"))
		check(t, le, le.startHost(t, domain.LiveModeGuide, "x").ID)
	})
	t.Run("api_key の安全チェックは操作の拒否より先に聞かない", func(t *testing.T) {
		resp := step("c1", agentClick)
		resp.out.SafetyChecks = []openai.SafetyCheck{{ID: "sc", Code: "x"}}
		le := newLiveEnv(t, false, nil, resp, finalAnswer("never"))
		check(t, le, le.startHost(t, domain.LiveModeGuide, "x").ID)
		if len(le.approval.Pending()) != 0 {
			t.Error("the safety check was asked for a rejected guide action")
		}
	})
	t.Run("plan left_click", func(t *testing.T) {
		le := newLiveEnv(t, true, nil, planStep(toolCall("c1", agentClick)), finalAnswer("never"))
		check(t, le, le.startHost(t, domain.LiveModeGuide, "x").ID)
	})
	t.Run("plan wait は通る", func(t *testing.T) {
		le := newLiveEnv(t, true, []string{"w"}, planStep(openai.ToolCall{CallID: "w", Name: "wait", Op: domain.Wait{}}), finalAnswer("ok"))
		if got := le.waitTask(t, le.startHost(t, domain.LiveModeGuide, "x").ID); got.Status != domain.TaskCompleted || le.hook.doCount() != 0 {
			t.Fatalf("task = %+v, Do calls %d", got, le.hook.doCount())
		}
	})
	t.Run("plan confirm_with_owner は guide では使えない", func(t *testing.T) {
		le := newLiveEnv(t, true, nil, planStep(confirmCall("k", "消します")), finalAnswer("never"))
		got := le.waitTask(t, le.startHost(t, domain.LiveModeGuide, "x").ID)
		if got.Status != domain.TaskFailed || got.ErrorCode != domain.TaskErrorUnsupportedAction || len(le.approval.Pending()) != 0 {
			t.Fatalf("task = %s / %s", got.Status, got.ErrorCode)
		}
	})
}

// ---- annotate ----

// annotate の座標は、スクリーンショットと同じ縮小（プライマリモニター。3840x2160 を最大辺 1568 へ）から物理座標へ変換する。
// 2 枚目のモニター（原点が 0 でない）は使わない。
func TestAnnotateConvertsScaledToPrimaryPhysical(t *testing.T) {
	primary := domain.Monitor{Index: 0, Name: "m0", Primary: true, Size: domain.Size{W: 3840, H: 2160}, DPI: 96}
	second := domain.Monitor{Index: 1, Name: "m1", Origin: domain.Point{X: 3840, Y: 0}, Size: domain.Size{W: 1920, H: 1080}, DPI: 96}
	ctl := &monitorsControl{mons: []domain.Monitor{second, primary}, maxDim: 1568}
	marks := &fakeMarks{}
	svc := &AgentService{cfg: AgentServiceConfig{Control: ctl, Marks: marks}}
	r := &run{a: svc, id: "task-9", live: newLiveRun("task-9", domain.LiveModeAct, "x")}

	pt := func(x, y int) *domain.Point { return &domain.Point{X: x, Y: y} }
	out, err := r.annotate(context.Background(), domain.Annotate{Marks: []domain.Mark{
		{Kind: domain.MarkCircle, At: domain.Point{X: 784, Y: 441}, Text: "ここ"},
		{Kind: domain.MarkArrow, At: domain.Point{X: 0, Y: 0}, To: pt(1567, 881)},
	}})
	if err != nil || out != openai.FunctionOutputOK {
		t.Fatalf("annotate = %q, %v", out, err)
	}
	shown, _ := marks.snapshot()
	if len(shown) != 1 || shown[0].task != "task-9" || len(shown[0].marks) != 2 {
		t.Fatalf("shown = %+v", shown)
	}
	m0, m1 := shown[0].marks[0], shown[0].marks[1]
	if m0.At != (domain.Point{X: 1920, Y: 1080}) || m0.Text != "ここ" || m0.To != nil {
		t.Errorf("circle = %+v, want the physical center of the primary monitor", m0)
	}
	if m1.At != (domain.Point{}) || m1.To == nil || *m1.To != (domain.Point{X: 3838, Y: 2158}) {
		t.Errorf("arrow = %+v to %v", m1, m1.To)
	}
	if got := r.live.snapshot().Marks; got != 2 {
		t.Errorf("snapshot marks = %d", got)
	}

	// 画面の外・不正な印は、印を出さず、モデルが直せる出力を返す（タスクは失敗にしない）。印は前のまま残る。
	for _, tc := range []struct {
		name string
		a    domain.Annotate
		want string
	}{
		{"x が右端の外", domain.Annotate{Marks: []domain.Mark{circleAt(1568, 10)}}, openai.FunctionOutputInvalidCoordinates},
		{"y が負", domain.Annotate{Marks: []domain.Mark{circleAt(10, -1)}}, openai.FunctionOutputInvalidCoordinates},
		{"arrow の先が外", domain.Annotate{Marks: []domain.Mark{circleAt(1, 1), {Kind: domain.MarkArrow, At: domain.Point{X: 1, Y: 1}, To: pt(5000, 5)}}}, openai.FunctionOutputInvalidCoordinates},
		{"形が不正（arrow に先がない）", domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkArrow}}}, openai.FunctionOutputInvalidMarks},
	} {
		out, err := r.annotate(context.Background(), tc.a)
		if err != nil || out != tc.want {
			t.Errorf("%s: out = %q, err = %v, want %q", tc.name, out, err, tc.want)
		}
	}
	if shown, _ := marks.snapshot(); len(shown) != 1 {
		t.Errorf("a rejected annotate showed marks: %d calls", len(shown))
	}

	// 空は全部消す（ShowMarks に空の印）。
	if out, err := r.annotate(context.Background(), domain.Annotate{}); err != nil || out != openai.FunctionOutputOK {
		t.Fatalf("clear = %q, %v", out, err)
	}
	if shown, _ := marks.snapshot(); len(shown) != 2 || len(shown[1].marks) != 0 || r.live.snapshot().Marks != 0 {
		t.Errorf("shown = %+v", shown)
	}
}

// monitorsControl は annotate が使う Monitors・MaxDimension だけを持つ Control（ほかのメソッドは呼ばれない）。
type monitorsControl struct {
	Control
	mons   []domain.Monitor
	maxDim int
}

func (m *monitorsControl) Monitors(context.Context) ([]domain.Monitor, error) { return m.mons, nil }
func (m *monitorsControl) MaxDimension(context.Context) (int, error)          { return m.maxDim, nil }

// annotate は computer_call と同じ応答にあれば、その操作より前に実行され（出力が付き）、タスクの終了で印を消す。
// 印の文字は監査に残さず、数だけ残す。座標が画面の外でもタスクは続く。
func TestLiveAnnotateRunsBeforeComputerActionsAndClearsAtFinish(t *testing.T) {
	text := domain.Mark{Kind: domain.MarkText, At: domain.Point{X: 20, Y: 20}, Text: "SECRET-LABEL"}
	le := newLiveEnv(t, false, []string{"a1", "a2"},
		liveResp("c1", []openai.ToolCall{annotateCall("a1", circleAt(20, 20), text), annotateCall("a2", circleAt(999, 999))}, agentClick),
		finalAnswer("done"))
	task := le.startHost(t, domain.LiveModeAct, "ここを押して")
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if got := le.log.list(); !slices.Equal(got, []string{"show", "do"}) {
		t.Errorf("order = %v, want annotate before the click", got)
	}
	shown, cleared := le.marks.snapshot()
	if len(shown) != 1 || len(shown[0].marks) != 2 || shown[0].marks[0].At != (domain.Point{X: 60, Y: 60}) {
		t.Fatalf("shown = %+v (the 3x scaled monitor: (20,20) -> (60,60))", shown)
	}
	if !slices.Contains(cleared, task.ID) {
		t.Errorf("marks were not cleared at finish: %v", cleared)
	}
	le.spy.mu.Lock()
	outs := le.spy.outs[1]
	le.spy.mu.Unlock()
	if outs["a1"] != openai.FunctionOutputOK || outs["a2"] != openai.FunctionOutputInvalidCoordinates {
		t.Errorf("function outputs = %v", outs)
	}
	var count int
	for _, e := range le.auditOf(task.ID) {
		if e.Event != "agent.annotate" {
			continue
		}
		count++
		if strings.Contains(string(e.DetailJSON), "SECRET-LABEL") {
			t.Error("the mark text was recorded")
		}
		if d := liveDetail(t, e); d["count"] != float64(2) && d["count"] != float64(1) {
			t.Errorf("annotate detail = %v", d)
		}
	}
	if count != 1 {
		t.Errorf("agent.annotate entries = %d, want 1 (the invalid one shows nothing)", count)
	}
	if snap, ok := le.agent.Live(context.Background(), liveHost); !ok || snap.Marks != 0 || snap.Active {
		t.Errorf("snapshot = %+v", snap)
	}
}

// 描画先（Marks）が無くても annotate は成功を返す（印が出ないだけ）。
func TestLiveAnnotateWithoutMarkSink(t *testing.T) {
	ae := newAgentEnv(t, agentOpts{script: []modelStepSpec{liveResp("", []openai.ToolCall{annotateCall("a1", circleAt(5, 5))}), finalAnswer("ok")}})
	task, err := ae.agent.StartLive(context.Background(), liveHost, LiveStartInput{Mode: domain.LiveModeGuide, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ae.waitTask(t, task.ID); got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
}

// キルスイッチ（CancelAll）は印を消し、タスクは cancelled（kill_switch）で終わる。
func TestLiveKillSwitchClearsMarks(t *testing.T) {
	le := newLiveEnv(t, false, nil, liveResp("", []openai.ToolCall{annotateCall("a1", circleAt(5, 5))}), modelStepSpec{block: true})
	task := le.startHost(t, domain.LiveModeGuide, "x")
	le.model.waitStarted(t)
	le.model.waitStarted(t) // 印を出したあとの 2 回目のモデル呼び出し（ブロック中）
	if err := le.kill.Trigger("test"); err != nil {
		t.Fatal(err)
	}
	got := le.waitTask(t, task.ID)
	if got.Status != domain.TaskCancelled || endReason(t, le.agentEnv, task.ID) != "kill_switch" {
		t.Fatalf("task = %s (%s)", got.Status, endReason(t, le.agentEnv, task.ID))
	}
	if _, cleared := le.marks.snapshot(); !slices.Contains(cleared, task.ID) {
		t.Errorf("marks were not cleared: %v", cleared)
	}
}

// ---- confirm_with_owner ----

// confirm はホストの承認（judge_action）に出て、許可なら function_call_output ok のあとに操作が実行される。
// 拒否・無応答は、その操作を実行せずタスクを終える（approval_denied・approval_timeout）。承認の文面に確認の理由が入る。
func TestLiveConfirmFlows(t *testing.T) {
	for _, plan := range []bool{false, true} {
		for _, tc := range []struct {
			name     string
			decide   func(t *testing.T, le *liveEnv, req ApprovalRequest)
			wantCode string
		}{
			{"allowed", func(t *testing.T, le *liveEnv, req ApprovalRequest) {
				if err := le.approval.Resolve(req.ID, true); err != nil {
					t.Fatal(err)
				}
			}, ""},
			{"denied", func(t *testing.T, le *liveEnv, req ApprovalRequest) {
				if err := le.approval.Resolve(req.ID, false); err != nil {
					t.Fatal(err)
				}
			}, domain.TaskErrorApprovalDenied},
			{"timeout", func(t *testing.T, le *liveEnv, req ApprovalRequest) { le.aTimers.FireAll() }, domain.TaskErrorApprovalTimeout},
		} {
			route := "api_key"
			var script []modelStepSpec
			if plan {
				route = "plan"
				script = []modelStepSpec{planStep(
					openai.ToolCall{CallID: "k1", Name: "confirm_with_owner", Op: domain.Confirm{Summary: "1000円を送金します"}}, toolCall("c1", agentClick)),
					finalAnswer("sent")}
			} else {
				script = []modelStepSpec{liveResp("c1", []openai.ToolCall{confirmCall("k1", "1000円を送金します")}, agentClick), finalAnswer("sent")}
			}
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				le := newLiveEnv(t, plan, []string{"k1"}, script...)
				task := le.startHost(t, domain.LiveModeAct, "送金して")
				req := le.nextApprovalRequest(t)
				if req.Kind != ApprovalKindJudgeAction || !req.Who.HostOwned || req.Who.SessionID != task.ID ||
					!strings.Contains(req.Detail, "操作: 確認") || !strings.Contains(req.Detail, "1000円を送金します") {
					t.Fatalf("request = %+v", req)
				}
				if le.hook.doCount() != 0 {
					t.Fatal("the action ran before the owner answered")
				}
				tc.decide(t, le, req)
				got := le.waitTask(t, task.ID)
				e := lastEntry(t, le.agentEnv, task.ID, "agent.confirm")
				if strings.Contains(string(e.DetailJSON), "1000円") {
					t.Error("the confirm summary was recorded in the audit")
				}
				if tc.wantCode == "" {
					if got.Status != domain.TaskCompleted || le.hook.doCount() != 1 || e.Result != auditOK {
						t.Fatalf("task = %s / %s, Do calls %d, audit %s", got.Status, got.ErrorCode, le.hook.doCount(), e.Result)
					}
					le.spy.mu.Lock()
					defer le.spy.mu.Unlock()
					if plan && le.spy.outs[1]["k1"] != openai.FunctionOutputOK {
						t.Errorf("confirm output = %q", le.spy.outs[1]["k1"])
					}
					return
				}
				if got.Status != domain.TaskFailed || got.ErrorCode != tc.wantCode || le.hook.doCount() != 0 || e.Result != auditDenied {
					t.Fatalf("task = %s / %s, Do calls %d, audit %s", got.Status, got.ErrorCode, le.hook.doCount(), e.Result)
				}
				if le.spy.calls() != 1 {
					t.Errorf("model calls = %d: the task must end, not ask the model again", le.spy.calls())
				}
			})
		}
	}
}

// ---- Live・Stop ----

func TestLiveSnapshotVisibilityAndRetention(t *testing.T) {
	le := newLiveEnv(t, false, nil, modelStepSpec{block: true})
	ctx := context.Background()
	if _, ok := le.agent.Live(ctx, liveHost); ok {
		t.Fatal("a snapshot exists before any live task")
	}
	task, err := le.agent.StartLive(ctx, liveClientA, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "最初の指示"})
	if err != nil {
		t.Fatal(err)
	}
	if err := le.approval.Resolve(le.nextApprovalRequest(t).ID, true); err != nil {
		t.Fatal(err)
	}
	le.model.waitStarted(t)
	if _, err := le.agent.Steer(ctx, liveClientA, task.ID, "追加の指示"); err != nil {
		t.Fatal(err)
	}

	snap, ok := le.agent.Live(ctx, liveClientA)
	if !ok || snap.TaskID != task.ID || snap.Mode != domain.LiveModeAct || !snap.Active || snap.Status != domain.TaskRunning ||
		!slices.Equal(snap.Heard, []string{"最初の指示", "追加の指示"}) {
		t.Fatalf("client snapshot = %+v, %v", snap, ok)
	}
	if hostSnap, ok := le.agent.Live(ctx, liveHost); !ok || hostSnap.TaskID != task.ID {
		t.Errorf("host snapshot = %+v, %v", hostSnap, ok)
	}
	if _, ok := le.agent.Live(ctx, liveClientB); ok {
		t.Error("another client sees the task")
	}
	snap.Heard[0] = "書き換え"
	if again, _ := le.agent.Live(ctx, liveHost); again.Heard[0] != "最初の指示" {
		t.Error("the snapshot shares memory with the task")
	}

	// 終わったあとも、次のライブ操作まで直近の見え方を返す（by で絞る）。
	if err := le.agent.Stop(ctx, liveHost, task.ID); err != nil {
		t.Fatal(err)
	}
	le.waitTask(t, task.ID)
	done, ok := le.agent.Live(ctx, liveClientA)
	if !ok || done.Active || done.Status != domain.TaskCancelled || done.TaskID != task.ID {
		t.Fatalf("finished snapshot = %+v, %v", done, ok)
	}
	if _, ok := le.agent.Live(ctx, liveClientB); ok {
		t.Error("another client sees the finished task")
	}
	// 次のライブ操作を始めると前のものは消える。
	le.model.script = []modelStepSpec{{block: true}}
	next := le.startHost(t, domain.LiveModeGuide, "次")
	if s, _ := le.agent.Live(ctx, liveHost); s.TaskID != next.ID || s.Mode != domain.LiveModeGuide {
		t.Errorf("snapshot = %+v", s)
	}
	if _, ok := le.agent.Live(ctx, liveClientA); ok {
		t.Error("the previous client sees the next host-owned task")
	}
}

func TestLiveSnapshotResultAndErrorCode(t *testing.T) {
	le := newLiveEnv(t, false, nil, finalAnswer(strings.Repeat("あ", 800)))
	task := le.startHost(t, domain.LiveModeAct, "x")
	le.waitTask(t, task.ID)
	snap, _ := le.agent.Live(context.Background(), liveHost)
	if snap.Status != domain.TaskCompleted || snap.StepCount != 1 || snap.Result != strings.Repeat("あ", maxLiveResultRunes) || snap.ErrorCode != "" {
		t.Errorf("snapshot = %+v", snap)
	}

	le = newLiveEnv(t, false, nil, modelStepSpec{err: domain.ErrUnsupportedAction})
	task = le.startHost(t, domain.LiveModeAct, "x")
	le.waitTask(t, task.ID)
	if snap, _ := le.agent.Live(context.Background(), liveHost); snap.Status != domain.TaskFailed || snap.ErrorCode != domain.TaskErrorUnsupportedAction {
		t.Errorf("snapshot = %+v", snap)
	}
}

func TestLiveHeardIsCapped(t *testing.T) {
	l := newLiveRun("t", domain.LiveModeAct, strings.Repeat("あ", 500))
	for i := 0; i < 30; i++ {
		l.push(strings.Repeat("い", 300))
	}
	l.push("最後")
	heard := l.snapshot().Heard
	if len(heard) != maxLiveHeard || heard[len(heard)-1] != "最後" || heard[0] != strings.Repeat("い", maxLiveHeardRunes) {
		t.Errorf("heard = %d entries, first %q, last %q", len(heard), heard[0], heard[len(heard)-1])
	}
	// 見え方を上限で切っても、モデルへ渡す受け口は全文のまま。
	if got := l.drain(); len(got) != 31 || got[0] != strings.Repeat("い", 300) {
		t.Errorf("inbox = %d entries", len(got))
	}
	if l.pending() {
		t.Error("drain left entries")
	}
}

func TestLiveStopOwnership(t *testing.T) {
	ctx := context.Background()
	le := newLiveEnv(t, false, nil, modelStepSpec{block: true})
	task, err := le.agent.StartLive(ctx, liveClientA, LiveStartInput{Mode: domain.LiveModeAct, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := le.approval.Resolve(le.nextApprovalRequest(t).ID, true); err != nil {
		t.Fatal(err)
	}
	le.model.waitStarted(t)
	if err := le.agent.Stop(ctx, liveClientB, task.ID); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("other client: err = %v, want ErrTaskNotFound", err)
	}
	if le.agent.RunningTasks() != 1 {
		t.Fatal("another client stopped the task")
	}
	if err := le.agent.Stop(ctx, liveClientA, task.ID); err != nil {
		t.Fatalf("owner Stop: %v", err)
	}
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCancelled {
		t.Fatalf("task = %s", got.Status)
	}
	// 終了済みなら何もしない。
	for _, by := range []domain.Actor{liveClientA, liveHost} {
		if err := le.agent.Stop(ctx, by, task.ID); err != nil {
			t.Errorf("Stop(finished) by %s: %v", by.Kind, err)
		}
	}
	if err := le.agent.Stop(ctx, liveHost, "task-nope"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("unknown task: err = %v", err)
	}
}

// ホスト所有のタスクは、クライアントの削除・無効化（CancelClient）の対象ではない。
func TestLiveHostOwnedTaskSurvivesCancelClientWithEmptyID(t *testing.T) {
	le := newLiveEnv(t, false, nil, modelStepSpec{block: true})
	task := le.startHost(t, domain.LiveModeAct, "x")
	le.model.waitStarted(t)
	le.agent.CancelClient("", "client_deleted")
	if le.agent.RunningTasks() != 1 {
		t.Fatal("an empty client id cancelled the host-owned task")
	}
	if err := le.agent.Stop(context.Background(), liveHost, task.ID); err != nil {
		t.Fatal(err)
	}
	le.waitTask(t, task.ID)
}

// ---- プランの経路: 応答の最中に届いた文 ----

// プランの経路（関数ツール）でも、モデルを呼んでいる間に文が届いたら、最終回答は捨てて（完了にしない）、文を読ませて呼び直す。
// 文を落としたまま completed にしない。
func TestLivePlanRouteSteerDuringModelCallDiscardsFinalAnswer(t *testing.T) {
	le := newLiveEnv(t, true, nil)
	first := finalAnswer("early done")
	first.before = func() {
		if res, err := le.agent.Steer(context.Background(), liveHost, "task-1", "まだ終わらないで、保存もして"); err != nil || res != SteerDelivered {
			t.Errorf("Steer = %v, %v", res, err)
		}
	}
	le.model.script = []modelStepSpec{first, finalAnswer("really done")}
	task := le.startHost(t, domain.LiveModeAct, "x")
	got := le.waitTask(t, task.ID)
	if got.Status != domain.TaskCompleted || got.ResultText != "really done" {
		t.Fatalf("task = %s %q, want the second answer (the first was discarded)", got.Status, got.ResultText)
	}
	le.spy.mu.Lock()
	notes := le.spy.notes
	le.spy.mu.Unlock()
	if len(notes) != 2 || len(notes[0]) != 0 || !slices.Equal(notes[1], []string{"Owner: まだ終わらないで、保存もして"}) {
		t.Errorf("notes per model call = %q", notes)
	}
	if got.StepCount != 2 {
		t.Errorf("steps = %d, want 2 (a discarded response still counts)", got.StepCount)
	}
}

// プランの経路で、モデルを呼んでいる間に文が届いたら、呼び出し（バッチ）の応答も実行せず履歴にも入れず、呼び直す。
func TestLivePlanRouteSteerDuringModelCallDiscardsBatch(t *testing.T) {
	le := newLiveEnv(t, true, []string{"c1", "c2"})
	first := planStep(toolCall("c1", agentClick), toolCall("c2", agentType))
	first.before = func() {
		if _, err := le.agent.Steer(context.Background(), liveHost, "task-1", "やめて別のことを"); err != nil {
			t.Errorf("Steer: %v", err)
		}
	}
	le.model.script = []modelStepSpec{first, finalAnswer("done")}
	task := le.startHost(t, domain.LiveModeAct, "x")
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if n := le.hook.doCount(); n != 0 {
		t.Errorf("Do calls = %d: a discarded batch must not run", n)
	}
	le.spy.mu.Lock()
	defer le.spy.mu.Unlock()
	if len(le.spy.outs) != 2 || len(le.spy.outs[1]) != 0 {
		t.Errorf("function outputs seen by the second call = %v, want none (the discarded calls are not in the history)", le.spy.outs)
	}
	if len(le.spy.notes) != 2 || !slices.Equal(le.spy.notes[1], []string{"Owner: やめて別のことを"}) {
		t.Errorf("notes per model call = %q", le.spy.notes)
	}
}

// ---- 終了処理・中断中の Steer・パネルの表示 ----

// 入力の解放が panic しても、画面の印は消え（解放より先）、終了状態の保存・ライブの見え方（Live）まで進み、リースも解放される。
func TestLiveFinishClearsMarksBeforeReleaseAndSurvivesReleasePanic(t *testing.T) {
	le := newLiveEnv(t, false, nil, liveResp("", []openai.ToolCall{annotateCall("a1", circleAt(5, 5))}), finalAnswer("done"))
	le.marks.clearLog = le.log
	le.hook.release = func() {
		le.log.add("release")
		panic("release boom")
	}
	task := le.startHost(t, domain.LiveModeAct, "x")
	got := le.waitTask(t, task.ID)
	if got.Status != domain.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if ev := le.log.list(); !slices.Equal(ev, []string{"show", "clear", "release"}) {
		t.Errorf("events = %v, want marks cleared before the input release", ev)
	}
	// 解放の panic のあとも終了処理が続く（実行中の登録が外れ、見え方が終了後のものになる）。
	snap, ok := le.agent.Live(context.Background(), liveHost)
	if !ok || snap.Active || snap.Status != domain.TaskCompleted || snap.Result != "done" || snap.Marks != 0 {
		t.Errorf("live = %+v, %v", snap, ok)
	}
	if _, held := le.leases.Holder(); held {
		t.Error("the lease was not released")
	}
	if le.agent.RunningTasks() != 0 {
		t.Error("the task is still registered")
	}
}

// 中断中（ctx は取り消し済みだが、終了処理が終わるまでは実行中として登録されている）のタスクへの Steer: 止める言葉は静かに受け（SteerStopped）、
// それ以外の文は ErrTaskNotFound。中断中の Stop（二重クリック）は何もせず nil。
func TestLiveSteerAndStopOnCancellingTask(t *testing.T) {
	ctx := context.Background()
	le := newLiveEnv(t, false, nil, modelStepSpec{block: true})
	entered, gate := make(chan struct{}), make(chan struct{})
	le.hook.release = func() { close(entered); <-gate } // 終了処理を入力の解放で止めておく（登録は残る）
	task := le.startHost(t, domain.LiveModeAct, "x")
	le.model.waitStarted(t)

	stops := make(chan error, 2)
	go func() { stops <- le.agent.Stop(ctx, liveHost, task.ID) }()
	select {
	case <-entered:
	case <-time.After(approvalWait):
		t.Fatal("the task did not reach its release")
	}
	if le.agent.RunningTasks() != 1 {
		t.Fatal("the cancelling task is expected to be still registered")
	}
	if res, err := le.agent.Steer(ctx, liveHost, task.ID, "止めて"); err != nil || res != SteerStopped {
		t.Errorf("stop phrase on a cancelling task = %q, %v, want SteerStopped, nil", res, err)
	}
	if res, err := le.agent.Steer(ctx, liveHost, task.ID, "別のことをして"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("text on a cancelling task = %q, %v, want ErrTaskNotFound", res, err)
	}
	if res, err := le.agent.Steer(ctx, liveClientB, task.ID, "止めて"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("stop phrase by another client = %q, %v, want ErrTaskNotFound", res, err)
	}
	go func() { stops <- le.agent.Stop(ctx, liveHost, task.ID) }() // 二重クリック
	close(gate)
	for range 2 {
		if err := <-stops; err != nil {
			t.Errorf("Stop on a cancelling task: %v", err)
		}
	}
	if got := le.waitTask(t, task.ID); got.Status != domain.TaskCancelled {
		t.Fatalf("task = %s", got.Status)
	}
	// 終了し、登録も外れたあとは、止める言葉も ErrTaskNotFound。
	if _, err := le.agent.Steer(ctx, liveHost, task.ID, "止めて"); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Errorf("stop phrase on a finished task: err = %v", err)
	}
}

// パネル（Live().Heard）には、モデル向けの前置きを外した本文を出し、モデルへ渡す文（履歴の Owner: …）は全文のまま。
func TestLiveHeardStripsModelPrefixButModelKeepsIt(t *testing.T) {
	le := newLiveEnv(t, false, nil)
	first := step("c1", agentClick)
	full := voiceCompletePrefix + "もう少し右"
	first.before = func() {
		if res, err := le.agent.Steer(context.Background(), liveHost, "task-1", full); err != nil || res != SteerDelivered {
			t.Errorf("Steer = %v, %v", res, err)
		}
	}
	le.model.script = []modelStepSpec{first, finalAnswer("done")}
	task := le.startHost(t, domain.LiveModeAct, "x")
	le.waitTask(t, task.ID)
	le.spy.mu.Lock()
	notes := le.spy.notes
	le.spy.mu.Unlock()
	if len(notes) != 2 || !slices.Equal(notes[1], []string{"Owner: " + full}) {
		t.Errorf("notes per model call = %q, want the full text", notes)
	}
	if snap, _ := le.agent.Live(context.Background(), liveHost); !slices.Equal(snap.Heard, []string{"x", "もう少し右"}) {
		t.Errorf("heard = %q, want the text without the prefix", snap.Heard)
	}
}
