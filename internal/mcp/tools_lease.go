package mcp

import (
	"context"
	"math"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

const (
	stateIdle            = "idle"
	statePendingApproval = "pending_approval"
	stateHeld            = "held"
)

// acquireControlIn は acquire_control の入力。window_id があれば、リースをそのウィンドウひとつ（と、その関連ウィンドウ）に束縛する（入力スコープ。FR-L09〜L14）。
type acquireControlIn struct {
	WindowID string `json:"window_id,omitempty" jsonschema:"window id from list_windows: bind the lease to this one window and its dialogs and menus, so input cannot reach any other window. Needs capabilities.experimental[\"puppet-remo\"].scoped_lease; omit it for an unbound lease"`
}

// scopeBody は get_control_status と resume_target に出す、スコープ付きのリースの束縛と状態。
type scopeBody struct {
	WindowID string `json:"window_id"`
	Process  string `json:"process_name"`
	// State は active か halted。halted の間は一切の入力を拒否する（target_halted）。resume_target で全条件を確かめ直してから戻す。
	State      string `json:"state"`
	HaltReason string `json:"halt_reason,omitempty"`
	// Members は束縛した時点の対象グループのメンバー数（対象のウィンドウと関連ウィンドウ）。
	Members int `json:"members"`
}

func scopeBodyOf(s *domain.LeaseScope) *scopeBody {
	if s == nil {
		return nil
	}
	return &scopeBody{WindowID: s.Target.ID, Process: s.Process, State: string(s.State), HaltReason: string(s.HaltReason), Members: s.Members}
}

// targetBody は resume_target の成功の出力（service.TargetStatus）。再開できなかったときは Control が input_blocked を返す（halted のままで、理由は detail.reason）。
type targetBody struct {
	State string `json:"state"`
	// Members は検証した対象グループのメンバー数（対象のウィンドウを含む）。
	Members int      `json:"members"`
	Notices []string `json:"notices,omitempty"`
}

// errScopedLeaseUnsupported は、スコープ付きのリースを使えない構成での window_id つきの acquire_control と resume_target の失敗。
var errScopedLeaseUnsupported = domain.ErrInvalidArgument.
	WithMsg("scoped leases are not available on this host (capabilities.experimental[\"puppet-remo\"].scoped_lease is false); use acquire_control without window_id").
	WithDetail("reason", "scoped_lease_unsupported")

// holderBody はリースの保持者。task_id は保持者が agent のときだけ（agent の Actor.SessionID は task_id。domain.Actor）。
type holderBody struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	TaskID string `json:"task_id,omitempty"`
}

func newHolderBody(a domain.Actor) *holderBody {
	b := &holderBody{Kind: string(a.Kind), Label: a.Label}
	if a.Kind == domain.ActorAgent {
		b.TaskID = a.SessionID
	}
	return b
}

// statusBody は get_control_status の出力（API 仕様 §3.3）。
// holder は held のときだけ（pending_approval の要求者は出さない）。mine は held なら保持者が自分、pending_approval なら
// 承認待ちの要求者が自分か。holder.kind は mcp / web / agent（run_task のタスクの実行中）。保持者の種別も照合するので、
// 自分が依頼したタスクの実行中は agent が保持者であり mine は false になる。
type statusBody struct {
	State            string      `json:"state"`
	Holder           *holderBody `json:"holder,omitempty"`
	Mine             bool        `json:"mine"`
	IdleRemainingSec *int        `json:"idle_remaining_sec,omitempty"`
	// Paused は、ホストの人が実際のマウス・キーボードを使っているため、入力系のツールを一時停止している間 true（#270）。
	// 停止中は PausedReason・PausedSince・ResumesAt・ResumesInMs も出る。ResumesAt はホストの入力が続かなければ再開する時刻（RFC 3339）。
	Paused       bool   `json:"paused"`
	PausedReason string `json:"paused_reason,omitempty"`
	PausedSince  string `json:"paused_since,omitempty"`
	ResumesAt    string `json:"resumes_at,omitempty"`
	ResumesInMs  *int64 `json:"resumes_in_ms,omitempty"`
	// Scope は held で、リースがウィンドウひとつに束縛されているときだけ（束縛していないリースは省略）。
	Scope *scopeBody `json:"scope,omitempty"`
}

// addLeaseTools はリースのツールを登録する: FR-M15。いずれもリースは不要。
func (s *Server) addLeaseTools() {
	addAuditedTool(s, "acquire_control",
		"Acquire the control lease explicitly and return the control status. "+
			"Fails with lease_held_by_other when another session holds it or is waiting for the host's approval. "+
			"When the host's approval is required, waits for it and fails with approval_denied (the host denied) or approval_timeout (no answer). "+
			"With window_id (from list_windows) the lease is bound to that one window and the dialogs and menus it owns (a scoped lease): "+
			"input tools then work only there (outside_target_group, target_not_foreground and similar input_blocked reasons otherwise), the clipboard can be written but not read, "+
			"and the lease halts (target_halted) instead of typing into the wrong window when the target moves out of reach; resume_target resumes it. "+
			"The binding is fixed: release_control and acquire again to change it. Not every host supports it: see capabilities.experimental[\"puppet-remo\"].scoped_lease in the initialize result "+
			"(false: window_id fails with invalid_argument, detail.reason scoped_lease_unsupported; acquire without window_id and continue). "+
			"Errors for window_id: window_not_found (not in list_windows or already closed), input_blocked (detail.reason elevated_window, target_minimized, target_unsupported or a capture failure).",
		false, func(in acquireControlIn) map[string]any {
			if in.WindowID == "" {
				return nil
			}
			return map[string]any{"window_id": in.WindowID}
		}, func(ctx context.Context, who domain.Actor, in acquireControlIn) (toolResult, error) {
			if in.WindowID == "" {
				if _, err := s.leases.Acquire(ctx, who); err != nil {
					return toolResult{}, err
				}
				return toolResult{Structured: s.status(who)}, nil
			}
			if s.scopedWindows == nil {
				return toolResult{}, errScopedLeaseUnsupported
			}
			target, err := s.scopedWindows.Target(ctx, in.WindowID)
			if err != nil {
				return toolResult{}, err
			}
			if _, err := s.leases.AcquireScoped(ctx, who, target); err != nil {
				return toolResult{}, err
			}
			return toolResult{Structured: s.status(who)}, nil
		})

	addAuditedTool(s, "resume_target",
		"Resume a scoped lease (acquire_control with window_id) that halted (get_control_status scope.state is halted; every input fails with target_halted until then). "+
			"It re-checks every condition (the window is still the same one and usable, the foreground and focus are inside the window and its dialogs, the window can be captured) "+
			"and resumes only when all pass; it does not bring the window to the foreground by itself (use focus_window first when the reason is target_not_foreground). "+
			"Otherwise it fails with input_blocked (detail.reason says which condition) and the lease stays halted. "+
			"A lease halted by target_closed, target_replaced or target_unsupported cannot be resumed: release_control and acquire_control again. "+
			"An active lease is left as it is. Fails with invalid_argument when the lease is not bound to a window.",
		false, noArgsSummary, func(ctx context.Context, who domain.Actor, _ noArgs) (toolResult, error) {
			if s.scopedWindows == nil {
				return toolResult{}, errScopedLeaseUnsupported
			}
			st, err := s.control.ResumeTarget(ctx, who)
			if err != nil {
				return toolResult{}, err
			}
			return toolResult{Structured: targetBody{State: string(st.State), Members: st.Members, Notices: st.Notices}}, nil
		})

	addAuditedTool(s, "release_control", "Release the control lease. Does nothing when this session does not hold it.",
		false, noArgsSummary, func(_ context.Context, who domain.Actor, _ noArgs) (toolResult, error) {
			s.leases.Release(who)
			return okResult, nil
		})

	addAuditedTool(s, "get_control_status",
		"Get the control lease state: idle, pending_approval (waiting for the host's approval) or held, who holds it, whether this session holds it, and the idle time left. "+
			"Also reports paused: true (with paused_reason, paused_since, resumes_at, resumes_in_ms) while input is paused because the host person is using the mouse or keyboard.",
		true, noArgsSummary, func(_ context.Context, who domain.Actor, _ noArgs) (toolResult, error) {
			return toolResult{Structured: s.status(who)}, nil
		})
}

// status は現在のリース状態を who の視点で返す。ホストの実入力による一時停止の状態を添える。
func (s *Server) status(who domain.Actor) statusBody {
	b := s.leaseStatus(who)
	if s.hostInput == nil {
		return b
	}
	if st := s.hostInput.Status(); st.Paused {
		ms := st.ResumesIn.Milliseconds()
		b.Paused, b.PausedReason = true, service.HostInputReasonHostInput
		b.PausedSince, b.ResumesAt = st.Since.UTC().Format(time.RFC3339Nano), st.ResumesAt.UTC().Format(time.RFC3339Nano)
		b.ResumesInMs = &ms
	}
	return b
}

func (s *Server) leaseStatus(who domain.Actor) statusBody {
	h, ok := s.leases.Holder()
	if !ok {
		if p, pending := s.leases.Pending(); pending {
			return statusBody{State: statePendingApproval, Mine: p.Actor.SameSession(who)}
		}
		return statusBody{State: stateIdle}
	}
	return statusBody{
		State:            stateHeld,
		Holder:           newHolderBody(h.Actor),
		Mine:             h.Actor.SameSession(who),
		IdleRemainingSec: idleSeconds(h),
		Scope:            scopeBodyOf(h.Scope),
	}
}

// idleSeconds は残り時間を秒（切り上げ。負なら 0）にする。
func idleSeconds(h service.Holder) *int {
	sec := max(0, int(math.Ceil(h.IdleRemaining.Seconds())))
	return &sec
}
