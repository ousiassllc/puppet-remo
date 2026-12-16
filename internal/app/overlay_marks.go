package app

import (
	"context"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// ライブ操作の印（FR-LV04）をホストの画面へ出し入れする overlayController の側。service.MarkSink を満たす。
//
// 印の持ち主はタスク（marksTask）で、消すのは「その持ち主の ClearMarks」・キルスイッチ・シャットダウンだけ。
// リースの有無では消さない: 案内モード（guide）のタスクはリースを取らないので、リースが無いことは印を消す理由にならない
// （操作モードのタスクが終わったときの掃除は、AgentService が ClearMarks で行う）。
var _ service.MarkSink = (*overlayController)(nil)

// marksMonitorsTimeout はモニター一覧を取る待ち時間の上限（印の描画でタスクを長く止めない）。
const marksMonitorsTimeout = 3 * time.Second

// ShowMarks は印を marks に置き換える（taskID が新しい持ち主。marks が空なら消す）。モニター一覧が取れなければ、前の印を残さず出さない。
// 失敗はログに残すだけで、タスクを止めない。
func (o *overlayController) ShowMarks(taskID string, marks []domain.ScreenMark) {
	o.marksMu.Lock()
	defer o.marksMu.Unlock()
	if len(marks) == 0 {
		o.hideMarksLocked()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), marksMonitorsTimeout)
	defer cancel()
	monitors, err := o.capture.Monitors(ctx)
	if err != nil || len(monitors) == 0 {
		o.log.Warn("marks are not shown: cannot list monitors", "err", err, "monitors", len(monitors))
		o.hideMarksLocked() // 前の印を出したままにしない
		return
	}
	o.windows.ShowMarks(monitors, marks)
	o.marksShown, o.marksTask = true, taskID
}

// ClearMarks は taskID の印を消す。今の印が別のタスクのもの（または印が無い）なら何もしない。
func (o *overlayController) ClearMarks(taskID string) {
	o.marksMu.Lock()
	defer o.marksMu.Unlock()
	if o.marksShown && o.marksTask == taskID {
		o.hideMarksLocked()
	}
}

// hideMarks は持ち主を問わず印を消す（キルスイッチ・シャットダウン）。
func (o *overlayController) hideMarks() {
	o.marksMu.Lock()
	defer o.marksMu.Unlock()
	o.hideMarksLocked()
}

func (o *overlayController) hideMarksLocked() {
	if !o.marksShown {
		return
	}
	o.marksShown, o.marksTask = false, ""
	o.windows.HideMarks()
}
