package main

import (
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/handler/gui/guitest"
)

// このファイルはライブ操作（#313）の画面（/live）の見た目の確認用の架空の状態（-live）。指示・聞こえた言葉はすべて架空。
// 声のカードは偽の LiveVoice に載る: マイクのボタンを押すと（ブラウザのマイクは本物。Playwright なら
// --use-fake-device-for-media-stream --use-fake-ui-for-media-stream で偽のマイクにする）、偽のサーバーが Snap の文字を返す。

// ライブ操作の状態（-live）。
const (
	liveIdle       = "idle"                  // 実行中のタスクなし・声を使える（同意済み・キー登録済み）
	liveRunning    = "running"               // 「操作する」のタスクが実行中（届けた指示 3 つ・画面の印 2 個）。声は途中の文字つき（話している）
	liveGuide      = "guide"                 // 「教えるだけ」のタスクが実行中（画面の印 3 個）
	liveEnded      = "ended"                 // タスクが完了している（最終回答つき）
	liveFailed     = "failed"                // タスクが承認の拒否で終わっている
	liveNoConsent  = "voice_consent_missing" // 声の同意がまだ
	liveNoKey      = "voice_key_missing"     // OpenAI の API キーが未登録（声を使えない理由とエージェント設定への案内）
	liveKillSwitch = "voice_kill_switch"     // キルスイッチ中（声を使えない理由）

	liveStatesHelp = "idle / running / guide / ended / failed / voice_consent_missing / voice_key_missing / voice_kill_switch"

	demoLiveTaskID = "01JDEMOLIVE0000000000TASK1"
)

var liveStates = []string{liveIdle, liveRunning, liveGuide, liveEnded, liveFailed, liveNoConsent, liveNoKey, liveKillSwitch}

// seedLive は -live の状態を入れる。
func seedLive(f *guitest.Fakes, state string) {
	consent := f.Clock.Now().Add(-48 * time.Hour)
	f.LiveVoiceSettings.At = &consent
	f.LiveVoice.Snap = service.VoiceSnapshot{Seq: 1, State: service.VoiceListening}

	task := service.LiveSnapshot{TaskID: demoLiveTaskID, Mode: domain.LiveModeAct, Status: domain.TaskRunning, Active: true}
	heard := []string{"メモ帳を開いて、会議は 15 時からと書いて", "書いたら保存はしないで、そのままにして", "もう少し大きい文字にして"}
	switch state {
	case liveRunning:
		task.StepCount, task.Marks, task.Heard = 3, 2, heard
		f.Live.Snapshot, f.Live.Has = task, true
		f.LiveVoice.Snap = service.VoiceSnapshot{Seq: 4, State: service.VoiceSpeaking, Partial: "文字の色を赤に変え", Heard: heard, TaskID: demoLiveTaskID}
	case liveGuide:
		task.Mode, task.StepCount, task.Marks = domain.LiveModeGuide, 2, 3
		task.Heard = []string{"印刷するにはどこを押せばいい？"}
		f.Live.Snapshot, f.Live.Has = task, true
	case liveEnded:
		task.Status, task.Active, task.StepCount = domain.TaskCompleted, false, 6
		task.Heard = []string{"電卓で 12 かける 34 を計算して"}
		task.Result = "電卓で 12 × 34 を計算し、結果は 408 でした。"
		f.Live.Snapshot, f.Live.Has = task, true
	case liveFailed:
		task.Status, task.Active, task.StepCount, task.ErrorCode = domain.TaskDenied, false, 2, "approval_denied"
		task.Heard = []string{"この請求書の支払いを済ませて"}
		f.Live.Snapshot, f.Live.Has = task, true
	case liveNoConsent:
		f.LiveVoiceSettings.At = nil
		f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonConsentMissing}
	case liveNoKey:
		f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonKeyMissing, ConsentAt: &consent}
	case liveKillSwitch:
		f.LiveVoice.StatusV = service.VoiceStatus{Reason: service.VoiceReasonKillSwitch, ConsentAt: &consent}
	}
}
