// Package openai は OpenAI Responses API の `computer` ツールを 1 ステップずつ呼ぶ薄い層（docs/components/overview.md §4.3）。
//
// service/agent は Model だけに依存し、テストでは Model を差し替える（NFR-O06）。
// 会話は持たない: Responses API は常に store: false で呼び、previous_response_id は使わず、
// 呼び出しごとに History（指示・これまでの出力アイテム・computer_call_output）を送り直す（FR-G24）。
package openai

import (
	"context"
	"encoding/json"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// Model は service/agent が使うモデルのインターフェース。テストではモックする（NFR-O06）。
type Model interface {
	// Step は 1 ステップ（Responses API 呼び出し 1 回）。Config.Timeout（既定 60 秒）でタイムアウトし（NFR-S16）、再試行しない。
	// 常に store: false。previous_response_id は使わない（FR-G24）。
	//
	// 失敗は次の 3 通りで、API キーはどのエラーにも含まれない:
	//   - 未知・写像できないアクションは errors.Is(err, domain.ErrUnsupportedAction)（agent は unsupported_action にする）。
	//   - HTTP の失敗（401 / 429 / 5xx など）は errors.As で *APIError を取り出せる。401 は errors.Is(err, ErrUnauthorized) でも一致する
	//     （agent は 401 を GUI へ通知し、エージェントを無効に戻す。NFR-S16）。
	//   - それ以外（タイムアウト・通信エラー・キーの取得失敗・不正な応答）は通常のエラー（agent は openai_error にする）。
	Step(ctx context.Context, in StepInput) (StepOutput, error)
}

// StepInput は Step への入力。
type StepInput struct {
	Model   string   // 例: gpt-6.1-sol（設定 agent.model。FR-G04）。空は不可
	History *History // 呼び出し側（run）が所有し、Step は読むだけ
	// Instructions は関数ツールの経路（ChatGPT のプラン・Codex）の指示（FR-G26 の instructions / Codex の baseInstructions）。
	// computer ツールの経路は使わない（指示は History の最初のユーザーメッセージにある）。
	Instructions string
	// Live はライブ操作（#313）の方式。空は通常のタスク。空でなければ、関数ツールの経路は LiveTools(Live) の関数を渡し、
	// API キーの経路は computer ツールに加えて平らな関数 annotate（act は confirm_with_owner も）を渡す。
	Live domain.LiveMode
}

// StepOutput は 1 回の応答。
type StepOutput struct {
	ResponseID string // 診断用（監査・ログ）。継続には使わない
	// Items は出力アイテム（原文のまま）。呼び出し側は History.AddOutput へ追記して次回に返す。
	Items []OutputItem
	// Actions は computer_call の actions[] を、順序を保って domain.Op へ写したもの。
	// 座標は縮小スクリーンショットの座標（FR-G06）で、Monitor は domain.MonitorPrimary。
	// screenshot アクションは含めない（ループは各ステップの後に必ず新しい画面を返す）。
	Actions []domain.Op
	// CallID は computer_call の call_id。空でないことと computer_call が返ったことは同値。CallID も Calls も空なら最終回答（FinalText）。
	CallID       string
	SafetyChecks []SafetyCheck // pending_safety_checks（FR-G08）
	// Calls は関数ツールの経路（FR-G27）の、応答の function_call（namespace desktop）を出力の順に並べたもの。
	// computer ツールの経路では、ライブ操作（StepInput.Live）の annotate・confirm_with_owner の function_call だけが入る（computer_call と同じ応答に
	// 並びうる。通常のタスクでは常に空）。関数ツールの経路では、空なら最終回答（FinalText）。
	Calls     []ToolCall
	FinalText string // computer_call / function_call が返らなかったときの最終回答
	Usage     Usage  // input / output トークン
}

// ToolCall は関数ツールの呼び出し 1 件（FR-G27）。引数は ParseDesktopCall で検査済み。
type ToolCall struct {
	CallID string
	Name   string    // desktop の関数名（left_click など）。監査・ログ用
	Op     domain.Op // 実行する操作。screenshot は nil（実行時に新しい画面を撮るだけ）。annotate・confirm_with_owner は domain.Annotate・domain.Confirm（Control.Do を通らない）
}

// TaskCloser は、タスクごとにサーバー側の状態を持つ Model（Codex の app-server のスレッド）が実装する任意のインターフェース。
// ループはタスクの終了（成功・失敗・中断のどれでも）で 1 回だけ CloseTask を呼び、h に結び付いた状態を片付けさせる。
type TaskCloser interface {
	CloseTask(h *History)
}

// OutputItem は応答の出力アイテム 1 つ。変更せず、そのまま次の呼び出しへ返す（FR-G24）。
type OutputItem struct{ Raw json.RawMessage }

// SafetyCheck は API の安全チェック 1 件（FR-G08）。pending_safety_checks で届き、
// 所有者が許可したものを acknowledged_safety_checks としてそのまま返す。
type SafetyCheck struct {
	ID      string
	Code    string
	Message string
}

// Usage は 1 回の応答のトークン数（FR-G09。タスクに加算して記録する）。
type Usage struct {
	InputTokens  int64
	OutputTokens int64
}
