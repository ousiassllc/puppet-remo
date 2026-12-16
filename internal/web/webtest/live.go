package webtest

import (
	"context"
	"slices"
	"sync"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// LiveAgent は service.LiveAgent のインメモリ実装（ホスト GUI の guitest とリモートの remotetest で共有する）。本物と同じ取り決めを守る:
//   - StartLive は実行中のタスクがあれば domain.ErrLeaseHeldByOther、指示が空・長すぎ・方式が不正なら domain.ErrInvalidArgument
//   - Steer は実行中でない（または別の ID の）タスクなら domain.ErrTaskNotFound。「止めて」の類は SteerStopped でタスクを中断する
//   - Stop は終了済みなら何もしない。無い ID は domain.ErrTaskNotFound
//
// StartErr・SteerErr・StopErr があれば対応するメソッドがそのエラーを返す（状態は変えない）。Snapshot・Has を直接置いて、
// 実行中・終了済みの見え方を作ってもよい。
type LiveAgent struct {
	mu sync.Mutex

	Snapshot service.LiveSnapshot
	Has      bool

	StartErr, SteerErr, StopErr error

	Starts []service.LiveStartInput
	Steers []string // Steer に渡された文
	Stops  []string // Stop に渡されたタスク ID
	By     []domain.Actor
	n      int
}

func (l *LiveAgent) StartLive(_ context.Context, by domain.Actor, in service.LiveStartInput) (domain.Task, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.By = append(l.By, by)
	if l.StartErr != nil {
		return domain.Task{}, l.StartErr
	}
	if l.Has && l.Snapshot.Active {
		return domain.Task{}, domain.ErrLeaseHeldByOther
	}
	if !in.Mode.Valid() || in.Prompt == "" || len([]rune(in.Prompt)) > service.MaxLiveTextRunes {
		return domain.Task{}, domain.ErrInvalidArgument
	}
	l.n++
	l.Starts = append(l.Starts, in)
	id := "live-task-" + string(rune('0'+l.n))
	l.Snapshot = service.LiveSnapshot{TaskID: id, Mode: in.Mode, Status: domain.TaskRunning, Heard: []string{in.Prompt}, Active: true}
	l.Has = true
	return domain.Task{ID: id, Prompt: in.Prompt, Status: domain.TaskRunning}, nil
}

func (l *LiveAgent) Steer(_ context.Context, by domain.Actor, taskID, text string) (service.SteerResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.By = append(l.By, by)
	if l.SteerErr != nil {
		return "", l.SteerErr
	}
	if !l.Has || !l.Snapshot.Active || l.Snapshot.TaskID != taskID {
		return "", domain.ErrTaskNotFound
	}
	if text == "" || len([]rune(text)) > service.MaxLiveTextRunes {
		return "", domain.ErrInvalidArgument
	}
	l.Steers = append(l.Steers, text)
	if domain.IsStopPhrase(text) {
		l.end(domain.TaskCancelled)
		return service.SteerStopped, nil
	}
	l.Snapshot.Heard = append(slices.Clone(l.Snapshot.Heard), text)
	return service.SteerDelivered, nil
}

func (l *LiveAgent) Stop(_ context.Context, by domain.Actor, taskID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.By = append(l.By, by)
	if l.StopErr != nil {
		return l.StopErr
	}
	if !l.Has || l.Snapshot.TaskID != taskID {
		return domain.ErrTaskNotFound
	}
	l.Stops = append(l.Stops, taskID)
	if l.Snapshot.Active {
		l.end(domain.TaskCancelled)
	}
	return nil
}

func (l *LiveAgent) Live(context.Context, domain.Actor) (service.LiveSnapshot, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.Snapshot
	s.Heard = slices.Clone(s.Heard)
	return s, l.Has
}

// end はタスクを終える（l.mu を持って呼ぶ）。
func (l *LiveAgent) end(status domain.TaskStatus) {
	l.Snapshot.Status, l.Snapshot.Active = status, false
}
