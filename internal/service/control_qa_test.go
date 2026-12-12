package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/platform"
	"github.com/ousiassllc/puppet-remo/internal/platform/platformtest"
)

// #310（ネイティブアプリの QA 向けの拡張）の Control のテスト: R1（get_ui_tree の element_id・find_ui_element の within・nth・値）と R2（close_window）。

// 部分木と within の検査用の要素（ウィンドウ "1"）。
const (
	qaToolbar   = 2 // ツールバー（子: 保存・取消）
	qaSave      = 3 // ツールバーの「OK」
	qaCancel    = 4 // ツールバーの「Cancel」
	qaDialog    = 5 // ダイアログ（子: 「OK」・名前欄・パスワード欄）
	qaDialogOK  = 6 // ダイアログの「OK」
	qaNameBox   = 7 // ダイアログの名前欄（値あり）
	qaPassword  = 8 // ダイアログのパスワード欄
	qaDeepLabel = 9 // ダイアログのグループの中の「OK」（深い階層）
	qaGroup     = 10
)

func setQATree(e *ctlEnv) {
	e.ui.SetTree("1", domain.UINode{
		ID: uiaID(1, 1), Role: "Window", Name: "normal", Enabled: true,
		Children: []domain.UINode{
			{ID: uiaID(1, qaToolbar), Role: "ToolBar", Name: "tools", Enabled: true, Children: []domain.UINode{
				{ID: uiaID(1, qaSave), Role: "Button", Name: "OK", Enabled: true},
				{ID: uiaID(1, qaCancel), Role: "Button", Name: "Cancel", Enabled: true},
			}},
			{ID: uiaID(1, qaDialog), Role: "Pane", Name: "dialog", Enabled: true, Children: []domain.UINode{
				{ID: uiaID(1, qaDialogOK), Role: "Button", Name: "OK", Enabled: true},
				{ID: uiaID(1, qaNameBox), Role: "Edit", Name: "Name", Value: "taro", Enabled: true, Patterns: []string{domain.PatternValue}},
				{ID: uiaID(1, qaPassword), Role: "Edit", Name: "Password", ValueRedacted: true, Rect: domain.Rect{X: 10, Y: 20, W: 100, H: 24}, Enabled: true, Patterns: []string{domain.PatternValue}},
				{ID: uiaID(1, qaGroup), Role: "Group", Name: "more", Enabled: true, Children: []domain.UINode{
					{ID: uiaID(1, qaDeepLabel), Role: "Button", Name: "OK", Enabled: true},
				}},
			}},
		},
	})
}

func idsOf(res Result) []string {
	var out []string
	for _, el := range res.Found.Elements {
		out = append(out, el.ID)
	}
	return out
}

func TestControlGetUITreeElementIDReturnsOnlyTheSubtree(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	res, err := e.control.Do(context.Background(), ctlAlice, domain.GetUITree{ElementID: uiaID(1, qaDialog)})
	if err != nil || res.Tree == nil {
		t.Fatalf("Do = %+v, %v", res, err)
	}
	if res.Tree.ID != uiaID(1, qaDialog) || res.Tree.Name != "dialog" || len(res.Tree.Children) != 4 {
		t.Fatalf("subtree root = %q %q with %d children, want the dialog with 4", res.Tree.ID, res.Tree.Name, len(res.Tree.Children))
	}
	for _, c := range res.Tree.Children {
		if c.ID == uiaID(1, qaToolbar) || c.ID == uiaID(1, qaSave) {
			t.Errorf("node %q from outside the subtree leaked in", c.ID)
		}
	}
	if calls := e.ui.CallsTo("Tree"); len(calls) != 0 {
		t.Errorf("the whole-window Tree was read %d times for an element_id", len(calls))
	}
}

func TestControlGetUITreeElementIDLimitsAreCountedFromTheSubtreeRoot(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	// max_depth 1: ダイアログとその直接の子だけ。グループの中の「OK」は出ない。
	res, err := e.control.Do(context.Background(), ctlAlice, domain.GetUITree{ElementID: uiaID(1, qaDialog), MaxDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	var group *domain.UINode
	for i := range res.Tree.Children {
		if res.Tree.Children[i].ID == uiaID(1, qaGroup) {
			group = &res.Tree.Children[i]
		}
	}
	if group == nil || len(group.Children) != 0 || !group.Truncated {
		t.Errorf("group = %+v, want its children cut by max_depth 1 and Truncated", group)
	}
	// 既定の深さでは、深い階層まで届く（窓全体の木からなら 5 階層を使い切る位置でも、根が深さ 0 になる）。
	res, err = e.control.Do(context.Background(), ctlAlice, domain.GetUITree{ElementID: uiaID(1, qaGroup)})
	if err != nil || len(res.Tree.Children) != 1 || res.Tree.Children[0].ID != uiaID(1, qaDeepLabel) {
		t.Errorf("subtree of the group = %+v, %v", res.Tree, err)
	}
}

func TestControlGetUITreeElementIDErrors(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	ctx := context.Background()
	tests := []struct {
		name string
		op   domain.GetUITree
		want error
	}{
		{"malformed id", domain.GetUITree{ElementID: "nope"}, domain.ErrInvalidArgument},
		{"window_id of another window", domain.GetUITree{ElementID: uiaID(1, qaDialog), WindowID: "4"}, domain.ErrInvalidArgument},
		{"gone element", domain.GetUITree{ElementID: uiaID(1, 99)}, domain.ErrStaleElement},
		{"gone window", domain.GetUITree{ElementID: uiaID(777, 1)}, domain.ErrStaleElement},
		{"own window", domain.GetUITree{ElementID: uiaID(2, 1)}, domain.ErrInputBlocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := e.control.Do(ctx, ctlAlice, tt.op); !errors.Is(err, tt.want) {
				t.Errorf("Do = %v, want %v", err, tt.want)
			}
		})
	}
	// window_id が要素のウィンドウと同じなら受け付ける。
	if _, err := e.control.Do(ctx, ctlAlice, domain.GetUITree{ElementID: uiaID(1, qaDialog), WindowID: "1"}); err != nil {
		t.Errorf("same window_id: %v", err)
	}
}

func TestControlGetUITreeElementIDAuditsTheElement(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	if _, err := e.control.Do(context.Background(), ctlAlice, domain.GetUITree{ElementID: uiaID(1, qaDialog)}); err != nil {
		t.Fatal(err)
	}
	_, args := describeOp(domain.GetUITree{ElementID: uiaID(1, qaDialog), WindowID: "1"}, Result{})
	if args["element_id"] != uiaID(1, qaDialog) {
		t.Errorf("audit args = %v, want element_id", args)
	}
}

func TestControlFindUIElementWithinSearchesOnlyDescendants(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	ctx := context.Background()
	find := func(within string, el domain.ElementLocator) ([]string, error) {
		res, err := e.control.Do(ctx, ctlAlice, domain.FindUIElement{Within: within, Element: el})
		if err != nil {
			return nil, err
		}
		return idsOf(res), nil
	}

	// 窓全体では「OK」が 3 つ（浅い順）。
	all, err := e.control.Do(ctx, ctlAlice, domain.FindUIElement{Window: domain.WindowLocator{WindowID: "1"}, Element: domain.ElementLocator{Name: "OK"}})
	if err != nil || len(all.Found.Elements) != 3 {
		t.Fatalf("whole window = %v, %v; want 3 OK buttons", idsOf(all), err)
	}
	// ダイアログの下だけなら 2 つ。ツールバーの「OK」は含まない。
	got, err := find(uiaID(1, qaDialog), domain.ElementLocator{Name: "OK"})
	if err != nil || len(got) != 2 || got[0] != uiaID(1, qaDialogOK) || got[1] != uiaID(1, qaDeepLabel) {
		t.Errorf("within dialog = %v, %v", got, err)
	}
	// 祖先自身は結果に含めない。
	if got, err = find(uiaID(1, qaDialog), domain.ElementLocator{Name: "dialog"}); err != nil || len(got) != 0 {
		t.Errorf("within itself = %v, %v; want none", got, err)
	}
	// 要素が無い・ウィンドウが無いは stale_element、不正な ID は invalid_argument。
	if _, err = find(uiaID(1, 99), domain.ElementLocator{Name: "OK"}); !errors.Is(err, domain.ErrStaleElement) {
		t.Errorf("gone within = %v, want stale_element", err)
	}
	if _, err = find("nope", domain.ElementLocator{Name: "OK"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("bad within = %v, want invalid_argument", err)
	}
	if _, err = find(uiaID(2, 1), domain.ElementLocator{Name: "OK"}); !errors.Is(err, domain.ErrInputBlocked) {
		t.Errorf("within in an own window = %v, want input_blocked", err)
	}
}

func TestControlFindUIElementWithinRejectsAConflictingWindow(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	ctx := context.Background()
	within := uiaID(1, qaDialog)
	el := domain.ElementLocator{Name: "OK"}
	for name, w := range map[string]domain.WindowLocator{
		"other window_id": {WindowID: "4"},
		"title":           {Title: "normal"},
		"process_name":    {ProcessName: "x.exe"},
	} {
		if _, err := e.control.Do(ctx, ctlAlice, domain.FindUIElement{Within: within, Window: w, Element: el}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: Do = %v, want invalid_argument", name, err)
		}
	}
	if _, err := e.control.Do(ctx, ctlAlice, domain.FindUIElement{Within: within, Window: domain.WindowLocator{WindowID: "1"}, Element: el}); err != nil {
		t.Errorf("window_id of the same window: %v", err)
	}
}

func TestControlFindUIElementNthPicksOneMatch(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	ctx := context.Background()
	nth := func(n int, within string) (Result, error) {
		return e.control.Do(ctx, ctlAlice, domain.FindUIElement{
			Window: domain.WindowLocator{WindowID: "1"}, Within: within, Element: domain.ElementLocator{Name: "OK"}, Nth: &n,
		})
	}
	// 浅い階層から数える: 0 番目はツールバーの OK（深さ 2）、1 番目はダイアログの OK（深さ 2）、2 番目はグループの中（深さ 3）。
	for n, want := range []string{uiaID(1, qaSave), uiaID(1, qaDialogOK), uiaID(1, qaDeepLabel)} {
		res, err := nth(n, "")
		if err != nil || len(res.Found.Elements) != 1 || res.Found.Elements[0].ID != want {
			t.Errorf("nth %d = %v, %v; want only %s", n, idsOf(res), err, want)
		}
	}
	// 一致が足りなければ要素なし（エラーではない）。
	if res, err := nth(3, ""); err != nil || len(res.Found.Elements) != 0 {
		t.Errorf("nth 3 = %v, %v; want no element", idsOf(res), err)
	}
	// within と組み合わせると、その中での n 番目。
	if res, err := nth(1, uiaID(1, qaDialog)); err != nil || len(res.Found.Elements) != 1 || res.Found.Elements[0].ID != uiaID(1, qaDeepLabel) {
		t.Errorf("nth 1 within the dialog = %v, %v", idsOf(res), err)
	}
	// 範囲外と max_results との併用は invalid_argument。
	neg, big := -1, 100
	for _, op := range []domain.FindUIElement{
		{Element: domain.ElementLocator{Name: "OK"}, Nth: &neg},
		{Element: domain.ElementLocator{Name: "OK"}, Nth: &big},
		{Element: domain.ElementLocator{Name: "OK"}, Nth: &[]int{0}[0], MaxResults: 5},
	} {
		if _, err := e.control.Do(ctx, ctlAlice, op); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Do(%+v) = %v, want invalid_argument", op, err)
		}
	}
}

func TestControlFindUIElementReturnsValuesAndRedactsPasswords(t *testing.T) {
	e := newCtlEnv(t)
	setQATree(e)
	res, err := e.control.Do(context.Background(), ctlAlice, domain.FindUIElement{
		Window: domain.WindowLocator{WindowID: "1"}, Element: domain.ElementLocator{ControlType: "Edit"},
	})
	if err != nil || len(res.Found.Elements) != 2 {
		t.Fatalf("Do = %+v, %v", res, err)
	}
	name, pw := res.Found.Elements[0], res.Found.Elements[1]
	if name.Value != "taro" || name.ValueRedacted {
		t.Errorf("name box = %+v, want value taro", name)
	}
	if pw.Value != "" || !pw.ValueRedacted || pw.Rect != (domain.Rect{X: 10, Y: 20, W: 100, H: 24}) {
		t.Errorf("password box = %+v, want redacted with its rect and no value", pw)
	}
}

// close_window（R2）。

func TestControlCloseWindowClosesOnlyTheGivenWindow(t *testing.T) {
	e := newCtlEnv(t)
	// 同じプロセス名のウィンドウが 2 つ。片方（人が使っている想定の "1"）には触れない。
	e.windows.Add(domain.WindowInfo{ID: "20", Title: "qa target", Process: "app.exe", PID: 900, Rect: domain.Rect{X: 0, Y: 0, W: 100, H: 100}})
	e.windows.Add(domain.WindowInfo{ID: "21", Title: "human's", Process: "app.exe", PID: 901, Rect: domain.Rect{X: 100, Y: 0, W: 100, H: 100}})
	if _, err := e.control.Do(context.Background(), ctlAlice, domain.CloseWindow{ID: "20"}); err != nil {
		t.Fatal(err)
	}
	list, _ := e.windows.List(context.Background())
	var left []string
	for _, w := range list {
		left = append(left, w.ID)
	}
	if strings.Contains(strings.Join(left, ","), "20") || !strings.Contains(strings.Join(left, ","), "21") {
		t.Errorf("windows left = %v, want 20 gone and 21 (same process name) kept", left)
	}
	if calls := e.windows.CallsTo("Close"); len(calls) != 1 {
		t.Errorf("Close calls = %v, want exactly 1", calls)
	}
	requireNoInputSideEffects(t, e)
}

func TestControlCloseWindowChecks(t *testing.T) {
	ctx := context.Background()
	t.Run("own window is input_blocked and untouched", func(t *testing.T) {
		e := newCtlEnv(t)
		_, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{ID: "2"})
		requireBlockedReason(t, err, domain.ReasonOwnWindow)
		if calls := e.windows.CallsTo("Close"); len(calls) != 0 {
			t.Errorf("Close was called for a puppet-remo window: %v", calls)
		}
	})
	t.Run("elevated window is input_blocked and untouched", func(t *testing.T) {
		e := newCtlEnv(t)
		_, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{ID: "3"})
		requireBlockedReason(t, err, domain.ReasonElevatedWindow)
		if calls := e.windows.CallsTo("Close"); len(calls) != 0 {
			t.Errorf("Close was called for an elevated window: %v", calls)
		}
	})
	t.Run("unknown window", func(t *testing.T) {
		e := newCtlEnv(t)
		if _, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{ID: "999"}); !errors.Is(err, domain.ErrWindowNotFound) {
			t.Errorf("Do = %v, want window_not_found", err)
		}
	})
	t.Run("missing id", func(t *testing.T) {
		e := newCtlEnv(t)
		if _, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Do = %v, want invalid_argument", err)
		}
	})
	t.Run("kill switch", func(t *testing.T) {
		e := newCtlEnv(t)
		if err := e.kill.Trigger("test"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{ID: "1"}); !errors.Is(err, domain.ErrKillSwitchActive) {
			t.Errorf("Do = %v, want kill_switch_active", err)
		}
		if calls := e.windows.CallsTo("Close"); len(calls) != 0 {
			t.Errorf("Close was called under the kill switch: %v", calls)
		}
	})
	t.Run("lease held by another", func(t *testing.T) {
		e := newCtlEnv(t)
		if _, err := e.leases.Acquire(ctx, ctlBob); err != nil {
			t.Fatal(err)
		}
		if _, err := e.control.Do(ctx, ctlAlice, domain.CloseWindow{ID: "1"}); !errors.Is(err, domain.ErrLeaseHeldByOther) {
			t.Errorf("Do = %v, want lease_held_by_other", err)
		}
		if calls := e.windows.CallsTo("Close"); len(calls) != 0 {
			t.Errorf("Close was called without the lease: %v", calls)
		}
	})
	t.Run("web needs an explicit lease", func(t *testing.T) {
		e := newCtlEnv(t)
		web := domain.Actor{Kind: domain.ActorWeb, ClientID: "w", Label: "w", SessionID: "s-web"}
		if _, err := e.control.Do(ctx, web, domain.CloseWindow{ID: "1"}); !errors.Is(err, domain.ErrLeaseRequired) {
			t.Errorf("Do = %v, want lease_required", err)
		}
	})
}

// 入力を止める人の実入力の一時停止の対象外（カーソルもフォーカスも動かさない）。
func TestControlCloseWindowIsNotPausedByHostInput(t *testing.T) {
	e := newCtlEnv(t)
	e.hostPause.NoteHostInput(platform.HostInputMouse)
	// 対照: 前面を奪う focus_window は止まる状況で、close_window は止まらない。
	if _, err := e.control.Do(context.Background(), ctlAlice, domain.FocusWindow{ID: "1"}); !errors.Is(err, domain.ErrInputPaused) {
		t.Fatalf("FocusWindow while the host person is using the mouse = %v, want input_paused", err)
	}
	if _, err := e.control.Do(context.Background(), ctlAlice, domain.CloseWindow{ID: "1"}); err != nil {
		t.Errorf("Do while the host person is using the mouse = %v, want it allowed", err)
	}
}

func TestControlCloseWindowIsAudited(t *testing.T) {
	e := newCtlEnv(t)
	if _, err := e.control.Do(context.Background(), ctlAlice, domain.CloseWindow{ID: "1"}); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, entry := range e.audit.Entries() {
		if entry.Tool == "close_window" {
			found = true
			if d := string(entry.DetailJSON); !strings.Contains(d, `"window_id":"1"`) || strings.Contains(d, "normal") {
				t.Errorf("detail = %s, want the window id and no title", d)
			}
		}
	}
	if !found {
		t.Errorf("no close_window audit entry in %+v", e.audit.Entries())
	}
}

func TestScopedCloseWindowIsOnlyForMembers(t *testing.T) {
	te := newTgtEnv(t)
	te.acquire(ctlAlice)
	te.windows.Add(otherWindow("2001", rectOutside, false))

	te.requireRefused(te.do(ctlAlice, domain.CloseWindow{ID: "2001"}), domain.ReasonOutsideTargetGroup)
	if n := len(te.windows.CallsTo("Close")); n != 0 {
		t.Fatalf("Close calls = %d, want 0 for a window outside the target group", n)
	}
	if err := te.do(ctlAlice, domain.CloseWindow{ID: platformtest.FakeAppMainID}); err != nil {
		t.Errorf("CloseWindow on T: %v", err)
	}
	if n := len(te.windows.CallsTo("Close")); n != 1 {
		t.Errorf("Close calls = %d, want 1", n)
	}
}
