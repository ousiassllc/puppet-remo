package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// DefaultTimeout は 1 ステップ（Responses API 呼び出し 1 回）のタイムアウト（NFR-S16）。
const DefaultTimeout = 60 * time.Second

// Config は New の設定。
type Config struct {
	// Timeout は Step 1 回のタイムアウト。0 なら DefaultTimeout（60 秒）。
	Timeout time.Duration
	// Include は Responses API の include（例: "reasoning.encrypted_content"）。既定は空。
	// store: false の継続で何が要るかは実 API でまだ確認していない（docs §12.2）。確認後に既定を決める。
	Include []string

	// 以下はテスト専用の差し替え口で、利用者の設定項目ではない（config・GUI には出さない）。

	// BaseURL は API のベース URL。空なら OpenAI の本番（SDK の既定。環境変数 OPENAI_BASE_URL は読まない）。
	BaseURL string
	// Transport は下位の RoundTripper。nil なら http.DefaultTransport。Authorization を伏せる safeTransport で包まれる。
	Transport http.RoundTripper
}

// New は OpenAI の Model を作る。key は Step のたびに呼ばれる（キーを保持しない。実体は SecretStore の puppet-remo/openai）。
// SDK の自動再試行は無効にし、環境変数（OPENAI_API_KEY など）は読まない。
func New(key func(ctx context.Context) (string, error), cfg Config) Model {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	base := cfg.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	opts := []option.RequestOption{
		option.WithEnvironmentProduction(),
		option.WithHTTPClient(&http.Client{Transport: safeTransport{base: base}}),
		option.WithMaxRetries(0),
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &client{key: key, cfg: cfg, svc: responses.NewResponseService(opts...)}
}

type client struct {
	key func(ctx context.Context) (string, error)
	cfg Config
	svc responses.ResponseService
}

func (c *client) Step(ctx context.Context, in StepInput) (StepOutput, error) {
	if in.Model == "" || in.History == nil {
		return StepOutput{}, errors.New("openai: model and history are required")
	}
	input, err := in.History.input() // 出力の欠けた・重複した call_id は、API へ送る前に拒否する
	if err != nil {
		return StepOutput{}, err
	}
	key, err := c.key(ctx)
	if err != nil {
		return StepOutput{}, fmt.Errorf("openai: read api key: %w", err)
	}
	if key == "" {
		return StepOutput{}, errors.New("openai: api key is empty")
	}

	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	var httpRes *http.Response
	res, err := c.svc.New(ctx, c.params(in, input), option.WithAPIKey(key), option.WithResponseInto(&httpRes))
	if err != nil {
		// SDK のエラー（*apierror.Error）は Request（Authorization ヘッダー）を抱えるので、そのまま返さない。
		if httpRes != nil && httpRes.StatusCode >= http.StatusBadRequest {
			return StepOutput{}, newAPIError(httpRes, key)
		}
		return StepOutput{}, newRequestError(err, key)
	}
	return parseResponse(res, in.Live)
}

// params は要求を組み立てる。store: false 固定、previous_response_id なし（FR-G24）、ツールは GA の computer
// （ライブ操作（#313）では、加えて平らな関数 annotate と、act なら confirm_with_owner）。
func (c *client) params(in StepInput, input responses.ResponseInputParam) responses.ResponseNewParams {
	p := responses.ResponseNewParams{
		Model: in.Model,
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: input},
		Store: param.NewOpt(false),
		Tools: []responses.ToolUnionParam{{OfComputer: &responses.ComputerToolParam{}}},
	}
	if in.Live != "" {
		p.Tools = append(p.Tools, liveFunctionTools(in.Live)...)
	}
	for _, inc := range c.cfg.Include {
		p.Include = append(p.Include, responses.ResponseIncludable(inc))
	}
	return p
}

// liveFunctionTools は API キーの経路のライブ操作で computer ツールに足す平らな関数（annotate、act なら confirm_with_owner）。
// 入力の操作は computer ツールが担うので、LiveTools のうちそれ以外（screenshot・入力の関数）は足さない。
func liveFunctionTools(mode domain.LiveMode) []responses.ToolUnionParam {
	var out []responses.ToolUnionParam
	for _, t := range LiveTools(mode) {
		if !liveFunctionName(t.Name) {
			continue
		}
		fn := responses.ToolParamOfFunction(t.Name, t.Parameters, false)
		fn.OfFunction.Description = param.NewOpt(t.Description)
		out = append(out, fn)
	}
	return out
}

// liveFunctionName は API キーの経路で平らな関数として扱う名前か（annotate・confirm_with_owner）。
func liveFunctionName(name string) bool { return name == AnnotateToolName || name == ConfirmToolName }

// parseResponse は応答を StepOutput へ写す。出力アイテムは原文のまま（OutputItem.Raw）。
// live が空でなければ（ライブ操作）、function_call の annotate・confirm_with_owner（guide は annotate だけ）を Calls に写す。
// それ以外の名前の function_call は domain.ErrUnsupportedAction。live が空の応答の function_call は読まない（関数は渡していない）。
func parseResponse(res *responses.Response, live domain.LiveMode) (StepOutput, error) {
	switch res.Status {
	case responses.ResponseStatusFailed, responses.ResponseStatusCancelled, responses.ResponseStatusIncomplete:
		return StepOutput{}, fmt.Errorf("openai: response %s: %s", res.Status, responseProblem(res))
	}
	out := StepOutput{
		ResponseID: res.ID,
		Usage:      Usage{InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens},
	}
	var call *responses.ResponseComputerToolCall
	for _, item := range res.Output {
		out.Items = append(out.Items, OutputItem{Raw: []byte(item.RawJSON())})
		switch item.Type {
		case "computer_call":
			if call != nil {
				return StepOutput{}, errors.New("openai: response has more than one computer_call")
			}
			c := item.AsComputerCall()
			call = &c
		case "function_call":
			if live == "" {
				continue
			}
			fc := item.AsFunctionCall()
			if fc.CallID == "" {
				return StepOutput{}, errors.New("openai: function_call without call_id")
			}
			if !liveFunctionAllowed(live, fc.Name) {
				return StepOutput{}, unsupported("function_call", "unknown function")
			}
			op, err := ParseDesktopCall(fc.Name, []byte(fc.Arguments))
			if err != nil {
				return StepOutput{}, err
			}
			out.Calls = append(out.Calls, ToolCall{CallID: fc.CallID, Name: fc.Name, Op: op})
		case "message":
			for _, part := range item.Content {
				switch part.Type {
				case "output_text":
					out.FinalText += part.Text
				case "refusal":
					out.FinalText += part.Refusal
				}
			}
		}
	}
	if call == nil {
		if len(out.Calls) > 0 {
			out.FinalText = "" // 関数の呼び出しがある応答は最終回答ではない
		}
		return out, nil
	}
	if call.CallID == "" {
		return StepOutput{}, errors.New("openai: computer_call without call_id")
	}
	out.FinalText = ""
	out.CallID = call.CallID
	for _, sc := range call.PendingSafetyChecks {
		out.SafetyChecks = append(out.SafetyChecks, SafetyCheck{ID: sc.ID, Code: sc.Code, Message: sc.Message})
	}
	actions := []responses.ComputerActionUnion(call.Actions)
	if len(actions) == 0 && call.Action.Type != "" {
		// 旧形式（単一の action）。
		var single responses.ComputerActionUnion
		if err := single.UnmarshalJSON([]byte(call.Action.RawJSON())); err != nil {
			return StepOutput{}, fmt.Errorf("openai: parse computer_call action: %w", err)
		}
		actions = []responses.ComputerActionUnion{single}
	}
	ops, err := mapActions(actions)
	if err != nil {
		return StepOutput{}, err
	}
	out.Actions = ops
	return out, nil
}

// liveFunctionAllowed は live の方式で name の平らな関数を呼んでよいか（LiveTools にある annotate・confirm_with_owner）。
func liveFunctionAllowed(live domain.LiveMode, name string) bool {
	if !liveFunctionName(name) {
		return false
	}
	for _, t := range LiveTools(live) {
		if t.Name == name {
			return true
		}
	}
	return false
}

func responseProblem(res *responses.Response) string {
	if res.Error.Message != "" {
		return truncate(res.Error.Message, maxMessageRunes)
	}
	if res.IncompleteDetails.Reason != "" {
		return res.IncompleteDetails.Reason
	}
	return "no detail"
}
