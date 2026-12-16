package codex_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/codex"
	"github.com/ousiassllc/puppet-remo/internal/codex/codextest"
	"github.com/ousiassllc/puppet-remo/internal/codex/protocol"
	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/openai"
)

func specToolNames(spec protocol.DynamicToolSpec) []string {
	var out []string
	for _, tool := range spec.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func TestDesktopToolSpecForは方式ごとの関数を並べ通常のタスクは変わらない(t *testing.T) {
	normal := specToolNames(codex.DesktopToolSpecFor(""))
	if !reflect.DeepEqual(normal, specToolNames(codex.DesktopToolSpec())) || len(normal) != len(openai.DesktopTools) {
		t.Errorf("normal = %v", normal)
	}
	if got := codex.DesktopToolSpec().Description; got != openai.DesktopNamespaceDescription {
		t.Errorf("a normal task must keep the namespace description: %q", got)
	}
	for _, tc := range []struct {
		mode domain.LiveMode
		want []string
	}{
		{domain.LiveModeAct, append(append([]string{}, normal...), "annotate", "confirm_with_owner")},
		{domain.LiveModeGuide, []string{"screenshot", "wait", "annotate"}},
	} {
		if got := specToolNames(codex.DesktopToolSpecFor(tc.mode)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s tools = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestStepはライブ操作の関数をスレッドに渡しannotateの呼び出しを返す(t *testing.T) {
	r := newRig(t, true, func(f *codextest.Fake) {
		f.OnTurnStart = func(f *codextest.Fake, th, turn string, _ protocol.TurnStartParams) {
			if _, _, err := f.ToolCall(ctxT(t), th, turn, "call-1", "annotate", `{"marks":[{"kind":"circle","x":5,"y":6}]}`); err != nil {
				return
			}
			f.CompleteTurn(th, turn, "completed", "")
		}
	})
	h := newHistory()
	h.AddUserNote("Owner: ここを押して")
	out, err := r.model.Step(ctxT(t), openai.StepInput{Model: "gpt-test", History: h, Instructions: "LIVE", Live: domain.LiveModeGuide})
	if err != nil {
		t.Fatal(err)
	}
	want := openai.ToolCall{CallID: "call-1", Name: "annotate", Op: domain.Annotate{Marks: []domain.Mark{{Kind: domain.MarkCircle, At: domain.Point{X: 5, Y: 6}}}}}
	if len(out.Calls) != 1 || !reflect.DeepEqual(out.Calls[0], want) {
		t.Fatalf("calls = %#v", out.Calls)
	}

	f := r.fake(0)
	var tp struct {
		DynamicTools []protocol.DynamicToolSpec `json:"dynamicTools"`
	}
	if err := json.Unmarshal(f.Calls(protocol.MethodThreadStart)[0].Params, &tp); err != nil {
		t.Fatal(err)
	}
	if len(tp.DynamicTools) != 1 || !reflect.DeepEqual(specToolNames(tp.DynamicTools[0]), []string{"screenshot", "wait", "annotate"}) {
		t.Errorf("dynamicTools = %+v", tp.DynamicTools)
	}
	// 開始前に届いたオーナーの指示は最初のターンの文に載る。
	var up struct {
		Input []map[string]string `json:"input"`
	}
	if err := json.Unmarshal(f.Calls(protocol.MethodTurnStart)[0].Params, &up); err != nil {
		t.Fatal(err)
	}
	if len(up.Input) == 0 || up.Input[0]["text"] != "メモ帳を開いて\n\nOwner: ここを押して" {
		t.Errorf("turn/start input = %v", up.Input)
	}
}
