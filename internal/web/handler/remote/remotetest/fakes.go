package remotetest

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/handler/remote"
	"github.com/ousiassllc/puppet-remo/internal/web/webtest"
)

// Fakes は Web UI の依存先の偽実装一式。設定してから Deps で使う。
type Fakes struct {
	Sessions *Sessions
	Leases   *Leases
	Control  *Control
	Settings *Settings
	Tasks    *Tasks
	Windows  *Windows
	Live     *webtest.LiveAgent
	Clock    *Clock
}

// Now は Clock の基準の時刻（固定）。
var Now = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

// New は空の状態の Fakes を返す。モニターはメイン 1 枚、既定の画質 70・10 fps。
func New() *Fakes {
	leases := &Leases{}
	return &Fakes{
		Sessions: &Sessions{},
		Leases:   leases,
		Control: &Control{leases: leases, Mons: []domain.Monitor{
			{Index: 0, Name: "DISPLAY1", Primary: true, Size: domain.Size{W: 1920, H: 1080}},
			{Index: 1, Name: "DISPLAY2", Size: domain.Size{W: 1280, H: 720}},
		}},
		Settings: &Settings{Values: service.HostSettings{ViewerDefaultQuality: 70, ViewerDefaultFPS: 10}},
		Tasks:    &Tasks{},
		Windows:  &Windows{},
		Live:     &webtest.LiveAgent{},
		Clock:    &Clock{T: Now},
	}
}

// Deps は Handler の依存先。
func (f *Fakes) Deps() remote.Deps {
	return remote.Deps{Sessions: f.Sessions, Leases: f.Leases, Control: f.Control, Settings: f.Settings, Tasks: f.Tasks, Windows: f.Windows, Live: f.Live, Clock: f.Clock}
}

// Windows はウィンドウ選択の一覧の偽物。
type Windows struct {
	mu    sync.Mutex
	list  []domain.PickCandidate
	Err   error
	Calls int
}

// Set は一覧を置き換える。
func (w *Windows) Set(c ...domain.PickCandidate) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.list = c
}

func (w *Windows) Candidates(context.Context) ([]domain.PickCandidate, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Calls++
	if w.Err != nil {
		return nil, w.Err
	}
	return append([]domain.PickCandidate(nil), w.list...), nil
}

// Clock は固定の時計。
type Clock struct{ T time.Time }

func (c *Clock) Now() time.Time { return c.T }

// Tasks は実行中のタスクの偽の読み取り。
type Tasks struct {
	mu    sync.Mutex
	list  []domain.Task
	Err   error // 非 nil なら Running はこれを返す
	Calls int
}

// SetRunning は実行中のタスクを置き換える。
func (t *Tasks) SetRunning(tasks ...domain.Task) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = tasks
}

func (t *Tasks) Running(context.Context) ([]domain.Task, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Calls++
	if t.Err != nil {
		return nil, t.Err
	}
	return append([]domain.Task(nil), t.list...), nil
}

// Sessions は viewer_id の表。
type Sessions struct {
	mu         sync.Mutex
	n          int
	owner      map[string]string // viewer_id → client ID
	Configured []service.ViewerConfig
	// ConfigureErr が nil でなければ Configure はこれを返す（接続していないビューアなど）。
	ConfigureErr error
}

func (s *Sessions) Issue(c domain.Client) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	id := fmt.Sprintf("VIEWER%02d", s.n)
	if s.owner == nil {
		s.owner = map[string]string{}
	}
	s.owner[id] = c.ID
	return id
}

// Rebind は viewer_id を別のクライアントに束縛し直す（別のクライアントの viewer_id を使う場合のテストの準備）。
func (s *Sessions) Rebind(viewerID, clientID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owner[viewerID] = clientID
}

// Actor は束縛されたクライアントの viewer_id だけを受け付ける（API 仕様 §4.1）。
func (s *Sessions) Actor(viewerID string, c domain.Client) (domain.Actor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner, ok := s.owner[viewerID]; !ok || owner != c.ID {
		return domain.Actor{}, domain.ErrInvalidArgument.WithMsg("unknown viewer_id")
	}
	return domain.Actor{Kind: domain.ActorWeb, ClientID: c.ID, Label: c.DisplayName, SessionID: viewerID}, nil
}

func (s *Sessions) Configure(_ string, _ domain.Client, c service.ViewerConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ConfigureErr != nil {
		return s.ConfigureErr
	}
	s.Configured = append(s.Configured, c)
	return nil
}

// Leases は 1 つのリースを持つ偽の LeaseManager。保持者がいるとき、他者の Acquire は ErrLeaseHeldByOther。
type Leases struct {
	mu      sync.Mutex
	holder  *domain.Actor
	pending *domain.Actor // 承認待ちの要求者（pending_approval）
	revoked *domain.Actor
	// AcquireErr が nil でなければ RequestAcquire はこれを返す（approval_denied など、クールダウン中の即時の拒否。リースは変えない）。
	AcquireErr error
	// ApprovalRequired が true なら、空きのリースへの RequestAcquire は承認待ちにして pending = true を返す。
	ApprovalRequired bool
	Requests         int            // 承認の要求を作った回数
	Revokers         []domain.Actor // Revoke を呼んだ操作主体
	Acquires         int
	Releases         int
	Scoped           []domain.WindowRef // RequestAcquireScoped に渡された対象
	scope            *domain.LeaseScope
}

// Hold は actor が保持している状態にする（テストの準備）。
func (l *Leases) Hold(a domain.Actor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holder, l.revoked = &a, nil
}

// SetPending は actor が承認待ちの状態にする（テストの準備。保持者は外す）。
func (l *Leases) SetPending(a domain.Actor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holder, l.pending = nil, &a
}

// Holding は今の保持者。
func (l *Leases) Holding() (domain.Actor, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder == nil {
		return domain.Actor{}, false
	}
	return *l.holder, true
}

// RequestAcquire は本物と同じ規則の偽物: ApprovalRequired が true なら、承認待ちにして pending = true ですぐ返す
// （承認の要求は Requests に数える。すでに自分が承認待ちなら数えずに同じ結果）。結果の通知（許可・拒否）は呼び出し側が
// SetPending・Hold で状態を作って表す。
func (l *Leases) RequestAcquire(_ context.Context, who domain.Actor) (service.Lease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Acquires++
	if l.AcquireErr != nil {
		return service.Lease{}, false, l.AcquireErr
	}
	if l.pending != nil {
		if l.pending.SameSession(who) {
			return service.Lease{ID: "lease-1", Holder: who, Since: time.Unix(0, 0)}, true, nil
		}
		return service.Lease{}, false, domain.ErrLeaseHeldByOther
	}
	if l.holder != nil && !l.holder.SameSession(who) {
		return service.Lease{}, false, domain.ErrLeaseHeldByOther
	}
	lease := service.Lease{ID: "lease-1", Holder: who, Since: time.Unix(0, 0)}
	if l.ApprovalRequired && l.holder == nil {
		l.Requests++
		l.holder, l.pending = nil, &who
		return lease, true, nil
	}
	l.holder, l.revoked = &who, nil
	return lease, false, nil
}

// RequestAcquireScoped は RequestAcquire と同じ規則で、束縛した対象を Scoped に記録する（スコープ付きのリースは Holder の Scope に出る）。
func (l *Leases) RequestAcquireScoped(ctx context.Context, who domain.Actor, target domain.WindowRef) (service.Lease, bool, error) {
	lease, pending, err := l.RequestAcquire(ctx, who)
	if err != nil {
		return lease, pending, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Scoped = append(l.Scoped, target)
	scope := domain.LeaseScope{Target: target, Process: "app.exe", Members: 1, State: domain.ScopeActive}
	l.scope = &scope
	lease.Scope = &scope
	return lease, pending, nil
}

func (l *Leases) Release(who domain.Actor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Releases++
	if l.holder != nil && l.holder.SameSession(who) {
		l.holder, l.scope = nil, nil
	}
}

func (l *Leases) Revoke(by domain.Actor) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Revokers = append(l.Revokers, by)
	if !by.Kind.CanRevokeLease() {
		return domain.ErrInvalidArgument
	}
	if l.holder != nil {
		h := *l.holder
		l.holder, l.revoked = nil, &h
	}
	return nil
}

func (l *Leases) Holder() (service.Holder, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder == nil {
		return service.Holder{}, false
	}
	return service.Holder{LeaseID: "lease-1", Actor: *l.holder, Since: time.Unix(0, 0), Scope: l.scope}, true
}

func (l *Leases) Pending() (service.PendingLease, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending == nil {
		return service.PendingLease{}, false
	}
	return service.PendingLease{LeaseID: "lease-1", Actor: *l.pending, Since: time.Unix(0, 0)}, true
}

// check は Control の入力の前提（保持者であること）。
func (l *Leases) check(who domain.Actor) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.holder == nil && l.revoked != nil && l.revoked.SameSession(who):
		return domain.ErrLeaseRevoked
	case l.holder == nil:
		return domain.ErrLeaseRequired
	case !l.holder.SameSession(who):
		return domain.ErrLeaseHeldByOther
	}
	return nil
}

// Control は入力を記録する偽の Control。リースの前提と ctrl+alt+delete の拒否は本物と同じ規則（domain.CheckKeyCombo）。
type Control struct {
	leases *Leases
	Mons   []domain.Monitor
	// MonitorsErr が nil でなければ Monitors はこれを返す。
	MonitorsErr error
	// DoErr が nil でなければ、リースの確認のあとの Do はこれを返す（desktop_unavailable など）。
	DoErr error

	mu        sync.Mutex
	Ops       []domain.Op
	Clipboard string
}

func (c *Control) Monitors(context.Context) ([]domain.Monitor, error) {
	if c.MonitorsErr != nil {
		return nil, c.MonitorsErr
	}
	return c.Mons, nil
}

func (c *Control) Do(_ context.Context, who domain.Actor, op domain.Op) (service.Result, error) {
	if err := c.leases.check(who); err != nil {
		return service.Result{}, err
	}
	if kp, ok := op.(domain.KeyPress); ok {
		if err := domain.CheckKeyCombo(kp.Keys); err != nil {
			return service.Result{}, err
		}
	}
	if c.DoErr != nil {
		return service.Result{}, c.DoErr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Ops = append(c.Ops, op)
	switch o := op.(type) {
	case domain.ClipboardWrite:
		c.Clipboard = o.Text
	case domain.ClipboardRead:
		return service.Result{Text: c.Clipboard}, nil
	}
	return service.Result{}, nil
}

// Settings は設定の読み出し。
type Settings struct {
	Values service.HostSettings
	Err    error
}

func (s *Settings) Load(context.Context) (service.HostSettings, error) {
	if s.Err != nil {
		return service.HostSettings{}, s.Err
	}
	return s.Values, nil
}
