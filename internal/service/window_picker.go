package service

import (
	"context"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/platform"
)

// WindowPicker はビューア（#157）のウィンドウ一覧の読み取り。選べるのは所有されていない最上位のウィンドウだけで、関連ウィンドウ
// （ダイアログ・メニュー）・自ウィンドウは出さず、昇格・最小化・同一性を確かめられないものは理由つきで選べないものとして返す
// （domain.PickCandidates）。リース・保持者は問わない閲覧系の操作（キルスイッチ中は拒否）。
type WindowPicker interface {
	Candidates(ctx context.Context) ([]domain.PickCandidate, error)
	// Target は windowID の一覧のウィンドウを、スコープ付きリースの T にする WindowRef で返す（MCP の acquire_control の window_id。#310 R3）。
	// 一覧にない（自ウィンドウ・無題・関連ウィンドウ・閉じた）は ErrWindowNotFound（detail.reason target_closed。自ウィンドウの存在を明かさない）、
	// 一覧にあるが選べない（昇格・最小化・検証前の種類）は ErrInputBlocked（detail.reason は束縛が断るのと同じコード）。
	Target(ctx context.Context, windowID string) (domain.WindowRef, error)
}

type windowPicker struct {
	windows platform.WindowManager
	kill    KillSwitchState
}

// NewWindowPicker は WindowPicker を返す。
func NewWindowPicker(windows platform.WindowManager, kill KillSwitchState) WindowPicker {
	return &windowPicker{windows: windows, kill: kill}
}

func (p *windowPicker) Target(ctx context.Context, windowID string) (domain.WindowRef, error) {
	cands, err := p.Candidates(ctx)
	if err != nil {
		return domain.WindowRef{}, err
	}
	for _, c := range cands {
		if c.Window.ID != windowID {
			continue
		}
		if !c.Selectable() {
			return domain.WindowRef{}, domain.ErrInputBlocked.
				WithMsg("the window cannot be selected: "+string(c.Reason)).
				WithDetail("reason", string(c.Reason))
		}
		return c.Ref, nil
	}
	return domain.WindowRef{}, domain.ErrWindowNotFound.
		WithMsg("the window is not available").
		WithDetail("reason", string(domain.ReasonTargetClosed))
}

func (p *windowPicker) Candidates(ctx context.Context) ([]domain.PickCandidate, error) {
	if p.kill != nil && p.kill.Active() {
		return nil, domain.ErrKillSwitchActive
	}
	list, err := p.windows.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	return domain.PickCandidates(list), nil
}
