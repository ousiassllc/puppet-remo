package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// ライブ操作の印（overlayController の ShowMarks・ClearMarks。FR-LV04）のテスト。偽の Windows・Capturer で進める。

func markAt(x, y int) domain.ScreenMark {
	return domain.ScreenMark{Kind: domain.MarkCircle, At: domain.Point{X: x, Y: y}}
}

func (k *overlayKit) marksShown() []domain.ScreenMark {
	k.t.Helper()
	_, marks := k.windows.MarksShown()
	return marks
}

func (k *overlayKit) nextMarkCall() MarkCall {
	k.t.Helper()
	select {
	case c := <-k.windows.MarkEvents():
		return c
	case <-time.After(waitLimit):
		k.t.Fatal("no marks call")
		return MarkCall{}
	}
}

// ShowMarks は全モニターの構成と印をそのまま Windows へ渡し、次の ShowMarks で置き換える。
func TestOverlayMarksShowAndReplace(t *testing.T) {
	k := newOverlayKit(t)
	var _ service.MarkSink = k.c

	first := []domain.ScreenMark{markAt(10, 20), {Kind: domain.MarkText, At: domain.Point{X: 30, Y: 40}, Text: "ここ"}}
	k.c.ShowMarks("task-1", first)
	calls := k.windows.MarkCalls()
	if len(calls) != 1 || calls[0].Hide || len(calls[0].Monitors) != 2 || calls[0].Monitors[1] != overlayMonitors[1] {
		t.Fatalf("calls = %+v, want one ShowMarks with every monitor", calls)
	}
	if got := k.marksShown(); len(got) != 2 || got[0] != first[0] || got[1] != first[1] {
		t.Fatalf("marks = %+v, want %+v", got, first)
	}

	k.c.ShowMarks("task-1", []domain.ScreenMark{markAt(50, 60)})
	if got := k.marksShown(); len(got) != 1 || got[0] != markAt(50, 60) {
		t.Fatalf("marks after replace = %+v", got)
	}
	if n := len(k.windows.MarkCalls()); n != 2 {
		t.Errorf("calls = %d, want the replace to be a single ShowMarks (no Hide in between)", n)
	}

	// marks が空の ShowMarks は印を消す（annotate の「全部消す」）。
	k.c.ShowMarks("task-1", nil)
	if shown, _ := k.windows.MarksShown(); shown {
		t.Error("an empty ShowMarks must clear the marks")
	}
}

// ClearMarks は持ち主のタスクのときだけ消す。別のタスク・印が無いときは何もしない。
func TestOverlayMarksClearOnlyByTheOwner(t *testing.T) {
	k := newOverlayKit(t)
	k.c.ClearMarks("task-1") // 印が無い
	if n := len(k.windows.MarkCalls()); n != 0 {
		t.Fatalf("calls = %d with no marks, want 0", n)
	}

	k.c.ShowMarks("task-1", []domain.ScreenMark{markAt(1, 1)})
	k.c.ClearMarks("task-2")
	if shown, _ := k.windows.MarksShown(); !shown {
		t.Fatal("another task must not clear the marks")
	}
	k.c.ClearMarks("task-1")
	if shown, _ := k.windows.MarksShown(); shown {
		t.Fatal("the owner's ClearMarks must hide the marks")
	}

	// 持ち主は最後に ShowMarks したタスク。前の持ち主の ClearMarks では消えない。
	k.c.ShowMarks("task-1", []domain.ScreenMark{markAt(1, 1)})
	k.c.ShowMarks("task-2", []domain.ScreenMark{markAt(2, 2)})
	k.c.ClearMarks("task-1")
	if shown, _ := k.windows.MarksShown(); !shown {
		t.Fatal("the previous owner must not clear the new owner's marks")
	}
	k.c.ClearMarks("task-2")
	if shown, _ := k.windows.MarksShown(); shown {
		t.Fatal("marks must be hidden")
	}
}

// 案内モード（guide）のタスクはリースを取らない。リースが無い・解放されることでは印を消さない。
func TestOverlayMarksSurviveLeaseChanges(t *testing.T) {
	k := newOverlayKit(t)
	k.c.ShowMarks("guide-task", []domain.ScreenMark{markAt(5, 5)})

	k.sync() // リース無し
	k.leases.hold(aliceMCP)
	k.sync()
	k.leases.release()
	k.sync()
	if shown, _ := k.windows.MarksShown(); !shown {
		t.Fatal("marks of a task without a lease must stay while the lease changes")
	}
}

// モニター一覧が取れない・0 台のときは出さず、前の印も出したままにしない。回復すれば出せる。
func TestOverlayMarksAreSkippedWhenMonitorsAreUnavailable(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		k := newOverlayKit(t)
		k.capture.SetError("Monitors", errors.New("no desktop"))
		k.c.ShowMarks("t", []domain.ScreenMark{markAt(1, 1)})
		if n := len(k.windows.MarkCalls()); n != 0 {
			t.Fatalf("calls = %d, want none", n)
		}
		k.capture.SetError("Monitors", nil)
		k.c.ShowMarks("t", []domain.ScreenMark{markAt(1, 1)})
		if shown, _ := k.windows.MarksShown(); !shown {
			t.Error("marks must be shown once the monitors can be listed")
		}
	})
	t.Run("no monitors", func(t *testing.T) {
		k := newOverlayKit(t)
		k.c.capture = emptyMonitors{}
		k.c.ShowMarks("t", []domain.ScreenMark{markAt(1, 1)})
		if n := len(k.windows.MarkCalls()); n != 0 {
			t.Fatalf("calls = %d, want none", n)
		}
	})
	t.Run("stale marks are hidden", func(t *testing.T) {
		k := newOverlayKit(t)
		k.c.ShowMarks("t", []domain.ScreenMark{markAt(1, 1)})
		k.capture.SetError("Monitors", errors.New("no desktop"))
		k.c.ShowMarks("t", []domain.ScreenMark{markAt(2, 2)})
		if shown, _ := k.windows.MarksShown(); shown {
			t.Error("the previous marks must not stay on screen")
		}
		// 隠したあとの ClearMarks は何もしない（Hide を重ねない）。
		k.c.ClearMarks("t")
		if n := len(k.windows.MarkCalls()); n != 2 {
			t.Errorf("calls = %d, want Show then Hide", n)
		}
	})
}

// Watch は、キルスイッチの通知とシャットダウン（ctx の終了）で、持ち主を問わず印を隠す。
func TestOverlayMarksHiddenByKillSwitchAndShutdown(t *testing.T) {
	k := newOverlayKit(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := k.c.Watch(ctx)

	k.c.ShowMarks("guide-task", []domain.ScreenMark{markAt(5, 5)})
	k.nextMarkCall()
	k.bus.Publish(service.Event{Topic: service.TopicKillSwitch})
	if c := k.nextMarkCall(); !c.Hide {
		t.Fatalf("call = %+v, want HideMarks after the kill switch", c)
	}

	k.c.ShowMarks("guide-task", []domain.ScreenMark{markAt(6, 6)})
	k.nextMarkCall()
	cancel()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("Watch did not stop")
	}
	if shown, _ := k.windows.MarksShown(); shown {
		t.Error("marks must be hidden before Watch returns")
	}
}
