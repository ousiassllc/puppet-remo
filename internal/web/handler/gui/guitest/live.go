package guitest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// errUnknownVoiceSession は知らない・閉じたセッションへの Append・Poll の失敗。本物（service.LiveVoiceService）と同じく service.ErrNotFound を包む。
var errUnknownVoiceSession = fmt.Errorf("voice session is closed or unknown: %w", service.ErrNotFound)

// LiveVoice は gui.Deps.LiveVoice（service.LiveVoice）のインメモリ実装。セッションは 1 つだけ（本物と同じ）。
// StatusV が使えない状態なら Start は domain.ErrAgentDisabled（detail.reason = StatusV.Reason）。Poll は Snap を返す。
type LiveVoice struct {
	mu sync.Mutex

	StatusV   service.VoiceStatus
	StatusErr error
	Snap      service.VoiceSnapshot

	StartErr, AppendErr, PollErr, StopErr error

	Modes   []domain.LiveMode // Start の mode
	Audio   [][]byte          // Append された音声（呼び出しごと）
	Stopped []string
	id      string
}

// NewLiveVoice は声を使える状態（同意済み・キー登録済み）の偽物を返す。
func NewLiveVoice() *LiveVoice {
	return &LiveVoice{StatusV: service.VoiceStatus{Available: true}, Snap: service.VoiceSnapshot{State: service.VoiceListening}}
}

func (v *LiveVoice) Status(context.Context) (service.VoiceStatus, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.StatusV, v.StatusErr
}

func (v *LiveVoice) Start(_ context.Context, mode domain.LiveMode) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.StartErr != nil {
		return "", v.StartErr
	}
	if !v.StatusV.Available {
		return "", domain.NewError(domain.CodeAgentDisabled, "voice is unavailable", map[string]any{"reason": v.StatusV.Reason})
	}
	v.Modes = append(v.Modes, mode)
	v.id = "voice-1"
	return v.id, nil
}

func (v *LiveVoice) Append(_ context.Context, id string, pcm16 []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.AppendErr != nil {
		return v.AppendErr
	}
	if id != v.id {
		return errUnknownVoiceSession
	}
	v.Audio = append(v.Audio, slices.Clone(pcm16))
	return nil
}

func (v *LiveVoice) Poll(_ context.Context, id string) (service.VoiceSnapshot, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.PollErr != nil {
		return service.VoiceSnapshot{}, v.PollErr
	}
	if id != v.id {
		return service.VoiceSnapshot{}, errUnknownVoiceSession
	}
	s := v.Snap
	s.Heard = slices.Clone(s.Heard)
	return s, nil
}

func (v *LiveVoice) Stop(_ context.Context, id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.StopErr != nil {
		return v.StopErr
	}
	v.Stopped = append(v.Stopped, id)
	return nil
}

// LiveVoiceSettings は gui.Deps.LiveVoiceSettings（service.LiveVoiceSettings）のインメモリ実装。At が同意の日時（nil なら未同意）。
type LiveVoiceSettings struct {
	mu    sync.Mutex
	clock *FixedClock

	At       *time.Time
	ReadErr  error
	WriteErr error
	Calls    []bool // SetVoiceConsent に渡された granted
}

func (s *LiveVoiceSettings) VoiceConsent(context.Context) (*time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.At, s.ReadErr
}

func (s *LiveVoiceSettings) SetVoiceConsent(_ context.Context, granted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.WriteErr != nil {
		return s.WriteErr
	}
	s.Calls = append(s.Calls, granted)
	if !granted {
		s.At = nil
		return nil
	}
	now := s.clock.Now()
	s.At = &now
	return nil
}
