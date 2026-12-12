package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/platform"
	"github.com/ousiassllc/puppet-remo/internal/platform/platformtest"
)

// #310（ネイティブアプリの QA 向けの拡張）を、組み立てた App の MCP（実 Control・実 LeaseManager）で通しで確かめる。
// 偽 platform（FakeWindows・FakeCapturer・FakeApp）の成功経路で、Windows 実機の成立性ゲートの代わりにならない。

func qaStructured(t *testing.T, v any, into any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// 窓ひとつに束縛したリースで、その窓だけを閉じられ、別の窓の close_window・focus_window は outside_target_group で拒否される。
// 同じ名前のアプリの別の窓（人が使っているもの）には触れない。
func TestMCPScopedLeaseConfinesCloseWindow(t *testing.T) {
	p := newScopedPlatform()
	e := newEnv(t, p.mutate)
	if err := e.db.Settings().Set(context.Background(), "audit.thumbnails_enabled", json.RawMessage("false")); err != nil {
		t.Fatal(err)
	}
	_, token := e.registerClient()
	e.start()
	e.watcher.Set(runningStatus(testTailnetIP))
	e.waitListening(1)
	cs := e.dialMCP(token)

	// R3: initialize の capabilities で、スコープ付きのリースを使えると分かる。
	caps := cs.InitializeResult().Capabilities.Experimental["puppet-remo"].(map[string]any)
	if caps["scoped_lease"] != true || caps["close_window"] != true {
		t.Fatalf("capabilities = %v, want scoped_lease and close_window", caps)
	}

	human := otherAppWindow("2001", "human's notes")
	p.windows.Add(human)

	res := callTool(t, cs, "acquire_control", map[string]any{"window_id": platformtest.FakeAppMainID})
	if res.IsError {
		t.Fatalf("acquire_control with window_id: %+v", res.Content)
	}
	var st struct {
		State string `json:"state"`
		Scope *struct {
			WindowID string `json:"window_id"`
			State    string `json:"state"`
			Members  int    `json:"members"`
		} `json:"scope"`
	}
	qaStructured(t, res.StructuredContent, &st)
	if st.State != "held" || st.Scope == nil || st.Scope.WindowID != platformtest.FakeAppMainID || st.Scope.State != "active" || st.Scope.Members < 1 {
		t.Fatalf("status = %+v, want held with an active scope on the app window", st)
	}
	// get_control_status にも出る。
	res = callTool(t, cs, "get_control_status")
	qaStructured(t, res.StructuredContent, &st)
	if st.Scope == nil || st.Scope.WindowID != platformtest.FakeAppMainID {
		t.Errorf("get_control_status scope = %+v", st.Scope)
	}

	// 束縛の外の窓は、閉じる・前面にするのも拒否される（窓は残る）。
	for _, tool := range []struct {
		name string
		args map[string]any
	}{{"close_window", map[string]any{"window_id": "2001"}}, {"focus_window", map[string]any{"id": "2001"}}} {
		res = callTool(t, cs, tool.name, tool.args)
		if !res.IsError || errorCode(t, res) != domain.CodeInputBlocked {
			t.Fatalf("%s outside the target group: %+v, want input_blocked", tool.name, res)
		}
	}
	if n := len(p.windows.CallsTo("Close")); n != 0 {
		t.Fatalf("Close calls = %d for a window outside the target group", n)
	}

	// 束縛した窓は閉じられる。
	res = callTool(t, cs, "close_window", map[string]any{"window_id": platformtest.FakeAppMainID})
	if res.IsError {
		t.Fatalf("close_window on the target: %+v", res.Content)
	}
	if n := len(p.windows.CallsTo("Close")); n != 1 {
		t.Errorf("Close calls = %d, want 1", n)
	}
	list := callTool(t, cs, "list_windows")
	var ws struct {
		Windows []struct {
			ID string `json:"id"`
		} `json:"windows"`
	}
	qaStructured(t, list.StructuredContent, &ws)
	var ids []string
	for _, w := range ws.Windows {
		ids = append(ids, w.ID)
	}
	if len(ids) != 1 || ids[0] != "2001" {
		t.Errorf("windows left = %v, want only the human's window (2001)", ids)
	}
}

// R3 が使えない構成（グループ撮影を持たない Capturer）でも、R1・R2 とスコープなしのリースは使える。
func TestMCPWithoutScopedLeaseStillOffersR1AndR2(t *testing.T) {
	e := newEnv(t, func(cfg *Config) {
		// FakeCapturer は GroupCapturer も実装するので、それを隠す薄い包み。
		cfg.Platform.Capturer = onlyCapturer{cfg.Platform.Capturer}
	})
	_, token := e.registerClient()
	e.windows.SetWindows(domain.WindowInfo{ID: "88", Title: "qa target", Process: "app.exe", PID: 900, Foreground: true})
	e.start()
	e.watcher.Set(runningStatus(testTailnetIP))
	e.waitListening(1)
	cs := e.dialMCP(token)

	caps := cs.InitializeResult().Capabilities.Experimental["puppet-remo"].(map[string]any)
	if caps["scoped_lease"] != false || caps["close_window"] != true || caps["ui_tree_element_id"] != true || caps["find_ui_element_value"] != true {
		t.Fatalf("capabilities = %v, want scoped_lease false and the rest true", caps)
	}

	res := callTool(t, cs, "acquire_control", map[string]any{"window_id": "88"})
	if !res.IsError || errorCode(t, res) != domain.CodeInvalidArgument {
		t.Fatalf("acquire_control with window_id = %+v, want invalid_argument", res)
	}
	if _, held := e.holder(); held {
		t.Fatal("the lease was taken although scoped leases are unavailable")
	}
	if res := callTool(t, cs, "resume_target"); !res.IsError || errorCode(t, res) != domain.CodeInvalidArgument {
		t.Errorf("resume_target = %+v, want invalid_argument", res)
	}

	// QA の流れ（スコープなしのリース → 窓を閉じる）は止まらない。
	if res := callTool(t, cs, "acquire_control"); res.IsError {
		t.Fatalf("acquire_control: %+v", res.Content)
	}
	if res := callTool(t, cs, "close_window", map[string]any{"window_id": "88"}); res.IsError {
		t.Fatalf("close_window: %+v", res.Content)
	}
	if n := len(e.windows.CallsTo("Close")); n != 1 {
		t.Errorf("Close calls = %d, want 1", n)
	}
}

// 自プロセスの窓（puppet-remo の GUI）は close_window で閉じられない。
func TestMCPCloseWindowRefusesOwnWindowsAndElevatedWindows(t *testing.T) {
	e := newEnv(t)
	_, token := e.registerClient()
	e.windows.SetWindows(
		domain.WindowInfo{ID: "10", Title: "puppet-remo", Own: true},
		domain.WindowInfo{ID: "11", Title: "admin tool", Process: "admin.exe", PID: 910, Elevated: true},
	)
	e.start()
	e.watcher.Set(runningStatus(testTailnetIP))
	e.waitListening(1)
	cs := e.dialMCP(token)
	for _, id := range []string{"10", "11"} {
		res := callTool(t, cs, "close_window", map[string]any{"window_id": id})
		if !res.IsError || errorCode(t, res) != domain.CodeInputBlocked {
			t.Errorf("close_window(%s) = %+v, want input_blocked", id, res)
		}
	}
	if n := len(e.windows.CallsTo("Close")); n != 0 {
		t.Errorf("Close calls = %d, want 0", n)
	}
}

// onlyCapturer は Capturer の 3 つのメソッドだけを持つ（GroupCapturer を隠す）。グループの撮影ができない構成の再現。
type onlyCapturer struct{ platform.Capturer }

// otherAppWindow は偽アプリの窓と所有関係のない、別プロセスの同じ名前のアプリの窓（人が使っているもの）。
func otherAppWindow(id, title string) domain.WindowInfo {
	return domain.WindowInfo{
		ID: id, Title: title, Process: "fakenotepad.exe", PID: 7000, ProcessStart: 7_000, Class: "OtherClass",
		Rect: domain.Rect{X: 800, Y: 100, W: 300, H: 300},
	}
}
