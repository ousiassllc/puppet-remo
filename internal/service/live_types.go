package service

import (
	"context"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// このファイルはライブ操作モード（#313）の service 層の契約（スライス間で共有する型とインターフェース）。実装は
// AgentService の StartLive・Steer・Stop・Live（agent_live*.go）、LiveVoiceService（live_voice*.go）、オーバーレイの印（app の MarkSink）。
// 値・手順は docs/requirements/functional.md FR-LV*、docs/components/overview.md「ライブ操作」のとおり。

// ライブ操作の入口の上限。Prompt・Steer の文は 1〜MaxAgentPromptRunes 文字（run_task と同じ）。
const MaxLiveTextRunes = MaxAgentPromptRunes

// LiveStartInput はライブ操作の開始（FR-LV01）。Mode は domain.LiveModeAct（操作する）か LiveModeGuide（操作せず印だけ。FR-LV05）。
// 上限（ステップ数・実行時間）は設定値（run_task の既定と同じ）。window_id によるスコープはライブ操作では使えない。
type LiveStartInput struct {
	Mode   domain.LiveMode
	Prompt string
}

// SteerResult は Steer の結果。
type SteerResult string

const (
	// SteerDelivered は文をタスクの次の一手の前に届けた（モデルは次の呼び出しで読む。バッチの途中なら残りのアクションを実行せずに打ち切る）。
	SteerDelivered SteerResult = "delivered"
	// SteerStopped は文が「止めて」の類（domain.IsStopPhrase）で、タスクを中断した（次の操作の前に止まる。FR-LV06）。
	SteerStopped SteerResult = "stopped"
)

// LiveSnapshot は実行中（または直近に終わった）ライブ操作の見え方（画面の表示用）。by が見てよいものだけ（クライアントは自分のタスクだけ、
// ホストは全部）。
type LiveSnapshot struct {
	TaskID    string
	Mode      domain.LiveMode
	Status    domain.TaskStatus
	StepCount int
	// Heard はタスクに届けた指示（開始の文と Steer の文。新しい順ではなく届いた順。最大 20 件、各 200 文字まで）。
	Heard []string
	// Marks は画面に出している印の数。
	Marks int
	// Result は完了したときの最終回答（短く）。ErrorCode は失敗・拒否の error_code。
	Result    string
	ErrorCode string
	// Active は pending_approval・running のとき true。
	Active bool
}

// LiveAgent はライブ操作の窓口（AgentService が満たす）。
// by は、ホスト GUI からは HostActor（Kind host。HostOwned のタスクになり、クライアントの agent_enabled・リースの承認は要らない。
// ホスト所有者がその場にいることが根拠）、リモートの Web UI からは Kind web のクライアント（ClientID あり。run_task と同じ条件:
// agent.enabled・同意・接続方式が使える・クライアントの agent_enabled・キルスイッチ中でない）。
// 失敗は Start と同じ（domain.ErrAgentDisabled・ErrKillSwitchActive・ErrLeaseHeldByOther など）。
type LiveAgent interface {
	StartLive(ctx context.Context, by domain.Actor, in LiveStartInput) (domain.Task, error)
	// Steer は実行中のタスクへ文を足す。by が開始した本人（同じ ClientID。ホストはホスト所有のタスクと、全クライアントのタスク）でなければ
	// domain.ErrTaskNotFound。終了済みも ErrTaskNotFound。文が「止めて」の類なら SteerStopped。空・長すぎは domain.ErrInvalidArgument。
	Steer(ctx context.Context, by domain.Actor, taskID, text string) (SteerResult, error)
	// Stop はタスクを中断する（ホストは CancelByHost、クライアントは自分のタスクの Cancel と同じ）。終了済みなら何もしない。
	Stop(ctx context.Context, by domain.Actor, taskID string) error
	// Live は by が見てよい、実行中か直近に終わったライブ操作。無ければ false。
	Live(ctx context.Context, by domain.Actor) (LiveSnapshot, bool)
}

// MarkSink はオーバーレイの印（丸・矢印・短い文字。FR-LV04）の描画先（app の overlayController が満たす）。
// 印の座標は物理座標（仮想デスクトップ。縮小座標からの変換は AgentService が Monitor.ScaledToPhysical で行う）。
// ShowMarks は今の印をすべて置き換える（marks が空なら消す）。ClearMarks は taskID の印を消す（タスクの終了時・キルスイッチ）。
// どちらも描画の失敗でタスクを止めない（実装がログに残す）。
type MarkSink interface {
	ShowMarks(taskID string, marks []domain.ScreenMark)
	ClearMarks(taskID string)
}

// 音声（ホストの画面だけ。FR-LV08〜LV11）。

// 音声を使えない理由（VoiceStatus.Reason。画面に出す）。
const (
	VoiceReasonAgentDisabled    = "agent_disabled"        // エージェントが無効（設定・同意・接続方式）
	VoiceReasonConsentMissing   = "voice_consent_missing" // 音声を OpenAI に送ることへの同意が無い
	VoiceReasonKeyMissing       = "openai_key_missing"    // OpenAI の API キーが未登録（リアルタイム音声は API キーだけで使える）
	VoiceReasonKillSwitch       = "kill_switch"
	VoiceReasonSessionInUse     = "voice_session_in_use" // すでに音声の入力が始まっている
	VoiceReasonNotAvailableHere = "host_only"            // ホストの画面ではない（リモートの画面に出す文。サーバーが描くだけで、LiveVoice は返さない）
)

// SettingLiveVoiceConsentAt は音声を OpenAI に送ることへの同意の日時（ミリ秒。agent.consent_at とは独立。FR-LV10）。
const SettingLiveVoiceConsentAt = "live.voice.consent_at"

// VoiceStatus は音声の入力を始められるか。
type VoiceStatus struct {
	Available bool
	Reason    string // Available が false のときの理由（VoiceReason*）
	ConsentAt *time.Time
}

// VoiceState は音声の入力セッションの状態。
type VoiceState string

const (
	VoiceListening VoiceState = "listening" // 聞いている
	VoiceSpeaking  VoiceState = "speaking"  // 話している（VAD が話し始めを検出した）
	VoiceClosed    VoiceState = "closed"    // 終わった（Stop・キルスイッチ・エラー）
)

// VoiceSnapshot は音声の入力セッションの今の様子（画面のポーリング用）。
type VoiceSnapshot struct {
	Seq     int // 変化するたびに増える
	State   VoiceState
	Partial string   // 話している途中の文字（まだ確定していない）
	Heard   []string // 確定した発話（届いた順。最大 20 件）
	TaskID  string   // この音声から始めたタスクの ID（まだ無ければ空）
	Error   string   // 失敗の理由コード（openai_error・consent など。本文・キーは含まない）
}

// LiveVoice はホスト GUI の声の入力の窓口（LiveVoiceService が満たす）。ホスト GUI のルーターだけが持つ（リモートのルーターには置かない。FR-LV08）。
// 声は OpenAI のリアルタイムの文字起こし（Realtime API）で文字にする。話しながら文字が増え、最初の一手から動き出せる（FR-LV09）:
// 最初のまとまった文字が出た時点で、タスクを（まだ文が途中でも）始め、確定した発話は Steer で足す。
type LiveVoice interface {
	Status(ctx context.Context) (VoiceStatus, error)
	// Start は音声の入力セッションを始める（同時に 1 つ。接続は Realtime への WebSocket 1 本）。mode はこの音声から始めるタスクの方式。
	// 使えないときは domain.ErrAgentDisabled（detail.reason に VoiceReason*）。
	Start(ctx context.Context, mode domain.LiveMode) (id string, err error)
	// Append は 16bit PCM・24kHz・モノラル・リトルエンディアンの音声を足す（1 回 1 MiB まで）。
	Append(ctx context.Context, id string, pcm16 []byte) error
	Poll(ctx context.Context, id string) (VoiceSnapshot, error)
	// Stop はセッションを終わらせる（実行中のタスクは止めない。止めるのは Stop ボタン・キルスイッチ）。
	Stop(ctx context.Context, id string) error
}

// LiveVoiceSettings は音声の同意の記録（ホスト GUI だけ。FR-LV10）。同意は監査 live.voice_consent（granted / revoked。actor host）に残す。
type LiveVoiceSettings interface {
	VoiceConsent(ctx context.Context) (*time.Time, error)
	SetVoiceConsent(ctx context.Context, granted bool) error
}
