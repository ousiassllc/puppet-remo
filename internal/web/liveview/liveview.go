// Package liveview はライブ操作（#313）の画面のうち、ホスト GUI とリモートの Web UI が共有する写し（service の値 → view）と
// 失敗の文言。ハンドラ（handler/gui・handler/remote）は互いを import できないため、ここに置く。
package liveview

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/view"
)

// HostOnlyNote はリモートの画面に出す、声が使えない理由（FR-LV08）。
const HostOnlyNote = "この画面では声は使えません。声での指示はホストの PC の画面だけで使えます（tailnet 経由の http の画面は、ブラウザがマイクの使用を許可しないため）。文字で指示してください。"

// statusTexts はタスクの状態の表示（FR-G03）。タスクの一覧・詳細（handler/gui）とライブ操作の状態で同じ文言を使う。
var statusTexts = map[domain.TaskStatus]struct {
	label string
	tone  view.BadgeTone
}{
	domain.TaskPendingApproval: {"承認待ち", view.ToneWarn},
	domain.TaskRunning:         {"実行中", view.ToneOK},
	domain.TaskCompleted:       {"完了", view.ToneOK},
	domain.TaskFailed:          {"失敗", view.ToneDanger},
	domain.TaskCancelled:       {"中断", view.ToneNeutral},
	domain.TaskLimitReached:    {"上限に到達", view.ToneWarn},
	domain.TaskAborted:         {"異常終了", view.ToneWarn},
	domain.TaskDenied:          {"承認が拒否された", view.ToneWarn},
}

// StatusText は状態の表示。未知の状態はコードをそのまま出す。
func StatusText(s domain.TaskStatus) (string, view.BadgeTone) {
	if t, ok := statusTexts[s]; ok {
		return t.label, t.tone
	}
	return string(s), view.ToneNeutral
}

// errorTexts は失敗の理由（agent_tasks.error_code。docs/architecture/er.md）の説明。未知のコードはコードだけを出す。
var errorTexts = map[string]string{
	"input_blocked":       "入力がブロックされた（管理者権限のウィンドウ・Nefos Remote 自身のウィンドウなど）",
	"judge_denied":        "ルール（Judge）が操作を拒否した",
	"approval_denied":     "ホストが承認を拒否した（または時間切れ）",
	"safety_check_denied": "OpenAI の安全チェックをホストが拒否した（または時間切れ）",
	"unsupported_action":  "未対応のアクションが返された",
	"openai_error":        "OpenAI との通信またはモデルの応答でエラーが起きた",
}

// ErrorText は失敗の理由の説明（未知のコードは空）。
func ErrorText(code string) string { return errorTexts[code] }

// ModeLabel は方式の表示。
func ModeLabel(m domain.LiveMode) string {
	if m == domain.LiveModeGuide {
		return "教えるだけ（操作しない）"
	}
	return "操作する"
}

// Modes は方式の選択肢。selected が空・未知なら操作する（既定）を選ぶ。
func Modes(selected domain.LiveMode) []view.LiveModeOption {
	if selected != domain.LiveModeGuide {
		selected = domain.LiveModeAct
	}
	return []view.LiveModeOption{
		{Value: string(domain.LiveModeAct), Label: ModeLabel(domain.LiveModeAct), Hint: "指示に合わせて、クリック・入力・スクロールまで進めます。", Checked: selected == domain.LiveModeAct},
		{Value: string(domain.LiveModeGuide), Label: ModeLabel(domain.LiveModeGuide), Hint: "画面に印を出して、どこを押せばよいかを教えます。入力はしません。", Checked: selected == domain.LiveModeGuide},
	}
}

// ParseMode はフォームの mode を読む。空は操作する（既定）、定義外は ok = false。
func ParseMode(raw string) (domain.LiveMode, bool) {
	if raw == "" {
		return domain.LiveModeAct, true
	}
	m := domain.LiveMode(raw)
	return m, m.Valid()
}

// Panel は snapshot（has が false なら無し）から状態の表示を作る。
func Panel(s service.LiveSnapshot, has bool) view.LivePanel {
	if !has {
		return withRev(view.LivePanel{})
	}
	label, tone := StatusText(s.Status)
	p := view.LivePanel{
		Has: true, Active: s.Active, StatusCode: string(s.Status), StatusLabel: label, Tone: tone,
		ModeLabel: ModeLabel(s.Mode), Steps: strconv.Itoa(s.StepCount), Marks: s.Marks, Heard: s.Heard,
		Result: s.Result, ErrorCode: s.ErrorCode, ErrorLabel: ErrorText(s.ErrorCode),
	}
	return withRev(p)
}

func withRev(p view.LivePanel) view.LivePanel {
	sum := sha256.Sum256(fmt.Appendf(nil, "%+v", p))
	p.Rev = hex.EncodeToString(sum[:8])
	return p
}

// Controls は入力欄・停止ボタンの表示。実行中のタスクがあるときだけ Active。
func Controls(s service.LiveSnapshot, has bool) view.LiveControls {
	if !has || !s.Active {
		return view.LiveControls{}
	}
	return view.LiveControls{Active: true, TaskID: s.TaskID, Rev: s.TaskID}
}

// Failure は開始・追加・停止の失敗の HTTP 応答の内容。Message は利用者向けの固定文で、内部のエラー文は出さない。
type Failure struct {
	Status  int
	Code    string
	Reason  string // detail.reason（agent_disabled の理由など。無ければ空）
	Message string
}

// Fail は err を応答の内容にする。ステータスは domain.Code の対応表に従う。
func Fail(err error) Failure {
	code := domain.CodeOf(err)
	f := Failure{Status: code.HTTPStatus(), Code: string(code), Message: failureMessages[code]}
	if f.Message == "" {
		f.Status, f.Code, f.Message = http.StatusInternalServerError, string(domain.CodeInternal), "内部エラーが発生しました。"
	}
	f.Reason = Reason(err)
	return f
}

// failureMessages はコードごとの利用者向けの文（API 仕様 §2 のコードのうち、ライブ操作で起きるもの）。
var failureMessages = map[domain.Code]string{
	domain.CodeAgentDisabled:      "エージェントを使える状態ではありません。ホストの PC の「エージェント」画面で、有効化・同意・接続方式を確認してください（この端末のエージェントの利用が許可されていない場合もあります）。",
	domain.CodeLeaseHeldByOther:   "ほかのセッションが操作権を保持しているため、始められません。終わるまで待つか、ホストの PC で操作権を外してください。",
	domain.CodeLeaseRequired:      "操作権を取得できませんでした。",
	domain.CodeApprovalDenied:     "ホストが操作権の取得を拒否しました。",
	domain.CodeApprovalTimeout:    "ホストから時間内に応答がなく、操作権を取得できませんでした。",
	domain.CodeKillSwitchActive:   "キルスイッチが発動中です。",
	domain.CodeTaskNotFound:       "実行中のタスクが見つかりません。すでに終わっています。",
	domain.CodeInvalidArgument:    "入力内容を確認してください（指示は 1〜" + strconv.Itoa(service.MaxLiveTextRunes) + " 文字）。",
	domain.CodeConflict:           "現在の状態と合わないため実行できませんでした。",
	domain.CodeAuditUnavailable:   "監査ログに書き込めないため、実行しませんでした。時間をおいてやり直してください。",
	domain.CodeDesktopUnavailable: "ホストの画面を操作できません（ロック画面など）。",
}

// Reason は err の detail.reason（無ければ空）。
func Reason(err error) string {
	var de *domain.Error
	if errors.As(err, &de) {
		r, _ := de.Detail["reason"].(string)
		return r
	}
	return ""
}
