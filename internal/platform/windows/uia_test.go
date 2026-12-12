package windows

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/platform"
	"github.com/ousiassllc/puppet-remo/internal/platform/platformtest"
)

// fakeUIABackend は hwnd ごとの木を返す。
type fakeUIABackend struct {
	trees map[uintptr]func() *fakeUIANode
	opens atomic.Int32
}

func (b *fakeUIABackend) Root(hwnd uintptr) (uiaNode, error) {
	b.opens.Add(1)
	mk, ok := b.trees[hwnd]
	if !ok {
		return nil, domain.ErrWindowNotFound.WithMsg("gone")
	}
	return mk(), nil
}

func uiaFixtureWindows() *platformtest.FakeWindows {
	return platformtest.NewFakeWindows(
		domain.WindowInfo{ID: "100", Title: "Notepad", Process: "notepad.exe", PID: 7, Foreground: true},
		domain.WindowInfo{ID: "200", Title: "Other", Process: "other.exe", PID: 8},
	)
}

func uiaFixtureBackend() *fakeUIABackend {
	return &fakeUIABackend{trees: map[uintptr]func() *fakeUIANode{
		100: func() *fakeUIANode {
			w := uiaTestNode("Notepad", uiaTestNode("File", uiaTestNode("Open")), uiaTestNode("Edit"), uiaTestNode("Help"))
			w.props.ControlType = 50032
			uiaAssignRuntimeIDs(w)
			return w
		},
		200: func() *fakeUIANode { return uiaAssignRuntimeIDs(uiaTestNode("Other")) },
	}}
}

// uiaAssignRuntimeIDs は root の木の各節点に、一意な RuntimeId（42, 1 始まりの通し番号）を付けて root を返す。
func uiaAssignRuntimeIDs(root *fakeUIANode) *fakeUIANode {
	for i, n := range root.all() {
		n.props.RuntimeID = []int32{42, int32(i + 1)}
	}
	return root
}

func newFakeUIAutomation(t *testing.T, windows platform.WindowManager, backend uiaBackend) *UIAutomation {
	t.Helper()
	u, err := newUIAutomation(windows, func() (uiaBackend, func(), error) { return backend, func() {}, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.Close)
	return u
}

func TestUIAutomationContract(t *testing.T) {
	platformtest.RunUIAutomationContract(t, func(t *testing.T) platform.UIAutomation {
		return newFakeUIAutomation(t, uiaFixtureWindows(), uiaFixtureBackend())
	})
}

func TestUIAutomationTargetsTheRequestedWindow(t *testing.T) {
	u := newFakeUIAutomation(t, uiaFixtureWindows(), uiaFixtureBackend())
	ctx := context.Background()

	fg, err := u.Tree(ctx, "", 5, 100)
	if err != nil || fg.Name != "Notepad" {
		t.Fatalf("foreground tree = %q, %v; want Notepad", fg.Name, err)
	}
	other, err := u.Tree(ctx, "200", 5, 100)
	if err != nil || other.Name != "Other" {
		t.Fatalf("tree(200) = %q, %v; want Other", other.Name, err)
	}
	snap, err := u.Snapshot(ctx, "200", 100)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Window.ID != "200" || snap.Window.Process != "other.exe" || len(snap.Elements) != 1 || snap.Hash == "" {
		t.Errorf("snapshot = %+v", snap)
	}
}

func TestUIAutomationWindowGoneBetweenListAndOpen(t *testing.T) {
	windows := platformtest.NewFakeWindows(domain.WindowInfo{ID: "300", Foreground: true}) // backend に木が無い
	u := newFakeUIAutomation(t, windows, uiaFixtureBackend())
	_, err := u.Tree(context.Background(), "300", 5, 10)
	if !errors.Is(err, domain.ErrWindowNotFound) {
		t.Errorf("error = %v, want ErrWindowNotFound", err)
	}
}

func TestUIAutomationNonHandleWindowID(t *testing.T) {
	windows := platformtest.NewFakeWindows(domain.WindowInfo{ID: "not-a-handle", Foreground: true})
	backend := uiaFixtureBackend()
	u := newFakeUIAutomation(t, windows, backend)
	_, err := u.Snapshot(context.Background(), "", 10)
	if !errors.Is(err, domain.ErrWindowNotFound) {
		t.Errorf("error = %v, want ErrWindowNotFound", err)
	}
	if backend.opens.Load() != 0 {
		t.Error("the backend was opened for a window id that is not a handle")
	}
}

func TestUIAutomationNoForegroundWindow(t *testing.T) {
	u := newFakeUIAutomation(t, platformtest.NewFakeWindows(), uiaFixtureBackend())
	_, err := u.Tree(context.Background(), "", 5, 10)
	if !errors.Is(err, domain.ErrDesktopUnavailable) {
		t.Errorf("error = %v, want the window manager's ErrDesktopUnavailable", err)
	}
}

func TestUIAutomationInvalidLimitsDoNotTouchTheBackend(t *testing.T) {
	backend := uiaFixtureBackend()
	u := newFakeUIAutomation(t, uiaFixtureWindows(), backend)
	if _, err := u.Tree(context.Background(), "", 0, 10); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Tree error = %v", err)
	}
	if _, err := u.Snapshot(context.Background(), "", 0); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Snapshot error = %v", err)
	}
	if backend.opens.Load() != 0 {
		t.Error("the backend was opened for invalid limits")
	}
}

func TestUIAutomationCloseIsIdempotentAndStopsCalls(t *testing.T) {
	u, err := newUIAutomation(uiaFixtureWindows(), func() (uiaBackend, func(), error) {
		return uiaFixtureBackend(), func() {}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	u.Close()
	u.Close()
	if _, err := u.Tree(context.Background(), "", 5, 10); !errors.Is(err, errUIAClosed) {
		t.Errorf("error after Close = %v, want errUIAClosed", err)
	}
}

func TestUIAutomationOpenFailure(t *testing.T) {
	boom := errors.New("no com")
	if _, err := newUIAutomation(uiaFixtureWindows(), func() (uiaBackend, func(), error) { return nil, nil, boom }); !errors.Is(err, boom) {
		t.Errorf("error = %v, want boom", err)
	}
}

// uiaFindFixture は Find・Resolve のテスト用: ウィンドウ 100（PID 7）に RuntimeId つきの木を持つ。
func uiaFindFixture() (windows *platformtest.FakeWindows, backend *fakeUIABackend) {
	windows = uiaFixtureWindows()
	backend = &fakeUIABackend{trees: map[uintptr]func() *fakeUIANode{
		100: func() *fakeUIANode {
			root := uiaTestNode("Notepad", uiaTestNode("Save", uiaTestNode("Inner")), uiaTestNode("Save As"), uiaTestNode("Body"))
			root.props.ControlType = 50032
			root.kids[0].props.AutomationID = "SaveButton"
			root.kids[0].props.ClassName = "Button"
			root.kids[0].props.Patterns = []string{domain.PatternInvoke}
			root.kids[1].props.ControlType = 50011
			root.kids[2].props.ControlType = 50004
			return uiaAssignRuntimeIDs(root)
		},
		200: func() *fakeUIANode { return uiaAssignRuntimeIDs(uiaTestNode("Other")) },
	}}
	return windows, backend
}

func TestUIAutomationFindMatchesAndIDs(t *testing.T) {
	windows, backend := uiaFindFixture()
	u := newFakeUIAutomation(t, windows, backend)
	ctx := context.Background()

	res, err := u.Find(ctx, "100", func(e domain.UIElementInfo) bool { return e.AutomationID == "SaveButton" }, 10, 100)
	if err != nil || len(res.Elements) != 1 || res.Truncated || res.Window.ID != "100" {
		t.Fatalf("Find = %+v, %v", res, err)
	}
	e := res.Elements[0]
	wantID := domain.ElementRef{HWND: 100, PID: 7, RuntimeID: []int32{42, 2}}.String()
	if e.ID != wantID || e.Name != "Save" || e.ControlType != "Button" || e.ClassName != "Button" || !slices.Equal(e.Patterns, []string{"Invoke"}) {
		t.Errorf("element = %+v, want id %s", e, wantID)
	}

	// match が受け取る要素には ID がまだ無い。
	_, err = u.Find(ctx, "100", func(e domain.UIElementInfo) bool {
		if e.ID != "" {
			t.Errorf("match saw id %q", e.ID)
		}
		return false
	}, 10, 100)
	if err != nil {
		t.Fatal(err)
	}

	// 浅い階層から返し、maxResults で止めたら Truncated。
	all, err := u.Find(ctx, "100", func(domain.UIElementInfo) bool { return true }, 3, 100)
	if err != nil || len(all.Elements) != 3 || !all.Truncated {
		t.Fatalf("Find(3) = %d elements, Truncated %v, %v", len(all.Elements), all.Truncated, err)
	}
	if names := []string{all.Elements[0].Name, all.Elements[1].Name, all.Elements[2].Name}; !slices.Equal(names, []string{"Notepad", "Save", "Save As"}) {
		t.Errorf("order = %v, want breadth first", names)
	}
}

func TestUIAutomationResolve(t *testing.T) {
	windows, backend := uiaFindFixture()
	u := newFakeUIAutomation(t, windows, backend)
	ctx := context.Background()
	ref := func(id int32) domain.ElementRef {
		return domain.ElementRef{HWND: 100, PID: 7, RuntimeID: []int32{42, id}}
	}

	got, err := u.Resolve(ctx, ref(3)) // Inner（深さ 2）
	if err != nil || got.Name != "Inner" || got.ID != ref(3).String() {
		t.Fatalf("Resolve = %+v, %v", got, err)
	}

	stale := map[string]domain.ElementRef{
		"element is gone":      ref(99),
		"window is gone":       {HWND: 300, PID: 7, RuntimeID: []int32{42, 3}},
		"process changed":      {HWND: 100, PID: 8, RuntimeID: []int32{42, 3}},
		"no runtime id":        {HWND: 100, PID: 7},
		"other window's index": {HWND: 200, PID: 8, RuntimeID: []int32{42, 3}},
	}
	for name, r := range stale {
		if _, err := u.Resolve(ctx, r); !errors.Is(err, domain.ErrStaleElement) {
			t.Errorf("%s: error = %v, want ErrStaleElement", name, err)
		}
	}

	// ウィンドウが一覧にあっても、UIA が開けない（閉じ始め）なら古い。
	delete(backend.trees, 100)
	if _, err := u.Resolve(ctx, ref(3)); !errors.Is(err, domain.ErrStaleElement) {
		t.Errorf("window closed under UIA: error = %v, want ErrStaleElement", err)
	}
}

func TestUIAutomationFindLimitsDoNotTouchTheBackend(t *testing.T) {
	windows, backend := uiaFindFixture()
	u := newFakeUIAutomation(t, windows, backend)
	all := func(domain.UIElementInfo) bool { return true }
	if _, err := u.Find(context.Background(), "", all, 0, 10); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Find(0 results) error = %v", err)
	}
	if backend.opens.Load() != 0 {
		t.Error("the backend was opened for invalid limits")
	}
}

// uiaSubtreeFixture はウィンドウ 100（PID 7）に、ツールバー（Save・Cancel）とダイアログ（OK・名前欄・パスワード欄・グループの中の OK）を置く。
// 作った木の根を root に返す（解放の数え方を検査する）。
func uiaSubtreeFixture() (windows *platformtest.FakeWindows, backend *fakeUIABackend, root **fakeUIANode) {
	windows = uiaFixtureWindows()
	root = new(*fakeUIANode)
	backend = &fakeUIABackend{trees: map[uintptr]func() *fakeUIANode{
		100: func() *fakeUIANode {
			r := uiaTestNode("Notepad",
				uiaTestNode("Toolbar", uiaTestNode("Save"), uiaTestNode("Cancel")),
				uiaTestNode("Dialog",
					uiaTestNode("OK"),
					uiaTestNode("Name"),
					uiaTestNode("Password"),
					uiaTestNode("Group", uiaTestNode("OK")),
				),
			)
			dialog := r.kids[1]
			dialog.kids[1].props.ControlType = 50004
			dialog.kids[1].props.Value = "taro"
			dialog.kids[2].props.ControlType = 50004
			dialog.kids[2].props.IsPassword = true
			dialog.kids[2].props.Rect = domain.Rect{X: 10, Y: 20, W: 100, H: 24}
			*root = uiaAssignRuntimeIDs(r)
			return r
		},
	}}
	return windows, backend, root
}

// uiaCountNodes は部分木の節点の数。
func uiaCountNodes(n domain.UINode) int {
	total := 1
	for _, c := range n.Children {
		total += uiaCountNodes(c)
	}
	return total
}

func uiaSubtreeRef(n int32) domain.ElementRef {
	return domain.ElementRef{HWND: 100, PID: 7, RuntimeID: []int32{42, n}}
}

// ノードの番号は幅優先ではなく先行順（uiaAssignRuntimeIDs の all の順）: 1 Notepad, 2 Toolbar, 3 Save, 4 Cancel, 5 Dialog, 6 OK, 7 Name, 8 Password, 9 Group, 10 OK。
func TestUIAutomationSubtreeReadsOnlyTheElement(t *testing.T) {
	windows, backend, root := uiaSubtreeFixture()
	u := newFakeUIAutomation(t, windows, backend)

	sub, err := u.Subtree(context.Background(), uiaSubtreeRef(5), uiaUnlimitedDepth, 100)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Name != "Dialog" || sub.ID != uiaSubtreeRef(5).String() || len(sub.Children) != 4 || uiaCountNodes(sub) != 6 {
		t.Fatalf("subtree = %q (%s) with %d children, %d nodes", sub.Name, sub.ID, len(sub.Children), uiaCountNodes(sub))
	}
	// 窓の根と、ツールバーの子は読んでいない（部分木のためだけに窓全体の木を取らない）。
	toolbar := (*root).kids[0]
	if toolbar.kids[0].childrenCalls != 0 || toolbar.kids[1].childrenCalls != 0 {
		t.Error("the toolbar's children were walked for a subtree of the dialog")
	}

	// 深さは部分木の根から数える。
	shallow, err := u.Subtree(context.Background(), uiaSubtreeRef(5), 1, 100)
	if err != nil || uiaCountNodes(shallow) != 5 || !shallow.Children[3].Truncated {
		t.Errorf("Subtree(maxDepth 1) = %d nodes, group Truncated %v, %v; want the dialog and its 4 children with the group cut", uiaCountNodes(shallow), shallow.Children[3].Truncated, err)
	}

	// パスワード欄は値を出さず印だけ。
	for _, c := range sub.Children {
		switch c.Name {
		case "Name":
			if c.Value != "taro" || c.ValueRedacted {
				t.Errorf("name box = %+v", c)
			}
		case "Password":
			if c.Value != "" || !c.ValueRedacted {
				t.Errorf("password box = %+v, want redacted with no value", c)
			}
		}
	}
}

func TestUIAutomationSubtreeReleasesEveryNodeOnce(t *testing.T) {
	windows, backend, root := uiaSubtreeFixture()
	u := newFakeUIAutomation(t, windows, backend)
	if _, err := u.Subtree(context.Background(), uiaSubtreeRef(5), uiaUnlimitedDepth, 100); err != nil {
		t.Fatal(err)
	}
	uiaRequireReleasedOnce(t, *root)

	windows, backend, root = uiaSubtreeFixture()
	u = newFakeUIAutomation(t, windows, backend)
	if _, err := u.FindWithin(context.Background(), uiaSubtreeRef(5), func(domain.UIElementInfo) bool { return true }, 100, 100); err != nil {
		t.Fatal(err)
	}
	uiaRequireReleasedOnce(t, *root)

	// 要素が無いときも、辿った節点は解放する。
	windows, backend, root = uiaSubtreeFixture()
	u = newFakeUIAutomation(t, windows, backend)
	if _, err := u.Subtree(context.Background(), uiaSubtreeRef(99), 5, 100); !errors.Is(err, domain.ErrStaleElement) {
		t.Fatalf("error = %v, want ErrStaleElement", err)
	}
	uiaRequireReleasedOnce(t, *root)
}

func TestUIAutomationSubtreeIsStaleWhenTheElementIsNotThere(t *testing.T) {
	windows, backend, _ := uiaSubtreeFixture()
	u := newFakeUIAutomation(t, windows, backend)
	stale := map[string]domain.ElementRef{
		"element is gone": uiaSubtreeRef(99),
		"window is gone":  {HWND: 300, PID: 7, RuntimeID: []int32{42, 5}},
		"process changed": {HWND: 100, PID: 8, RuntimeID: []int32{42, 5}},
		"no runtime id":   {HWND: 100, PID: 7},
	}
	all := func(domain.UIElementInfo) bool { return true }
	for name, ref := range stale {
		if _, err := u.Subtree(context.Background(), ref, 5, 100); !errors.Is(err, domain.ErrStaleElement) {
			t.Errorf("Subtree %s: error = %v, want ErrStaleElement", name, err)
		}
		if _, err := u.FindWithin(context.Background(), ref, all, 5, 100); !errors.Is(err, domain.ErrStaleElement) {
			t.Errorf("FindWithin %s: error = %v, want ErrStaleElement", name, err)
		}
	}
	// 一覧に窓があっても UIA が開けない（閉じ始め）なら古い。
	delete(backend.trees, 100)
	if _, err := u.Subtree(context.Background(), uiaSubtreeRef(5), 5, 100); !errors.Is(err, domain.ErrStaleElement) {
		t.Errorf("window closed under UIA: error = %v, want ErrStaleElement", err)
	}
}

func TestUIAutomationFindWithinReturnsValuesAndMarksPasswords(t *testing.T) {
	windows, backend, _ := uiaSubtreeFixture()
	u := newFakeUIAutomation(t, windows, backend)
	res, err := u.FindWithin(context.Background(), uiaSubtreeRef(5), func(e domain.UIElementInfo) bool { return e.ControlType == "Edit" }, 10, 100)
	if err != nil || len(res.Elements) != 2 || res.Window.ID != "100" {
		t.Fatalf("FindWithin = %+v, %v", res, err)
	}
	name, pw := res.Elements[0], res.Elements[1]
	if name.Name != "Name" || name.Value != "taro" || name.ValueRedacted {
		t.Errorf("name = %+v", name)
	}
	if pw.Name != "Password" || pw.Value != "" || !pw.ValueRedacted || pw.Rect != (domain.Rect{X: 10, Y: 20, W: 100, H: 24}) {
		t.Errorf("password = %+v, want no value, redacted, with its rect", pw)
	}
	if pw.ID != uiaSubtreeRef(8).String() {
		t.Errorf("password id = %q, want %q", pw.ID, uiaSubtreeRef(8).String())
	}

	// 祖先の外（ツールバー）の同名の要素は出ない。
	oks, err := u.FindWithin(context.Background(), uiaSubtreeRef(5), func(e domain.UIElementInfo) bool { return e.Name == "OK" }, 10, 100)
	if err != nil || len(oks.Elements) != 2 {
		t.Fatalf("OK within the dialog = %+v, %v", oks, err)
	}
	if oks.Elements[0].ID != uiaSubtreeRef(6).String() || oks.Elements[1].ID != uiaSubtreeRef(10).String() {
		t.Errorf("OK ids = %q, %q", oks.Elements[0].ID, oks.Elements[1].ID)
	}
}

func TestUIAutomationFindReturnsValuesToo(t *testing.T) {
	windows, backend, _ := uiaSubtreeFixture()
	u := newFakeUIAutomation(t, windows, backend)
	res, err := u.Find(context.Background(), "100", func(e domain.UIElementInfo) bool { return e.ControlType == "Edit" }, 10, 100)
	if err != nil || len(res.Elements) != 2 || res.Elements[0].Value != "taro" || !res.Elements[1].ValueRedacted || res.Elements[1].Value != "" {
		t.Errorf("Find = %+v, %v", res, err)
	}
}
