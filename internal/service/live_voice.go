package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/openai"
	"github.com/ousiassllc/puppet-remo/internal/platform"
	"github.com/ousiassllc/puppet-remo/internal/repository"
)

// このファイルはライブ操作の声の入力（LiveVoice・LiveVoiceSettings の実装。FR-LV08〜LV11）。
// ホスト GUI のページが送る音声（16bit PCM・24kHz・モノラル）を OpenAI の Realtime API（文字起こし）へ中継し、話しながら増える文字から
// タスクを始め（最初のまとまった文字が出た時点。FR-LV09）、確定した発話を Steer で足す。タスクはホスト所有（HostActor）で動く。
// 音声・文字起こしの本文は、ログ・監査・エラーのどこにも出さない（件数とコードだけ。NFR-S14・FR-AU03）。

// 監査のイベント名（kind = live。docs/architecture/er.md「イベントのカタログ」）。detail に音声・文字起こしは入れない。
const (
	liveVoiceStartAuditEvent   = "live.voice_start"   // 音声の入力の開始（detail.mode）
	liveVoiceStopAuditEvent    = "live.voice_stop"    // 音声の入力の終了（detail.mode・reason）
	liveVoiceConsentAuditEvent = "live.voice_consent" // 音声を OpenAI に送ることへの同意・取り消し（detail.granted）

	auditKindLive = "live"

	// AuditSubjectLiveVoice は音声の同意の保存を監査に書けなかった audit_unavailable の対象（DetailAuditSubject）。
	AuditSubjectLiveVoice = "live_voice"
)

// 音声のセッションの失敗の理由コード（VoiceSnapshot.Error。ほかに kill_switch・voice_consent_missing は VoiceReason* と同じ値）。
// 開始に失敗したときは domain.ErrAgentDisabled の detail.reason にも使う。
const (
	VoiceErrorAgentDisabled = "agent_disabled"        // エージェントが使えない（無効・同意なし・接続方式が使えない）
	VoiceErrorOpenAI        = "openai_error"          // OpenAI との接続の失敗・切断・エラー通知
	VoiceErrorUnauthorized  = "openai_unauthorized"   // OpenAI が API キーを拒否した（401。エージェントは無効にしない）
	VoiceErrorIdle          = "idle_timeout"          // 音声が一定時間届かないので閉じた
	voiceCloseDisconnected  = "disconnected"          // 監査 live.voice_stop の reason の値（ほかはエラーコードと同じ）
	voiceCloseStop          = "stop"                  //
	voiceCloseShutdown      = "shutdown"              //
	voiceCloseConsentRevoke = "voice_consent_revoked" //
)

// 音声の入力の定数。
const (
	// VoiceMaxHeard は VoiceSnapshot.Heard の件数の上限。
	VoiceMaxHeard = 20
	// MaxVoiceAppendBytes は Append 1 回の音声の上限。
	MaxVoiceAppendBytes = openai.MaxRealtimeAppendBytes
	// VoiceIdleTimeout は Append が届かなくなってからセッションを閉じるまでの時間。
	VoiceIdleTimeout = 5 * time.Minute
	// VoiceClosedRetention は閉じたセッションの最後の様子を Poll で返し続ける時間（次の Start でも捨てる）。
	VoiceClosedRetention = 60 * time.Second
	// voiceRecheckInterval は開いているセッションの利用条件（エージェントの有効・同意・キー）を Append が確かめ直す間隔。
	voiceRecheckInterval = time.Second

	// voicePartialStartRunes は、話している途中の文字がこの文字数に達したらタスクを始める。
	voicePartialStartRunes = 6
	maxVoicePartialRunes   = 2000
	maxVoiceHeardRunes     = 200
	maxVoiceItems          = 32

	// モデルに届く文の前置き（モデルへの指示なので英語。ライブ操作のシステムプロンプトがこの形を説明する）。
	voicePartialPrefix  = "(voice, may be cut off) "
	voiceCompletePrefix = "The owner's complete utterance: "
)

// VoiceStream は開いた文字起こしのセッション 1 本（*openai.RealtimeSession が満たす）。
// Close は Events を閉じること（読み手がいなくても戻る）。Append は同時に呼ばれてもよい。
type VoiceStream interface {
	Append(pcm16 []byte) error
	Events() <-chan openai.RealtimeEvent
	Close()
}

// Transcriber は文字起こしのセッションを開く窓口。ctx はセッションの寿命（取り消すとセッションは閉じる）。
type Transcriber interface {
	Open(ctx context.Context) (VoiceStream, error)
}

type realtimeTranscriber struct{ rt *openai.Realtime }

func (t realtimeTranscriber) Open(ctx context.Context) (VoiceStream, error) {
	s, err := t.rt.Open(ctx)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// NewRealtimeTranscriber は本物の OpenAI Realtime の Transcriber を返す。キーは SecretStore の SecretOpenAI を Open のたびに読む
// （保持しない。NFR-S14）。baseURL は接続先の差し替え口（テスト・デモ専用。空なら OpenAI の本番）。app は openai を import できないので、設定は文字列で受ける。
// 組み立てるだけで、通信も goroutine も起動しない。
func NewRealtimeTranscriber(secrets platform.SecretStore, baseURL string) Transcriber {
	return realtimeTranscriber{rt: openai.NewRealtime(secretReader(secrets, platform.SecretOpenAI), openai.RealtimeConfig{BaseURL: baseURL})}
}

// LiveVoiceConfig は NewLiveVoiceService の設定。Bus・Audit・AfterFunc・Logger 以外は必須。
type LiveVoiceConfig struct {
	// Settings はエージェントの有効・同意と OpenAI キーの登録の読み出し（音声の利用条件はエージェントと同じ上に、音声の同意が要る）。
	Settings AgentConfigReader
	// Store は音声の同意（SettingLiveVoiceConsentAt）の保存先。
	Store repository.Settings
	Kill  KillSwitchState
	// Agent はライブ操作の窓口（AgentService）。タスクはホスト所有（HostActor）で始める。
	Agent       LiveAgent
	Transcriber Transcriber
	// Audit は監査の記録先。nil なら記録しない。同意の変更は RecordSync で書き、書けなければ変更を戻す（fail-closed。#182）。
	// 開始・終了は Record（非同期）。
	Audit SyncAuditRecorder
	Clock domain.Clock
	IDs   domain.IDGen
	// Bus は OpenAI の失敗の通知（トースト）と、キルスイッチの発動を知る先。nil なら使わない。
	Bus    *Bus
	Logger *slog.Logger // nil なら slog.Default()
	// AfterFunc は無音（Append が届かない）の監視のタイマー。nil なら time.AfterFunc。
	AfterFunc AfterFunc
}

// LiveVoiceService は LiveVoice と LiveVoiceSettings の実装。音声のセッションは同時に 1 つだけ。
type LiveVoiceService struct {
	cfg LiveVoiceConfig
	log *slog.Logger

	ctx    context.Context // サービスの寿命（Close で取り消す）
	cancel context.CancelFunc
	wg     sync.WaitGroup // セッションごとの受信の goroutine とキルスイッチの監視

	consentMu sync.Mutex // 同意の読んで書いて監査する手順の直列化

	mu       sync.Mutex
	sessions map[string]*voiceSession // 開いている 1 つと、閉じて保持中のもの
	opening  bool                     // Start が接続中
	closed   bool
}

var (
	_ LiveVoice         = (*LiveVoiceService)(nil)
	_ LiveVoiceSettings = (*LiveVoiceService)(nil)
)

// voiceSession は音声のセッション 1 つ。snap・lastAppend・lastCheck・closedAt・stopIdle は s.mu で守る。
// それ以外（items・decided・startedItem・taskID）は受信の goroutine（run）だけが触る。
type voiceSession struct {
	id     string
	mode   domain.LiveMode
	stream VoiceStream
	cancel context.CancelFunc

	snap       VoiceSnapshot
	lastAppend time.Time
	lastCheck  time.Time // 利用条件を最後に確かめた時刻
	closedAt   time.Time
	stopIdle   func() bool

	items       map[string]string // item_id → 話している途中の文字（delta の累積）
	decided     map[string]bool   // 開始の判断が済んだ item_id
	startedItem string            // 最初の文字からタスクを始めた item_id
	taskID      string
}

// NewLiveVoiceService は LiveVoiceService を作る。キルスイッチの監視（Bus があるとき）の goroutine を起動する。
func NewLiveVoiceService(cfg LiveVoiceConfig) (*LiveVoiceService, error) {
	if cfg.Settings == nil || cfg.Store == nil || cfg.Kill == nil || cfg.Agent == nil || cfg.Transcriber == nil || cfg.Clock == nil || cfg.IDs == nil {
		return nil, errors.New("service: live voice requires Settings, Store, Kill, Agent, Transcriber, Clock and IDs")
	}
	if cfg.AfterFunc == nil {
		cfg.AfterFunc = timeAfterFunc
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &LiveVoiceService{cfg: cfg, log: log, ctx: ctx, cancel: cancel, sessions: map[string]*voiceSession{}}
	if cfg.Bus != nil {
		events, unsub := cfg.Bus.Subscribe(TopicKillSwitch)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer unsub()
			for {
				select {
				case <-events:
					if cfg.Kill.Active() {
						s.closeAll(VoiceReasonKillSwitch, VoiceReasonKillSwitch)
					}
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	return s, nil
}

// ---- 同意 ----

// VoiceConsent は音声の同意の日時。未同意なら nil。
func (s *LiveVoiceService) VoiceConsent(ctx context.Context) (*time.Time, error) {
	r := &settingReader{ctx: ctx, set: s.cfg.Store, log: s.log}
	at := readConsentAt(r, SettingLiveVoiceConsentAt)
	if r.err != nil {
		return nil, r.err
	}
	return at, nil
}

// SetVoiceConsent は音声を OpenAI に送ることへの同意を記録し（granted）、または取り消す。変化があったときだけ監査 live.voice_consent
// （detail.granted）を同期で書く（書けなければ変更を戻す）。取り消すと、開いている音声のセッションを閉じる。
func (s *LiveVoiceService) SetVoiceConsent(ctx context.Context, granted bool) error {
	s.consentMu.Lock()
	defer s.consentMu.Unlock()
	cur, err := s.VoiceConsent(ctx)
	if err != nil {
		return err
	}
	if granted == (cur != nil) {
		return nil
	}
	var undo undoLog
	if granted {
		raw := fmt.Appendf(nil, "%d", s.cfg.Clock.Now().UnixMilli())
		err = setSetting(ctx, s.cfg.Store, &undo, SettingLiveVoiceConsentAt, raw)
	} else {
		err = s.deleteConsent(ctx, &undo)
	}
	if err != nil {
		return fmt.Errorf("save setting %s: %w", SettingLiveVoiceConsentAt, err)
	}
	if err := commitAudited(ctx, s.log, s.cfg.Audit, AuditSubjectLiveVoice, undo, s.entry(liveVoiceConsentAuditEvent, map[string]any{"granted": granted})); err != nil {
		return err
	}
	if !granted {
		s.closeAll(voiceCloseConsentRevoke, VoiceReasonConsentMissing)
	}
	return nil
}

// deleteConsent は同意の行を消し、戻す手順を undo に積む。
func (s *LiveVoiceService) deleteConsent(ctx context.Context, undo *undoLog) error {
	prev, had, err := s.cfg.Store.Get(ctx, SettingLiveVoiceConsentAt)
	if err != nil {
		return err
	}
	if err := s.cfg.Store.Delete(ctx, SettingLiveVoiceConsentAt); err != nil {
		return err
	}
	if had {
		undo.add(func(ctx context.Context) error { return s.cfg.Store.Set(ctx, SettingLiveVoiceConsentAt, prev) })
	}
	return nil
}

// ---- 利用条件 ----

// Status は音声の入力を始められるかを返す。理由の優先順は kill_switch・agent_disabled・voice_consent_missing・openai_key_missing・
// voice_session_in_use。agent_disabled はエージェントの有効と同意だけを見る（接続方式が使えるかは、タスクを始める AgentService.StartLive が
// 見て、使えなければセッションの Error が agent_disabled になる）。
func (s *LiveVoiceService) Status(ctx context.Context) (VoiceStatus, error) {
	st, err := s.requirements(ctx)
	if err != nil || !st.Available {
		return st, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	if s.opening || s.openSessionLocked() != nil {
		st.Available, st.Reason = false, VoiceReasonSessionInUse
	}
	return st, nil
}

// requirements は同時に 1 つの制限を除く、音声を使う条件を検査する。
func (s *LiveVoiceService) requirements(ctx context.Context) (VoiceStatus, error) {
	consent, err := s.VoiceConsent(ctx)
	if err != nil {
		return VoiceStatus{}, err
	}
	st := VoiceStatus{ConsentAt: consent}
	if s.cfg.Kill.Active() {
		st.Reason = VoiceReasonKillSwitch
		return st, nil
	}
	agent, err := s.cfg.Settings.Config(ctx)
	if err != nil {
		return VoiceStatus{}, err
	}
	if !agent.Enabled || agent.ConsentAt == nil {
		st.Reason = VoiceReasonAgentDisabled
		return st, nil
	}
	if consent == nil {
		st.Reason = VoiceReasonConsentMissing
		return st, nil
	}
	registered, err := s.cfg.Settings.OpenAIKeyRegistered(ctx)
	if err != nil {
		return VoiceStatus{}, fmt.Errorf("check the OpenAI API key: %w", err)
	}
	if !registered {
		st.Reason = VoiceReasonKeyMissing
		return st, nil
	}
	st.Available = true
	return st, nil
}

func voiceUnavailable(reason string) error {
	return domain.ErrAgentDisabled.WithMsg("voice input is not available").WithDetail("reason", reason)
}

// ---- セッション ----

// Start は音声の入力セッションを始める。使えないときは domain.ErrAgentDisabled（detail.reason に VoiceReason*。OpenAI に
// 接続できなかったときは VoiceErrorUnauthorized・VoiceErrorOpenAI）。
func (s *LiveVoiceService) Start(ctx context.Context, mode domain.LiveMode) (string, error) {
	if !mode.Valid() {
		return "", domain.ErrInvalidArgument.WithMsg("mode must be act or guide")
	}
	st, err := s.requirements(ctx)
	if err != nil {
		return "", err
	}
	if !st.Available {
		return "", voiceUnavailable(st.Reason)
	}

	s.mu.Lock()
	s.pruneLocked()
	switch {
	case s.closed:
		s.mu.Unlock()
		return "", voiceUnavailable(VoiceErrorAgentDisabled)
	case s.opening || s.openSessionLocked() != nil:
		s.mu.Unlock()
		return "", voiceUnavailable(VoiceReasonSessionInUse)
	}
	s.opening = true
	// 閉じたセッションは、新しい Start で捨てる。
	clear(s.sessions)
	s.mu.Unlock()

	// セッションの寿命はこの呼び出し（HTTP リクエスト）より長い。接続の間だけ、呼び出しの取り消しに従う。
	sctx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	stream, err := s.cfg.Transcriber.Open(sctx)
	stop()

	s.mu.Lock()
	s.opening = false
	if err == nil && (sctx.Err() != nil || s.closed) {
		err = context.Canceled
		if sctx.Err() == nil {
			err = errors.New("voice service closed")
		}
		s.mu.Unlock()
		stream.Close()
		cancel()
		return "", err
	}
	if err != nil {
		s.mu.Unlock()
		cancel()
		return "", s.openFailure(err)
	}
	now := s.cfg.Clock.Now()
	sess := &voiceSession{
		id: s.cfg.IDs.NewID(), mode: mode, stream: stream, cancel: cancel,
		snap:       VoiceSnapshot{Seq: 1, State: VoiceListening},
		lastAppend: now, lastCheck: now,
		items: map[string]string{}, decided: map[string]bool{},
	}
	// 開始の行は、セッションを公開する（閉じる側が停止の行を書けるようになる）前に積む。停止の行が先になることはない。
	s.record(liveVoiceStartAuditEvent, map[string]any{"mode": string(mode)})
	s.sessions[sess.id] = sess
	sess.stopIdle = s.cfg.AfterFunc(VoiceIdleTimeout, func() { s.onIdle(sess) })
	s.wg.Add(1)
	s.mu.Unlock()

	go s.run(sess)
	return sess.id, nil
}

// openFailure は接続の失敗（キーや本文を含まない）を、画面に出す理由つきのエラーにする。
func (s *LiveVoiceService) openFailure(err error) error {
	reason := VoiceErrorOpenAI
	if errors.Is(err, openai.ErrUnauthorized) {
		reason = VoiceErrorUnauthorized
	}
	s.log.Warn("voice: could not open the transcription session", "reason", reason, "err", err)
	return domain.ErrAgentDisabled.WithMsg("could not connect to the OpenAI realtime transcription").WithDetail("reason", reason)
}

// Append は音声を足す。1 MiB を超えるときは domain.ErrInvalidArgument、閉じた・知らないセッションは ErrNotFound（GUI は 404）。
// キルスイッチ中はセッションを閉じて domain.ErrKillSwitchActive。開いている間も、エージェントの無効・同意の取り消し・キーの削除を
// voiceRecheckInterval に 1 回確かめ、使えなくなっていたらセッションを閉じて ErrNotFound を返す（ブラウザーが送るのをやめる）。
func (s *LiveVoiceService) Append(ctx context.Context, id string, pcm16 []byte) error {
	if len(pcm16) > MaxVoiceAppendBytes {
		return domain.ErrInvalidArgument.WithMsg("audio chunk exceeds 1 MiB")
	}
	s.mu.Lock()
	sess := s.sessions[id]
	switch {
	case sess == nil || sess.snap.State == VoiceClosed:
		s.mu.Unlock()
		return errNotFound("voice session")
	case s.cfg.Kill.Active():
		s.mu.Unlock()
		s.closeSession(sess, VoiceReasonKillSwitch, VoiceReasonKillSwitch)
		return domain.ErrKillSwitchActive
	}
	now := s.cfg.Clock.Now()
	sess.lastAppend = now
	recheck := now.Sub(sess.lastCheck) >= voiceRecheckInterval
	if recheck {
		sess.lastCheck = now
	}
	s.mu.Unlock()

	if recheck {
		if err := s.recheck(ctx, sess); err != nil {
			return err
		}
	}
	if err := sess.stream.Append(pcm16); err != nil {
		if errors.Is(err, openai.ErrRealtimeClosed) {
			return errNotFound("voice session")
		}
		s.log.Warn("voice: append failed", "err", err)
		return errors.New("voice: could not send the audio")
	}
	return nil
}

// recheck は開いているセッションの利用条件を確かめ直し、使えなくなっていればセッションを閉じる。キルスイッチは
// domain.ErrKillSwitchActive、それ以外は ErrNotFound を返す。条件を読めなかった（設定の読み出しの失敗）ときは閉じず、次の機会に確かめる。
func (s *LiveVoiceService) recheck(ctx context.Context, sess *voiceSession) error {
	st, err := s.requirements(ctx)
	if err != nil {
		s.log.Warn("voice: could not recheck the requirements", "err", err)
		return nil
	}
	if st.Available {
		return nil
	}
	s.closeSession(sess, st.Reason, st.Reason)
	if st.Reason == VoiceReasonKillSwitch {
		return domain.ErrKillSwitchActive
	}
	return errNotFound("voice session")
}

// Poll はセッションの今の様子を返す。閉じたセッションも VoiceClosedRetention の間は最後の様子を返す（保持期間を過ぎた・知らないセッションは
// ErrNotFound）。キルスイッチ中なら閉じる。
func (s *LiveVoiceService) Poll(_ context.Context, id string) (VoiceSnapshot, error) {
	s.mu.Lock()
	s.pruneLocked()
	sess := s.sessions[id]
	if sess == nil {
		s.mu.Unlock()
		return VoiceSnapshot{}, errNotFound("voice session")
	}
	if sess.snap.State != VoiceClosed && s.cfg.Kill.Active() {
		s.mu.Unlock()
		s.closeSession(sess, VoiceReasonKillSwitch, VoiceReasonKillSwitch)
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	return sess.snapshot(), nil
}

// Stop はセッションを終わらせる（実行中のタスクは止めない）。閉じた・知らないセッションは何もしない。
func (s *LiveVoiceService) Stop(_ context.Context, id string) error {
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess != nil {
		s.closeSession(sess, voiceCloseStop, "")
	}
	return nil
}

// Close はすべてのセッションを閉じ、受信の goroutine の終了を待つ（アプリの終了時）。
func (s *LiveVoiceService) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.closeAll(voiceCloseShutdown, "")
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (sess *voiceSession) snapshot() VoiceSnapshot {
	out := sess.snap
	out.Heard = slices.Clone(sess.snap.Heard)
	return out
}

// openSessionLocked は閉じていないセッション（無ければ nil）。s.mu を持って呼ぶ。
func (s *LiveVoiceService) openSessionLocked() *voiceSession {
	for _, sess := range s.sessions {
		if sess.snap.State != VoiceClosed {
			return sess
		}
	}
	return nil
}

// pruneLocked は保持期間を過ぎた閉じたセッションを捨てる。s.mu を持って呼ぶ。
func (s *LiveVoiceService) pruneLocked() {
	now := s.cfg.Clock.Now()
	for id, sess := range s.sessions {
		if sess.snap.State == VoiceClosed && now.Sub(sess.closedAt) >= VoiceClosedRetention {
			delete(s.sessions, id)
		}
	}
}

// onIdle は無音の監視のタイマーの満了。最後の Append からの経過が足りなければ、残りの時間で張り直す。
func (s *LiveVoiceService) onIdle(sess *voiceSession) {
	s.mu.Lock()
	if sess.snap.State == VoiceClosed {
		s.mu.Unlock()
		return
	}
	if rest := VoiceIdleTimeout - s.cfg.Clock.Now().Sub(sess.lastAppend); rest > 0 {
		sess.stopIdle = s.cfg.AfterFunc(rest, func() { s.onIdle(sess) })
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.closeSession(sess, VoiceErrorIdle, VoiceErrorIdle)
}

// closeAll は開いているセッションをすべて閉じる。
func (s *LiveVoiceService) closeAll(reason, errCode string) {
	s.mu.Lock()
	var open []*voiceSession
	for _, sess := range s.sessions {
		if sess.snap.State != VoiceClosed {
			open = append(open, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range open {
		s.closeSession(sess, reason, errCode)
	}
}

// closeSession はセッションを閉じる（文字起こしの接続を切り、最後の様子を残す）。閉じ済みなら何もしない。
// reason は監査 live.voice_stop の理由、errCode は VoiceSnapshot.Error（空なら変えない）。
func (s *LiveVoiceService) closeSession(sess *voiceSession, reason, errCode string) {
	s.mu.Lock()
	if sess.snap.State == VoiceClosed {
		s.mu.Unlock()
		return
	}
	sess.snap.State = VoiceClosed
	sess.snap.Partial = ""
	if errCode != "" {
		sess.snap.Error = errCode
	}
	sess.snap.Seq++
	sess.closedAt = s.cfg.Clock.Now()
	if sess.stopIdle != nil {
		sess.stopIdle()
	}
	s.mu.Unlock()

	sess.stream.Close()
	sess.cancel()
	s.record(liveVoiceStopAuditEvent, map[string]any{"mode": string(sess.mode), "reason": reason})
	if errCode == VoiceErrorOpenAI || errCode == VoiceErrorUnauthorized {
		s.toast("音声の入力を終了しました。OpenAI との接続に失敗しました（" + errCode + "）。")
	}
}

// ---- 受信（文字起こしのイベント → タスク） ----

// run は sess の文字起こしのイベントを順に処理する。接続が終わる（Events が閉じる）まで続く。
func (s *LiveVoiceService) run(sess *voiceSession) {
	defer s.wg.Done()
	for ev := range sess.stream.Events() {
		s.handle(sess, ev)
	}
	s.closeSession(sess, voiceCloseDisconnected, "") // 取り消し・Close による終わり。エラーで終わったものは handle が閉じ済み
}

func (s *LiveVoiceService) isClosed(sess *voiceSession) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sess.snap.State == VoiceClosed
}

func (s *LiveVoiceService) handle(sess *voiceSession, ev openai.RealtimeEvent) {
	if s.isClosed(sess) {
		return // 閉じたあとに届いた分は捨てる（Events が閉じるまで読み捨てる）
	}
	switch ev.Type {
	case openai.RealtimeSpeechStarted:
		s.update(sess, func(v *VoiceSnapshot) { v.State = VoiceSpeaking })
	case openai.RealtimeSpeechStopped:
		s.update(sess, func(v *VoiceSnapshot) { v.State = VoiceListening })
	case openai.RealtimeDelta:
		s.onDelta(sess, ev)
	case openai.RealtimeCompleted:
		s.onCompleted(sess, ev)
	case openai.RealtimeError:
		code := VoiceErrorOpenAI
		if ev.Code == "invalid_api_key" {
			code = VoiceErrorUnauthorized
		}
		s.log.Warn("voice: the realtime API reported an error", "code", ev.Code)
		s.closeSession(sess, code, code)
	case openai.RealtimeClosed:
		s.closeSession(sess, voiceCloseDisconnected, VoiceErrorOpenAI)
	}
}

// update は snap を f で変えて Seq を進める（閉じたあとは変えない）。
func (s *LiveVoiceService) update(sess *voiceSession, f func(*VoiceSnapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess.snap.State == VoiceClosed {
		return
	}
	f(&sess.snap)
	sess.snap.Seq++
}

// onDelta は話している途中の文字を溜める。タスクがまだ動いておらず、溜めた文字が voicePartialStartRunes に達したら（発話ごとに 1 回）、
// 文が途中でもタスクを始める（FR-LV09）。動いているタスクがあれば何もしない（確定した発話を Steer で足す）。
func (s *LiveVoiceService) onDelta(sess *voiceSession, ev openai.RealtimeEvent) {
	if ev.Text == "" || ev.ItemID == "" {
		return
	}
	if len(sess.items) >= maxVoiceItems {
		clear(sess.items)
		clear(sess.decided)
	}
	partial := domain.TruncateRunes(sess.items[ev.ItemID]+ev.Text, maxVoicePartialRunes)
	sess.items[ev.ItemID] = partial
	s.update(sess, func(v *VoiceSnapshot) { v.Partial = partial })

	// 「止めて」の類の途中（「ストップして」の途中の「ストップ」など）では始めない。判断は済ませず、文字が伸びたら判定し直す
	// （「ストップウォッチを開いて」は伸びた時点で止めて系ではなくなり、始められる）。
	if sess.decided[ev.ItemID] || utf8.RuneCountInString(partial) < voicePartialStartRunes || domain.MaybeStopPhrase(partial) {
		return
	}
	sess.decided[ev.ItemID] = true
	if _, active := s.activeTask(); active {
		return
	}
	task, err := s.cfg.Agent.StartLive(s.ctx, HostActor, LiveStartInput{
		Mode: sess.mode, Prompt: voicePrompt(voicePartialPrefix, partial),
	})
	if err != nil {
		s.actionFailed(sess, err)
		return
	}
	sess.startedItem, sess.taskID = ev.ItemID, task.ID
	s.update(sess, func(v *VoiceSnapshot) { v.TaskID, v.Error = task.ID, "" })
}

// onCompleted は確定した発話を Heard に足し、動いているタスクへ Steer で届ける。タスクが無い（または終わっていた）なら、その発話で
// タスクを始める。最初の文字から始めたタスクにも、その発話の確定した全文を Steer で届ける。
func (s *LiveVoiceService) onCompleted(sess *voiceSession, ev openai.RealtimeEvent) {
	text := strings.TrimSpace(ev.Text)
	delete(sess.items, ev.ItemID)
	delete(sess.decided, ev.ItemID)
	startedHere := sess.startedItem != "" && sess.startedItem == ev.ItemID
	if startedHere {
		sess.startedItem = ""
	}
	if text == "" {
		s.update(sess, func(v *VoiceSnapshot) { v.Partial = "" })
		return
	}
	s.update(sess, func(v *VoiceSnapshot) {
		v.Partial = ""
		v.Heard = append(v.Heard, domain.TruncateRunes(text, maxVoiceHeardRunes))
		if len(v.Heard) > VoiceMaxHeard {
			v.Heard = slices.Clone(v.Heard[len(v.Heard)-VoiceMaxHeard:])
		}
	})

	taskID := ""
	if startedHere {
		taskID = sess.taskID
	} else if id, active := s.activeTask(); active {
		taskID = id
	}
	// 「止めて」の類は、前置きをつけずにそのまま届ける（前置きがあると完全一致の判定（domain.IsStopPhrase）に通らず、止まらない）。
	// 止める対象のタスクが無いときは、「止めて」だけで新しいタスクを始めない。
	stop := domain.IsStopPhrase(text)
	if stop && taskID == "" {
		return
	}
	if taskID != "" {
		steer := voicePrompt(voiceCompletePrefix, text)
		if stop {
			steer = text
		}
		res, err := s.cfg.Agent.Steer(s.ctx, HostActor, taskID, steer)
		switch {
		case err == nil:
			_ = res // SteerStopped（止めて）も、タスクが止まるだけで音声のセッションは続く
			s.update(sess, func(v *VoiceSnapshot) { v.Error = "" })
			return
		case !errors.Is(err, domain.ErrTaskNotFound):
			s.actionFailed(sess, err)
			return
		case stop:
			return // 止める対象のタスクはもう終わっていた
		}
		// タスクはもう終わっていた: この発話で新しく始める。
	}
	task, err := s.cfg.Agent.StartLive(s.ctx, HostActor, LiveStartInput{Mode: sess.mode, Prompt: domain.TruncateRunes(text, MaxLiveTextRunes)})
	if err != nil {
		s.actionFailed(sess, err)
		return
	}
	sess.taskID = task.ID
	s.update(sess, func(v *VoiceSnapshot) { v.TaskID, v.Error = task.ID, "" })
}

// activeTask は今動いているホストのライブ操作のタスク（音声以外の開始を含む。ホストの文字入力のタスクにも声で足せる）。
func (s *LiveVoiceService) activeTask() (id string, active bool) {
	snap, ok := s.cfg.Agent.Live(s.ctx, HostActor)
	if !ok || !snap.Active {
		return "", false
	}
	return snap.TaskID, true
}

// actionFailed はタスクの開始・Steer の失敗を扱う。キルスイッチ・エージェントの無効はセッションを閉じる。それ以外はコードを
// Error に出し、セッションは続ける（次の発話の成功で消える）。本文は出さない。
func (s *LiveVoiceService) actionFailed(sess *voiceSession, err error) {
	switch {
	case errors.Is(err, domain.ErrKillSwitchActive):
		s.closeSession(sess, VoiceReasonKillSwitch, VoiceReasonKillSwitch)
	case errors.Is(err, domain.ErrAgentDisabled):
		s.closeSession(sess, VoiceErrorAgentDisabled, VoiceErrorAgentDisabled)
	default:
		code := string(domain.CodeOf(err))
		s.log.Warn("voice: could not deliver the instruction to the task", "code", code)
		s.update(sess, func(v *VoiceSnapshot) { v.Error = code })
	}
}

// ---- 補助 ----

func (s *LiveVoiceService) entry(event string, detail map[string]any) repository.AuditEntry {
	return repository.AuditEntry{
		TS: s.cfg.Clock.Now(), Kind: auditKindLive, Event: event, ActorType: domain.ActorHost, ClientLabel: hostLabel,
		Result: auditOK, DetailJSON: marshalDetail(detail),
	}
}

func (s *LiveVoiceService) record(event string, detail map[string]any) {
	if s.cfg.Audit != nil {
		s.cfg.Audit.Record(context.WithoutCancel(s.ctx), s.entry(event, detail))
	}
}

func (s *LiveVoiceService) toast(msg string) {
	if s.cfg.Bus != nil {
		s.cfg.Bus.Publish(Event{Topic: TopicToast, Data: Toast{Level: "error", Message: msg}})
	}
}

// voiceDisplayText はモデルに届ける前置き（voicePartialPrefix・voiceCompletePrefix）を外した、画面に出す文。
func voiceDisplayText(s string) string {
	if t, ok := strings.CutPrefix(s, voicePartialPrefix); ok {
		return t
	}
	return strings.TrimPrefix(s, voiceCompletePrefix)
}

// voicePrompt は prefix と text をつなぐ。全体が MaxLiveTextRunes に収まるよう text を切り詰める。
func voicePrompt(prefix, text string) string {
	return prefix + domain.TruncateRunes(text, MaxLiveTextRunes-utf8.RuneCountInString(prefix))
}
