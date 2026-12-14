package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// #310（ネイティブアプリの QA 向けの拡張）の MCP ツールのテスト: R1（get_ui_tree の element_id・find_ui_element の within・nth・値）、
// R2（close_window）、R3（acquire_control の window_id・resume_target・capabilities）。

func TestGetUITreeElementIDIsPassedAndTheTreeUsesItsWindow(t *testing.T) {
	e := newEnv(t)
	e.ctl.windows = []domain.WindowInfo{uiaWindow}
	e.ctl.tree = &domain.UINode{
		ID: "uie:132456:4120:2a.5", Role: "Pane", Name: "dialog", Rect: domain.Rect{X: 100, Y: 100, W: 400, H: 200}, Enabled: true,
		Children: []domain.UINode{{ID: "uie:132456:4120:2a.6", Role: "Button", Name: "OK", Rect: domain.Rect{X: 110, Y: 110, W: 80, H: 30}, Enabled: true}},
	}
	cs := e.connect("c1")
	res := callTool(t, cs, "get_ui_tree", map[string]any{"element_id": "uie:132456:4120:2a.5", "max_depth": 3})
	if res.IsError {
		t.Fatal(res.text())
	}
	wantOp := domain.GetUITree{ElementID: "uie:132456:4120:2a.5", MaxDepth: 3}
	if got := e.ctl.lastCall(t).Op; !reflect.DeepEqual(got, wantOp) {
		t.Errorf("op = %#v, want %#v", got, wantOp)
	}
	var got uiTreeBody
	res.decode(t, &got)
	if got.WindowID != "132456" || got.Root.ID != "uie:132456:4120:2a.5" || len(got.Root.Children) != 1 {
		t.Errorf("body = %+v, want the window of the element and the subtree", got)
	}
	// 縮小座標は要素のウィンドウのモニターで直す（uiaWindow はモニター 0）。
	if got.Root.Rect.Width == 0 || got.Root.Rect.Width >= 400 {
		t.Errorf("root rect = %+v, want scaled coordinates", got.Root.Rect)
	}
}

func TestGetUITreeElementIDStaleElement(t *testing.T) {
	e := newEnv(t)
	e.ctl.err = domain.ErrStaleElement
	cs := e.connect("c1")
	if got := callTool(t, cs, "get_ui_tree", map[string]any{"element_id": "uie:1:2:3"}).errCode(t); got != domain.CodeStaleElement {
		t.Errorf("code = %s, want stale_element", got)
	}
}

func TestFindUIElementWithinAndNthAreForwarded(t *testing.T) {
	e := newEnv(t)
	e.ctl.windows = []domain.WindowInfo{uiaWindow}
	cs := e.connect("c1")

	res := callTool(t, cs, "find_ui_element", map[string]any{"within": "uie:132456:4120:2a.5", "name": "OK", "nth": 0})
	if res.IsError {
		t.Fatal(res.text())
	}
	zero := 0
	want := domain.FindUIElement{Within: "uie:132456:4120:2a.5", Element: domain.ElementLocator{Name: "OK"}, Nth: &zero}
	if got := e.ctl.lastCall(t).Op; !reflect.DeepEqual(got, want) {
		t.Errorf("op = %#v, want %#v (nth 0 must reach the control as 0, not as unset)", got, want)
	}

	// nth を省略したら nil（0 番目とは区別する）。
	callTool(t, cs, "find_ui_element", map[string]any{"name": "OK", "window_id": "132456"})
	if got := e.ctl.lastCall(t).Op.(domain.FindUIElement); got.Nth != nil || got.Within != "" {
		t.Errorf("op = %#v, want no nth and no within", got)
	}
}

func TestFindUIElementReturnsValuesAndMarksPasswords(t *testing.T) {
	e := newEnv(t)
	e.ctl.windows = []domain.WindowInfo{uiaWindow}
	e.ctl.found = &domain.UIFindResult{
		Window: uiaWindow,
		Elements: []domain.UIElementInfo{
			{ID: "uie:132456:4120:2a.1", ControlType: "Edit", Name: "name", Value: "taro", Rect: domain.Rect{X: 100, Y: 100, W: 200, H: 100}, Enabled: true},
			{ID: "uie:132456:4120:2a.2", ControlType: "Edit", Name: "password", ValueRedacted: true, Value: "must-not-appear", Rect: domain.Rect{X: 100, Y: 300, W: 200, H: 100}, Enabled: true},
			{ID: "uie:132456:4120:2a.3", ControlType: "Edit", Name: "empty", Rect: domain.Rect{X: 100, Y: 500, W: 200, H: 100}, Enabled: true},
		},
	}
	cs := e.connect("c1")
	res := callTool(t, cs, "find_ui_element", map[string]any{"control_type": "Edit"})
	if res.IsError {
		t.Fatal(res.text())
	}
	if strings.Contains(res.text(), "must-not-appear") {
		t.Fatalf("a password value leaked: %s", res.text())
	}
	var got findUIElementBody
	res.decode(t, &got)
	name, pw, empty := got.Elements[0], got.Elements[1], got.Elements[2]
	if name.Value != "taro" || name.ValueRedacted {
		t.Errorf("name = %+v", name)
	}
	if pw.Value != "" || !pw.ValueRedacted || pw.Rect.Width == 0 {
		t.Errorf("password = %+v, want value_redacted with its rect and no value", pw)
	}
	if empty.Value != "" || empty.ValueRedacted {
		t.Errorf("empty = %+v", empty)
	}
	// 値のキーは、あるときだけ出る（空・伏せたものには value を出さない）。
	var raw struct {
		Elements []map[string]any `json:"elements"`
	}
	if err := json.Unmarshal([]byte(res.text()), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Elements[1]["value"]; ok {
		t.Errorf("the password element has a value key: %v", raw.Elements[1])
	}
	if raw.Elements[1]["value_redacted"] != true {
		t.Errorf("the password element lacks value_redacted: %v", raw.Elements[1])
	}
}

// wait_for・ui_action の要素には値を出さない（値を返すのは find_ui_element だけ）。
func TestWaitForAndUIActionDoNotReturnValues(t *testing.T) {
	e := newEnv(t)
	e.ctl.windows = []domain.WindowInfo{uiaWindow}
	secretValue := domain.UIElementInfo{ID: "uie:132456:4120:2a.1", ControlType: "Edit", Name: "name", Value: "taro-secret", ValueRedacted: false, Enabled: true}
	e.ctl.acted = &domain.UIActionResult{Window: uiaWindow, Element: secretValue, Changed: true}
	cs := e.connect("c1")

	res := callTool(t, cs, "ui_action", map[string]any{"element_id": "uie:132456:4120:2a.1", "action": "invoke"})
	if res.IsError {
		t.Fatal(res.text())
	}
	if strings.Contains(res.text(), "taro-secret") {
		t.Errorf("ui_action returned the element's value: %s", res.text())
	}
}

func TestCloseWindow(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")
	res := callTool(t, cs, "close_window", map[string]any{"window_id": "132456"})
	if res.IsError {
		t.Fatal(res.text())
	}
	if got, want := e.ctl.lastCall(t).Op, (domain.CloseWindow{ID: "132456"}); !reflect.DeepEqual(got, want) {
		t.Errorf("op = %#v, want %#v", got, want)
	}
	var ok okBody
	res.decode(t, &ok)
	if !ok.OK {
		t.Errorf("body = %+v", ok)
	}
	// リースを暗黙に取る（入力系のツール）。
	if s := status(t, cs); s.State != "held" || !s.Mine {
		t.Errorf("status = %+v, want held by this session", s)
	}
}

func TestCloseWindowErrors(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want domain.Code
	}{
		{domain.ErrWindowNotFound, domain.CodeWindowNotFound},
		{domain.ErrInputBlocked.WithDetail("reason", "own_window"), domain.CodeInputBlocked},
		{domain.ErrInputPaused, domain.CodeInputPaused},
	} {
		e := newEnv(t)
		e.ctl.err = tt.err
		cs := e.connect("c1")
		if got := callTool(t, cs, "close_window", map[string]any{"window_id": "1"}).errCode(t); got != tt.want {
			t.Errorf("code = %s, want %s", got, tt.want)
		}
	}
	// window_id は必須。
	e := newEnv(t)
	cs := e.connect("c1")
	if res := callTool(t, cs, "close_window", map[string]any{}); !res.IsError {
		t.Errorf("close_window without window_id succeeded: %s", res.text())
	}
}

func TestCapabilitiesReportScopedLease(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*Config)
		want   bool
	}{
		{"without a picker", func(*Config) {}, false},
		{"with a picker", func(c *Config) { c.ScopedWindows = &fakeWindowPicker{} }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.mutate)
			caps := e.connect("c1").InitializeResult().Capabilities
			raw, ok := caps.Experimental[CapabilitiesKey].(map[string]any)
			if !ok {
				t.Fatalf("capabilities.experimental = %#v, want a %q entry", caps.Experimental, CapabilitiesKey)
			}
			if raw["scoped_lease"] != tt.want {
				t.Errorf("scoped_lease = %v, want %v", raw["scoped_lease"], tt.want)
			}
			for _, k := range []string{"close_window", "ui_tree_element_id", "find_ui_element_value"} {
				if raw[k] != true {
					t.Errorf("%s = %v, want true", k, raw[k])
				}
			}
			if caps.Tools == nil {
				t.Error("the tools capability was lost")
			}
		})
	}
}

func scopedEnv(t *testing.T, picker *fakeWindowPicker) (*env, *scopedLeases) {
	t.Helper()
	var leases *scopedLeases
	e := newEnv(t, func(c *Config) {
		leases = &scopedLeases{LeaseManager: c.Leases}
		c.Leases = leases
		c.ScopedWindows = picker
	})
	return e, leases
}

func TestAcquireControlWithWindowIDBindsTheLease(t *testing.T) {
	target := domain.WindowRef{ID: "132456", PID: 4120, ProcessStart: 77, Class: "Notepad"}
	e, leases := scopedEnv(t, &fakeWindowPicker{windows: map[string]domain.WindowRef{"132456": target}})
	cs := e.connect("c1")

	res := callTool(t, cs, "acquire_control", map[string]any{"window_id": "132456"})
	if res.IsError {
		t.Fatal(res.text())
	}
	if len(leases.targets) != 1 || leases.targets[0] != target {
		t.Errorf("AcquireScoped targets = %+v, want [%+v]", leases.targets, target)
	}
	var st statusBody
	res.decode(t, &st)
	if st.State != "held" || !st.Mine {
		t.Errorf("status = %+v", st)
	}

	// window_id なしは従来どおり（束縛しない）。
	e2, leases2 := scopedEnv(t, &fakeWindowPicker{})
	cs2 := e2.connect("c1")
	if res := callTool(t, cs2, "acquire_control", nil); res.IsError {
		t.Fatal(res.text())
	}
	if len(leases2.targets) != 0 {
		t.Errorf("an unbound acquire_control bound %+v", leases2.targets)
	}
}

func TestAcquireControlWithWindowIDFailures(t *testing.T) {
	t.Run("unknown or unselectable window", func(t *testing.T) {
		e, leases := scopedEnv(t, &fakeWindowPicker{windows: map[string]domain.WindowRef{}})
		cs := e.connect("c1")
		if got := callTool(t, cs, "acquire_control", map[string]any{"window_id": "999"}).errCode(t); got != domain.CodeWindowNotFound {
			t.Errorf("code = %s, want window_not_found", got)
		}
		if len(leases.targets) != 0 {
			t.Errorf("a lease was bound to a window the picker refused: %+v", leases.targets)
		}
		if _, held := e.leases.Holder(); held {
			t.Error("the lease was taken although the window could not be resolved")
		}
	})
	t.Run("binding refused", func(t *testing.T) {
		e, leases := scopedEnv(t, &fakeWindowPicker{windows: map[string]domain.WindowRef{"1": {ID: "1", PID: 1, ProcessStart: 1}}})
		leases.err = domain.ErrInputBlocked.WithDetail("reason", "target_minimized")
		cs := e.connect("c1")
		res := callTool(t, cs, "acquire_control", map[string]any{"window_id": "1"})
		if got := res.errCode(t); got != domain.CodeInputBlocked {
			t.Errorf("code = %s, want input_blocked", got)
		}
		var body errorBody
		res.decode(t, &body)
		if body.Detail["reason"] != "target_minimized" {
			t.Errorf("detail = %v, want the reason", body.Detail)
		}
	})
	t.Run("unsupported host", func(t *testing.T) {
		// R3 が使えない構成: window_id は invalid_argument（scoped_lease_unsupported）。スコープなしの取得・R1・R2 は使える。
		e := newEnv(t)
		cs := e.connect("c1")
		res := callTool(t, cs, "acquire_control", map[string]any{"window_id": "1"})
		if got := res.errCode(t); got != domain.CodeInvalidArgument {
			t.Fatalf("code = %s, want invalid_argument", got)
		}
		var body errorBody
		res.decode(t, &body)
		if body.Detail["reason"] != "scoped_lease_unsupported" {
			t.Errorf("detail = %v, want reason scoped_lease_unsupported", body.Detail)
		}
		if _, held := e.leases.Holder(); held {
			t.Error("a lease was taken although scoped leases are unsupported")
		}
		if res := callTool(t, cs, "acquire_control", nil); res.IsError {
			t.Errorf("acquire_control without window_id: %s", res.text())
		}
		if res := callTool(t, cs, "close_window", map[string]any{"window_id": "1"}); res.IsError {
			t.Errorf("close_window: %s", res.text())
		}
		if res := callTool(t, cs, "find_ui_element", map[string]any{"name": "OK", "nth": 0}); res.IsError {
			t.Errorf("find_ui_element: %s", res.text())
		}
	})
}

func TestResumeTarget(t *testing.T) {
	e, _ := scopedEnv(t, &fakeWindowPicker{})
	e.ctl.resume = service.TargetStatus{State: domain.ScopeActive, Members: 2, Notices: []string{domain.NoticeCapturePartial}}
	cs := e.connect("c1")
	res := callTool(t, cs, "resume_target", nil)
	if res.IsError {
		t.Fatal(res.text())
	}
	var got targetBody
	res.decode(t, &got)
	if got.State != "active" || got.Members != 2 || !reflect.DeepEqual(got.Notices, []string{domain.NoticeCapturePartial}) {
		t.Errorf("body = %+v", got)
	}
	if len(e.ctl.resumeWho) != 1 || e.ctl.resumeWho[0].ClientID != "c1" || e.ctl.resumeWho[0].Kind != domain.ActorMCP {
		t.Errorf("ResumeTarget callers = %+v, want this MCP session", e.ctl.resumeWho)
	}

	// 再開できないときは input_blocked（detail.reason）で、リースは halted のまま（Control が決める）。
	e.ctl.resumeErr = domain.ErrInputBlocked.WithDetail("reason", "target_not_foreground")
	res = callTool(t, cs, "resume_target", nil)
	if got := res.errCode(t); got != domain.CodeInputBlocked {
		t.Fatalf("code = %s, want input_blocked", got)
	}
	var body errorBody
	res.decode(t, &body)
	if body.Detail["reason"] != "target_not_foreground" {
		t.Errorf("detail = %v", body.Detail)
	}
}

func TestResumeTargetUnsupportedHost(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")
	res := callTool(t, cs, "resume_target", nil)
	if got := res.errCode(t); got != domain.CodeInvalidArgument {
		t.Fatalf("code = %s, want invalid_argument", got)
	}
	if len(e.ctl.resumeWho) != 0 {
		t.Error("ResumeTarget was called on a host without scoped leases")
	}
}

func TestControlStatusShowsTheScope(t *testing.T) {
	scope := &domain.LeaseScope{Target: domain.WindowRef{ID: "132456"}, Process: "notepad.exe", State: domain.ScopeHalted, HaltReason: domain.ReasonTargetNotForeground, Members: 3}
	got := scopeBodyOf(scope)
	want := &scopeBody{WindowID: "132456", Process: "notepad.exe", State: "halted", HaltReason: "target_not_foreground", Members: 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scopeBodyOf = %+v, want %+v", got, want)
	}
	if scopeBodyOf(nil) != nil {
		t.Error("an unbound lease must not report a scope")
	}
}
