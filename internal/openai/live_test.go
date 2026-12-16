package openai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

func toolNames(tools []DesktopTool) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}

func TestParseDesktopCallAnnotate(t *testing.T) {
	pt := func(x, y int) *domain.Point { return &domain.Point{X: x, Y: y} }
	cases := []struct {
		name string
		args string
		want domain.Op
	}{
		{"空の配列は全部消す", `{"marks":[]}`, domain.Annotate{Marks: []domain.Mark{}}},
		{"circle", `{"marks":[{"kind":"circle","x":10,"y":20}]}`, domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkCircle, At: domain.Point{X: 10, Y: 20}}}}},
		{"circle に文字", `{"marks":[{"kind":"circle","x":1,"y":2,"text":"ここ"}]}`, domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkCircle, At: domain.Point{X: 1, Y: 2}, Text: "ここ"}}}},
		{"arrow", `{"marks":[{"kind":"arrow","x":1,"y":2,"to":{"x":30,"y":40}}]}`, domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkArrow, At: domain.Point{X: 1, Y: 2}, To: pt(30, 40)}}}},
		{"text", `{"marks":[{"kind":"text","x":5,"y":6,"text":"保存"}]}`, domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkText, At: domain.Point{X: 5, Y: 6}, Text: "保存"}}}},
		{"文字は 40 文字まで", `{"marks":[{"kind":"text","x":0,"y":0,"text":"` + strings.Repeat("あ", 40) + `"}]}`,
			domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkText, At: domain.Point{}, Text: strings.Repeat("あ", 40)}}}},
		{"8 個まで", `{"marks":[` + strings.TrimSuffix(strings.Repeat(`{"kind":"circle","x":1,"y":1},`, 8), ",") + `]}`,
			domain.Annotate{Marks: func() []domain.Mark {
				m := make([]domain.Mark, 8)
				for i := range m {
					m[i] = domain.Mark{Kind: domain.MarkCircle, At: domain.Point{X: 1, Y: 1}}
				}
				return m
			}()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDesktopCall("annotate", []byte(tc.args))
			if err != nil {
				t.Fatalf("ParseDesktopCall: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("op = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseDesktopCallConfirm(t *testing.T) {
	got, err := ParseDesktopCall("confirm_with_owner", []byte(`{"summary":"  1,000円を送金します "}`))
	if err != nil || !reflect.DeepEqual(got, domain.Confirm{Summary: "1,000円を送金します"}) {
		t.Fatalf("op = %#v, err = %v", got, err)
	}
	if _, err := ParseDesktopCall("confirm_with_owner", []byte(`{"summary":"`+strings.Repeat("あ", 200)+`"}`)); err != nil {
		t.Errorf("200 characters: %v", err)
	}
}

func TestParseLiveCallRejects(t *testing.T) {
	cases := []struct{ name, fn, args string }{
		{"annotate の marks なし", "annotate", `{}`},
		{"annotate の marks が null", "annotate", `{"marks":null}`},
		{"annotate の未知のキー", "annotate", `{"marks":[],"clear":true}`},
		{"marks が 9 個", "annotate", `{"marks":[` + strings.TrimSuffix(strings.Repeat(`{"kind":"circle","x":1,"y":1},`, 9), ",") + `]}`},
		{"未知の kind", "annotate", `{"marks":[{"kind":"star","x":1,"y":1}]}`},
		{"kind なし", "annotate", `{"marks":[{"x":1,"y":1}]}`},
		{"x なし", "annotate", `{"marks":[{"kind":"circle","y":1}]}`},
		{"y なし", "annotate", `{"marks":[{"kind":"circle","x":1}]}`},
		{"x の型違い", "annotate", `{"marks":[{"kind":"circle","x":"1","y":1}]}`},
		{"mark の未知のキー", "annotate", `{"marks":[{"kind":"circle","x":1,"y":1,"color":"red"}]}`},
		{"arrow の to なし", "annotate", `{"marks":[{"kind":"arrow","x":1,"y":1}]}`},
		{"arrow の to の y なし", "annotate", `{"marks":[{"kind":"arrow","x":1,"y":1,"to":{"x":2}}]}`},
		{"circle に to", "annotate", `{"marks":[{"kind":"circle","x":1,"y":1,"to":{"x":2,"y":2}}]}`},
		{"text に text なし", "annotate", `{"marks":[{"kind":"text","x":1,"y":1}]}`},
		{"text が 41 文字", "annotate", `{"marks":[{"kind":"text","x":1,"y":1,"text":"` + strings.Repeat("あ", 41) + `"}]}`},
		{"confirm の summary なし", "confirm_with_owner", `{}`},
		{"confirm の summary が空", "confirm_with_owner", `{"summary":"  "}`},
		{"confirm の summary が 201 文字", "confirm_with_owner", `{"summary":"` + strings.Repeat("あ", 201) + `"}`},
		{"confirm の型違い", "confirm_with_owner", `{"summary":1}`},
		{"confirm の未知のキー", "confirm_with_owner", `{"summary":"x","ok":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDesktopCall(tc.fn, []byte(tc.args))
			if !errors.Is(err, domain.ErrUnsupportedAction) || got != nil {
				t.Fatalf("op = %#v, err = %v, want ErrUnsupportedAction", got, err)
			}
		})
	}
}

func TestParseLiveCallErrorHasNoArgumentValues(t *testing.T) {
	secret := "hunter2-secret-text"
	for _, tc := range []struct{ fn, args string }{
		{"annotate", `{"marks":[{"kind":"text","x":1,"y":1,"text":"` + secret + strings.Repeat("あ", 40) + `"}]}`},
		{"annotate", `{"marks":[{"kind":"` + secret + `","x":1,"y":1}]}`},
		{"confirm_with_owner", `{"summary":"` + strings.Repeat(secret, 20) + `"}`},
	} {
		_, err := ParseDesktopCall(tc.fn, []byte(tc.args))
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: err = %v, want an error without the argument value", tc.fn, err)
		}
	}
}

func TestLiveToolsPerMode(t *testing.T) {
	act := toolNames(LiveTools(domain.LiveModeAct))
	want := append(toolNames(DesktopTools), "annotate", "confirm_with_owner")
	if !reflect.DeepEqual(act, want) {
		t.Errorf("act tools = %v, want %v", act, want)
	}
	if guide := toolNames(LiveTools(domain.LiveModeGuide)); !reflect.DeepEqual(guide, []string{"screenshot", "wait", "annotate"}) {
		t.Errorf("guide tools = %v, want screenshot, wait, annotate (no input tools, no confirm)", guide)
	}
	if LiveTools("") != nil || LiveTools("x") != nil {
		t.Error("unknown modes have no tools")
	}
	if len(DesktopTools) != 11 {
		t.Errorf("DesktopTools was changed: %d", len(DesktopTools))
	}
	// 定義した関数は、最小の正しい引数で読める。
	for _, tool := range []DesktopTool{AnnotateTool, ConfirmTool} {
		if tool.Parameters["type"] != "object" {
			t.Errorf("%s: parameters type = %v", tool.Name, tool.Parameters["type"])
		}
	}
}

func TestChatGPTLiveToolsInRequest(t *testing.T) {
	for _, tc := range []struct {
		live domain.LiveMode
		want []string
	}{
		{"", toolNames(DesktopTools)},
		{domain.LiveModeAct, toolNames(LiveTools(domain.LiveModeAct))},
		{domain.LiveModeGuide, []string{"screenshot", "wait", "annotate"}},
	} {
		t.Run(string(tc.live), func(t *testing.T) {
			fs := newFakeServer(t, streamOf(completedEvent(messageItem("done"))))
			m := newChatGPTModel(fs, ChatGPTConfig{})
			in := chatgptInput(t)
			in.Live = tc.live
			if _, err := m.Step(context.Background(), in); err != nil {
				t.Fatalf("Step: %v", err)
			}
			body := decodeBody(t, fs.requests()[0].body)
			ns := body["tools"].([]any)[0].(map[string]any)
			var got []string
			for _, f := range ns["tools"].([]any) {
				got = append(got, f.(map[string]any)["name"].(string))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("tools = %v, want %v", got, tc.want)
			}
			if tc.live == "" && ns["description"] != DesktopNamespaceDescription {
				t.Errorf("a normal task must keep the namespace description: %v", ns["description"])
			}
		})
	}
}

func TestChatGPTParsesAnnotateAndConfirmCalls(t *testing.T) {
	fs := newFakeServer(t, streamOf(completedEvent(
		fnCall("c1", "annotate", `{"marks":[{"kind":"circle","x":3,"y":4}]}`),
		fnCall("c2", "confirm_with_owner", `{"summary":"送信します"}`),
	)))
	m := newChatGPTModel(fs, ChatGPTConfig{})
	in := chatgptInput(t)
	in.Live = domain.LiveModeAct
	out, err := m.Step(context.Background(), in)
	if err != nil {
		t.Fatalf("Step: %v", err)
	}
	want := []ToolCall{
		{CallID: "c1", Name: "annotate", Op: domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkCircle, At: domain.Point{X: 3, Y: 4}}}}},
		{CallID: "c2", Name: "confirm_with_owner", Op: domain.Confirm{Summary: "送信します"}},
	}
	if !reflect.DeepEqual(out.Calls, want) {
		t.Errorf("calls = %#v, want %#v", out.Calls, want)
	}
}

func flatFnCall(callID, name, args string) map[string]any {
	return map[string]any{"type": "function_call", "id": "fc_" + callID, "call_id": callID, "name": name, "arguments": args, "status": "completed"}
}

func TestStepLiveRequestAddsFlatFunctions(t *testing.T) {
	for _, tc := range []struct {
		live domain.LiveMode
		want []string
	}{
		{"", []string{"computer"}},
		{domain.LiveModeAct, []string{"computer", "annotate", "confirm_with_owner"}},
		{domain.LiveModeGuide, []string{"computer", "annotate"}},
	} {
		t.Run(string(tc.live), func(t *testing.T) {
			fs := newFakeServer(t, respond(map[string]any{
				"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": "done", "annotations": []any{}}},
			}))
			m := newModel(fs, Config{})
			if _, err := m.Step(context.Background(), StepInput{Model: "m", History: NewHistory("t", "", pngBytes("a"), 3), Live: tc.live}); err != nil {
				t.Fatalf("Step: %v", err)
			}
			var got []string
			for _, x := range decodeBody(t, fs.requests()[0].body)["tools"].([]any) {
				tool := x.(map[string]any)
				if tool["type"] == "computer" {
					got = append(got, "computer")
					continue
				}
				if tool["type"] != "function" {
					t.Fatalf("tool = %v", tool)
				}
				if _, ok := tool["parameters"].(map[string]any); !ok || tool["description"] == "" {
					t.Errorf("function %v needs parameters and a description", tool["name"])
				}
				got = append(got, tool["name"].(string))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("tools = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStepLiveParsesFunctionCalls(t *testing.T) {
	click := computerCall("cc", []any{map[string]any{"type": "click", "button": "left", "x": 1, "y": 2}})
	ann := flatFnCall("fa", "annotate", `{"marks":[{"kind":"arrow","x":1,"y":2,"to":{"x":3,"y":4}}]}`)
	conf := flatFnCall("fb", "confirm_with_owner", `{"summary":"消します"}`)
	run := func(t *testing.T, live domain.LiveMode, output ...any) (StepOutput, error) {
		t.Helper()
		fs := newFakeServer(t, respond(output...))
		return newModel(fs, Config{}).Step(context.Background(), StepInput{Model: "m", History: NewHistory("t", "", pngBytes("a"), 3), Live: live})
	}

	t.Run("computer_call と関数が同じ応答に並ぶ", func(t *testing.T) {
		out, err := run(t, domain.LiveModeAct, ann, conf, click)
		if err != nil {
			t.Fatal(err)
		}
		if out.CallID != "cc" || len(out.Actions) != 1 || len(out.Items) != 3 {
			t.Errorf("out = %+v", out)
		}
		if len(out.Calls) != 2 || out.Calls[0].CallID != "fa" || out.Calls[1].CallID != "fb" {
			t.Fatalf("calls = %+v", out.Calls)
		}
		if _, ok := out.Calls[0].Op.(domain.Annotate); !ok {
			t.Errorf("op 0 = %#v", out.Calls[0].Op)
		}
		if c, ok := out.Calls[1].Op.(domain.Confirm); !ok || c.Summary != "消します" {
			t.Errorf("op 1 = %#v", out.Calls[1].Op)
		}
	})
	t.Run("関数だけの応答は最終回答ではない", func(t *testing.T) {
		out, err := run(t, domain.LiveModeAct, ann, map[string]any{
			"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": "ここです", "annotations": []any{}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if out.CallID != "" || len(out.Calls) != 1 || out.FinalText != "" {
			t.Errorf("out = %+v", out)
		}
	})
	t.Run("未知の関数名", func(t *testing.T) {
		_, err := run(t, domain.LiveModeAct, flatFnCall("f", "format_disk", `{}`))
		if !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Errorf("err = %v, want ErrUnsupportedAction", err)
		}
	})
	t.Run("入力の関数は平らな関数としては受けない", func(t *testing.T) {
		_, err := run(t, domain.LiveModeAct, flatFnCall("f", "left_click", `{"x":1,"y":2}`))
		if !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Errorf("err = %v, want ErrUnsupportedAction", err)
		}
	})
	t.Run("guide は confirm_with_owner を受けない", func(t *testing.T) {
		_, err := run(t, domain.LiveModeGuide, conf)
		if !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Errorf("err = %v, want ErrUnsupportedAction", err)
		}
	})
	t.Run("引数の不正", func(t *testing.T) {
		_, err := run(t, domain.LiveModeAct, flatFnCall("f", "annotate", `{"marks":"x"}`))
		if !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Errorf("err = %v, want ErrUnsupportedAction", err)
		}
	})
	t.Run("通常のタスクでは function_call を読まない", func(t *testing.T) {
		out, err := run(t, "", ann, click)
		if err != nil || len(out.Calls) != 0 || out.CallID != "cc" {
			t.Errorf("out = %+v, err = %v", out, err)
		}
	})
}

func TestHistoryOwnerNotesReachInitialAndLatestImage(t *testing.T) {
	h := NewHistory("do it", "", pngBytes("a"), 3)
	h.AddUserNote("Owner: first")
	h.AddUserNote("Owner: second")
	if text, _ := h.InitialRequest(); text != "do it\n\nOwner: first\n\nOwner: second" {
		t.Errorf("initial = %q", text)
	}
	h.AddOutput([]OutputItem{{Raw: []byte(`{"type":"function_call","call_id":"c","name":"wait"}`)}})
	h.AddFunctionOutput("c", FunctionOutputOK)
	h.AddUserImage(pngBytes("b"), "note")
	h.AddUserNote("Owner: third")
	if _, note := h.LatestUserImage(); note != "note\n\nOwner: third" {
		t.Errorf("note = %q", note)
	}
	// 元の履歴の文は書き換わらない（追記の副作用がない）。
	if text, _ := h.InitialRequest(); text != "do it\n\nOwner: first\n\nOwner: second" {
		t.Errorf("initial changed: %q", text)
	}
}
