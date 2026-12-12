package platformtest

import (
	"context"
	"slices"
	"strconv"
	"sync"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/platform"
)

var _ platform.UIAutomation = (*FakeUIAutomation)(nil)

// FakeUIAutomation は platform.UIAutomation の偽の実装。ウィンドウの有無は FakeWindows に問い合わせる。
type FakeUIAutomation struct {
	Recorder

	windows *FakeWindows

	mu        sync.Mutex
	trees     map[string]domain.UINode
	snapshots map[string]domain.UISnapshot
	states    map[string]*fakeElementState // 要素 ID → Act が変える状態
}

// fakeElementState は Act が変える要素の状態。未設定の要素は、トグルがオフ・未選択・折りたたみ・読み取り専用でなく、RangeValue の範囲は 0〜100・スクロールされていない。
type fakeElementState struct {
	toggle   string // domain.ToggleState*
	selected bool
	expand   string // domain.ExpandState*
	value    string
	readOnly bool
	hasValue bool // SetValue で値が入った（Value が返す）

	rangeMin, rangeMax float64 // RangeValue の Minimum・Maximum
	number             float64 // set_range_value で入れた数
	hasNumber          bool    // set_range_value で数が入った（Number が返す）
	scrolled           bool    // scroll_into_view が呼ばれた
}

func NewFakeUIAutomation(windows *FakeWindows) *FakeUIAutomation {
	return &FakeUIAutomation{
		windows:   windows,
		trees:     make(map[string]domain.UINode),
		snapshots: make(map[string]domain.UISnapshot),
		states:    make(map[string]*fakeElementState),
	}
}

// SetTree は windowID の完全なツリーを設定する。未設定のウィンドウは根だけのツリーを返す。
func (f *FakeUIAutomation) SetTree(windowID string, root domain.UINode) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trees[windowID] = root
}

// SetSnapshot は windowID のスナップショットを設定する。Window は返すときにウィンドウ一覧の現在値で上書きする。
// 未設定のウィンドウは、要素なしでハッシュ "empty" のスナップショットを返す。
func (f *FakeUIAutomation) SetSnapshot(windowID string, snap domain.UISnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots[windowID] = snap
}

// resolve は windowID（空なら前面）のウィンドウを返す。存在しなければ ErrWindowNotFound。
func (f *FakeUIAutomation) resolve(windowID string) (domain.WindowInfo, error) {
	if windowID == "" {
		return f.windows.foreground()
	}
	w, ok := f.windows.find(windowID)
	if !ok {
		return domain.WindowInfo{}, domain.ErrWindowNotFound.WithMsg("no window " + windowID)
	}
	return w, nil
}

func (f *FakeUIAutomation) Tree(ctx context.Context, windowID string, maxDepth, maxNodes int) (domain.UINode, error) {
	if err := f.enter(ctx, "Tree", windowID, maxDepth, maxNodes); err != nil {
		return domain.UINode{}, err
	}
	if maxDepth < 1 || maxNodes < 1 {
		return domain.UINode{}, domain.ErrInvalidArgument.WithMsg("maxDepth and maxNodes must be at least 1")
	}
	w, err := f.resolve(windowID)
	if err != nil {
		return domain.UINode{}, err
	}
	f.mu.Lock()
	root, ok := f.trees[w.ID]
	f.mu.Unlock()
	if !ok {
		root = f.defaultRoot(w)
	}
	budget := maxNodes - 1
	return pruneTree(root, 0, maxDepth, &budget), nil
}

// defaultRoot は木を設定していないウィンドウの、根だけのツリー。
func (f *FakeUIAutomation) defaultRoot(w domain.WindowInfo) domain.UINode {
	hwnd, _ := strconv.ParseUint(w.ID, 10, 64)
	ref := domain.ElementRef{HWND: hwnd, PID: w.PID, RuntimeID: []int32{42, int32(hwnd)}}
	return domain.UINode{ID: ref.String(), Role: "Window", Name: w.Title, Rect: w.Rect, Enabled: true}
}

// treeOf は w の木（未設定なら根だけ）を返す。
func (f *FakeUIAutomation) treeOf(w domain.WindowInfo) domain.UINode {
	f.mu.Lock()
	root, ok := f.trees[w.ID]
	f.mu.Unlock()
	if !ok {
		root = f.defaultRoot(w)
	}
	return root
}

// bfs は root の子孫を幅優先（浅い階層から）に並べる。root 自身を先頭に含む。
func bfs(root domain.UINode) []domain.UINode {
	out := []domain.UINode{root}
	for i := 0; i < len(out); i++ {
		out = append(out, out[i].Children...)
	}
	return out
}

func elementInfoOf(n domain.UINode) domain.UIElementInfo {
	return domain.UIElementInfo{
		ID: n.ID, ControlType: n.Role, Name: n.Name, AutomationID: n.AutomationID, ClassName: n.ClassName,
		Rect: n.Rect, Enabled: n.Enabled, Offscreen: n.Offscreen, Patterns: slices.Clone(n.Patterns),
		Value: n.Value, ValueRedacted: n.ValueRedacted,
	}
}

// locate は ref の要素の窓と、その木の中の節点（枝ごと）を返す。ウィンドウが無い・PID が違う・木に ID の要素が無いときは ErrStaleElement。
func (f *FakeUIAutomation) locate(ref domain.ElementRef) (domain.WindowInfo, domain.UINode, error) {
	w, ok := f.windows.find(ref.WindowID())
	id := ref.String()
	if !ok || w.PID != ref.PID || id == "" {
		return domain.WindowInfo{}, domain.UINode{}, domain.ErrStaleElement
	}
	for _, n := range bfs(f.treeOf(w)) {
		if n.ID == id {
			return w, n, nil
		}
	}
	return domain.WindowInfo{}, domain.UINode{}, domain.ErrStaleElement
}

// Subtree は platform.UIAutomation.Subtree。
func (f *FakeUIAutomation) Subtree(ctx context.Context, ref domain.ElementRef, maxDepth, maxNodes int) (domain.UINode, error) {
	if err := f.enter(ctx, "Subtree", ref.String(), maxDepth, maxNodes); err != nil {
		return domain.UINode{}, err
	}
	if maxDepth < 1 || maxNodes < 1 {
		return domain.UINode{}, domain.ErrInvalidArgument.WithMsg("maxDepth and maxNodes must be at least 1")
	}
	_, node, err := f.locate(ref)
	if err != nil {
		return domain.UINode{}, err
	}
	budget := maxNodes - 1
	return pruneTree(node, 0, maxDepth, &budget), nil
}

// FindWithin は platform.UIAutomation.FindWithin。根の要素自身は結果に含めない。
func (f *FakeUIAutomation) FindWithin(ctx context.Context, within domain.ElementRef, match func(domain.UIElementInfo) bool, maxResults, maxNodes int) (domain.UIFindResult, error) {
	if err := f.enter(ctx, "FindWithin", within.String(), maxResults, maxNodes); err != nil {
		return domain.UIFindResult{}, err
	}
	if maxResults < 1 || maxNodes < 1 {
		return domain.UIFindResult{}, domain.ErrInvalidArgument.WithMsg("maxResults and maxNodes must be at least 1")
	}
	w, node, err := f.locate(within)
	if err != nil {
		return domain.UIFindResult{}, err
	}
	all := bfs(node)
	res := domain.UIFindResult{Window: w}
	if len(all) > maxNodes {
		all, res.Truncated = all[:maxNodes], true
	}
	for _, n := range all[1:] {
		info := elementInfoOf(n)
		probe := info
		probe.ID = ""
		if !match(probe) {
			continue
		}
		if len(res.Elements) == maxResults {
			res.Truncated = true
			break
		}
		res.Elements = append(res.Elements, info)
	}
	return res, nil
}

// Find は platform.UIAutomation.Find。木は SetTree で設定したもの（未設定なら根だけ）。
func (f *FakeUIAutomation) Find(ctx context.Context, windowID string, match func(domain.UIElementInfo) bool, maxResults, maxNodes int) (domain.UIFindResult, error) {
	if err := f.enter(ctx, "Find", windowID, maxResults, maxNodes); err != nil {
		return domain.UIFindResult{}, err
	}
	if maxResults < 1 || maxNodes < 1 {
		return domain.UIFindResult{}, domain.ErrInvalidArgument.WithMsg("maxResults and maxNodes must be at least 1")
	}
	w, err := f.resolve(windowID)
	if err != nil {
		return domain.UIFindResult{}, err
	}
	all := bfs(f.treeOf(w))
	res := domain.UIFindResult{Window: w}
	if len(all) > maxNodes {
		all, res.Truncated = all[:maxNodes], true
	}
	for _, n := range all {
		info := elementInfoOf(n)
		probe := info
		probe.ID = ""
		if !match(probe) {
			continue
		}
		if len(res.Elements) == maxResults {
			res.Truncated = true
			break
		}
		res.Elements = append(res.Elements, info)
	}
	return res, nil
}

// Resolve は platform.UIAutomation.Resolve。ウィンドウが無い・PID が違う・木に ID の要素が無いときは ErrStaleElement。
func (f *FakeUIAutomation) Resolve(ctx context.Context, ref domain.ElementRef) (domain.UIElementInfo, error) {
	if err := f.enter(ctx, "Resolve", ref.String()); err != nil {
		return domain.UIElementInfo{}, err
	}
	w, ok := f.windows.find(ref.WindowID())
	if !ok || w.PID != ref.PID {
		return domain.UIElementInfo{}, domain.ErrStaleElement
	}
	id := ref.String()
	for _, n := range bfs(f.treeOf(w)) {
		if id != "" && n.ID == id {
			return elementInfoOf(n), nil
		}
	}
	return domain.UIElementInfo{}, domain.ErrStaleElement
}

// pruneTree は深さ maxDepth・総数 maxNodes までに刈り込む。budget は残りの節点数（n 自身は数え済み）。
func pruneTree(n domain.UINode, depth, maxDepth int, budget *int) domain.UINode {
	out := n
	out.Children = nil
	for _, c := range n.Children {
		if depth+1 > maxDepth || *budget <= 0 {
			out.Truncated = true
			break
		}
		*budget--
		out.Children = append(out.Children, pruneTree(c, depth+1, maxDepth, budget))
	}
	return out
}

func (f *FakeUIAutomation) Snapshot(ctx context.Context, windowID string, maxNodes int) (domain.UISnapshot, error) {
	if err := f.enter(ctx, "Snapshot", windowID, maxNodes); err != nil {
		return domain.UISnapshot{}, err
	}
	if maxNodes < 1 {
		return domain.UISnapshot{}, domain.ErrInvalidArgument.WithMsg("maxNodes must be at least 1")
	}
	w, err := f.resolve(windowID)
	if err != nil {
		return domain.UISnapshot{}, err
	}
	f.mu.Lock()
	snap, ok := f.snapshots[w.ID]
	f.mu.Unlock()
	if !ok {
		snap = domain.UISnapshot{Hash: "empty"}
	}
	snap.Window = w
	snap.Elements = slices.Clone(snap.Elements)
	if len(snap.Elements) > maxNodes {
		snap.Elements = snap.Elements[:maxNodes]
		snap.Truncated = true
	}
	return snap, nil
}

// state は id の状態（無ければ作る）。f.mu を持って呼ぶ。
func (f *FakeUIAutomation) state(id string) *fakeElementState {
	st, ok := f.states[id]
	if !ok {
		st = &fakeElementState{toggle: domain.ToggleStateOff, expand: domain.ExpandStateCollapsed, rangeMax: 100}
		f.states[id] = st
	}
	return st
}

// SetToggleState は id の要素のトグルの状態（domain.ToggleState*）を設定する。
func (f *FakeUIAutomation) SetToggleState(id, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state(id).toggle = state
}

// SetExpandState は id の要素の展開の状態（domain.ExpandState*）を設定する。
func (f *FakeUIAutomation) SetExpandState(id, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state(id).expand = state
}

// SetReadOnly は id の要素を set_value・set_range_value できない（読み取り専用）にする。
func (f *FakeUIAutomation) SetReadOnly(id string, readOnly bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state(id).readOnly = readOnly
}

// SetRange は id の要素の RangeValue の範囲（Minimum・Maximum）を設定する。既定は 0〜100。
func (f *FakeUIAutomation) SetRange(id string, minimum, maximum float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state(id)
	st.rangeMin, st.rangeMax = minimum, maximum
}

// ToggleState は id の要素のトグルの今の状態。
func (f *FakeUIAutomation) ToggleState(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state(id).toggle
}

// ExpandState は id の要素の展開の今の状態。
func (f *FakeUIAutomation) ExpandState(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state(id).expand
}

// Selected は id の要素が Select で選ばれたか。
func (f *FakeUIAutomation) Selected(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state(id).selected
}

// Value は id の要素に set_value で入れた値。入れていなければ ok が false。
func (f *FakeUIAutomation) Value(id string) (value string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state(id)
	return st.value, st.hasValue
}

// Number は id の要素に set_range_value で入れた数。入れていなければ ok が false。
func (f *FakeUIAutomation) Number(id string) (number float64, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state(id)
	return st.number, st.hasNumber
}

// ScrolledIntoView は id の要素に scroll_into_view を行ったか。
func (f *FakeUIAutomation) ScrolledIntoView(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state(id).scrolled
}

// Act は platform.UIAutomation.Act。要素の状態だけを変え、カーソル・フォーカス・入力には触れない（FakeInput・FakeWindows の記録は変わらない）。
// 検査の順序は契約（platform.UIAutomation.Act）どおり: 要素の特定（stale_element）→ 無効 → パターン無し → 読み取り専用。
func (f *FakeUIAutomation) Act(ctx context.Context, ref domain.ElementRef, act domain.UIAction) (domain.UIActionResult, error) {
	if err := f.enter(ctx, "Act", ref.String(), string(act.Kind)); err != nil {
		return domain.UIActionResult{}, err
	}
	w, ok := f.windows.find(ref.WindowID())
	if !ok || w.PID != ref.PID {
		return domain.UIActionResult{}, domain.ErrStaleElement
	}
	id := ref.String()
	var node domain.UINode
	found := false
	for _, n := range bfs(f.treeOf(w)) {
		if id != "" && n.ID == id {
			node, found = n, true
			break
		}
	}
	if !found {
		return domain.UIActionResult{}, domain.ErrStaleElement
	}
	res := domain.UIActionResult{Window: w, Element: elementInfoOf(node), Password: node.ValueRedacted}
	if !node.Enabled {
		return res, domain.ErrElementDisabled
	}
	need := act.Kind.Pattern()
	if !slices.Contains(node.Patterns, need) {
		return res, domain.ErrPatternUnsupported.
			WithMsg("the element does not support the "+need+" pattern").
			WithDetail("action", string(act.Kind)).
			WithDetail("pattern", need).
			WithDetail("supported", slices.Clone(node.Patterns))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state(id)
	switch act.Kind {
	case domain.UIActionInvoke:
		res.Changed = true
	case domain.UIActionSetValue:
		if st.readOnly {
			return res, domain.ErrElementReadOnly
		}
		st.value, st.hasValue, res.Changed = *act.Value, true, true
	case domain.UIActionToggle:
		want := act.State
		if want == "" {
			want = domain.ToggleStateOn
			if st.toggle == domain.ToggleStateOn {
				want = domain.ToggleStateOff
			}
		}
		if st.toggle != want {
			st.toggle, res.Changed = want, true
		}
		res.State = st.toggle
	case domain.UIActionSelect:
		st.selected, res.Changed = true, true
		res.State = domain.SelectStateSelected
	case domain.UIActionExpand:
		if st.expand != domain.ExpandStateExpanded {
			st.expand, res.Changed = domain.ExpandStateExpanded, true
		}
		res.State = st.expand
	case domain.UIActionCollapse:
		if st.expand != domain.ExpandStateCollapsed {
			st.expand, res.Changed = domain.ExpandStateCollapsed, true
		}
		res.State = st.expand
	case domain.UIActionScrollIntoView:
		st.scrolled, res.Changed = true, true
	case domain.UIActionSetRangeValue:
		if st.readOnly {
			return res, domain.ErrElementReadOnly
		}
		if *act.Number < st.rangeMin || *act.Number > st.rangeMax {
			return res, domain.ErrInvalidArgument.WithMsg("number is outside the range the element accepts").
				WithDetail("minimum", st.rangeMin).WithDetail("maximum", st.rangeMax)
		}
		st.number, st.hasNumber, res.Changed = *act.Number, true, true
	}
	return res, nil
}
