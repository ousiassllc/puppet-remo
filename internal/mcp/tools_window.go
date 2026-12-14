package mcp

import (
	"context"
	"slices"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

type windowBody struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Process    string   `json:"process_name"`
	PID        uint32   `json:"pid"`
	Rect       rectBody `json:"rect"`
	Monitor    int      `json:"monitor"`
	Foreground bool     `json:"foreground"`
	Minimized  bool     `json:"minimized"`
	Elevated   bool     `json:"elevated"`
	// Blocked は、このウィンドウへの入力を puppet-remo が拒否するか。BlockedReason は own_window（puppet-remo 自身のウィンドウ。
	// スクリーンショットには写らない）か elevated_window。拒否しないウィンドウでは false と空（省略）。
	Blocked       bool   `json:"blocked"`
	BlockedReason string `json:"blocked_reason,omitempty"`
}

type windowsBody struct {
	Windows []windowBody `json:"windows"`
}

type focusWindowIn struct {
	ID string `json:"id" jsonschema:"window id from list_windows"`
}

type closeWindowIn struct {
	WindowID string `json:"window_id" jsonschema:"window id from list_windows"`
}

type clipboardWriteIn struct {
	Text string `json:"text" jsonschema:"text to put on the clipboard, up to 1 MiB"`
}

type clipboardBody struct {
	Text string `json:"text"`
}

type uiTreeIn struct {
	WindowID  string `json:"window_id,omitempty" jsonschema:"window id from list_windows (default: the foreground window). Omit it when element_id is given"`
	ElementID string `json:"element_id,omitempty" jsonschema:"element id (id) from get_ui_tree, find_ui_element or wait_for: read only the subtree rooted at that element, in its window"`
	MaxDepth  int    `json:"max_depth,omitempty" jsonschema:"maximum tree depth, counted from the root of the returned tree (default 5, at most 20)"`
	MaxNodes  int    `json:"max_nodes,omitempty" jsonschema:"maximum number of nodes (default 500, at most 5000)"`
}

type uiNodeBody struct {
	// ID は要素 ID（find_ui_element の id と同じ形式）。UI Automation の RuntimeId を取れない要素は空。
	ID   string `json:"id"`
	Role string `json:"role"`
	// ControlType は role と同じ値（find_ui_element の control_type と同じ名前）。
	ControlType   string       `json:"control_type"`
	Name          string       `json:"name"`
	AutomationID  string       `json:"automation_id"`
	ClassName     string       `json:"class_name"`
	Patterns      []string     `json:"patterns"`
	Offscreen     bool         `json:"offscreen"`
	Value         string       `json:"value,omitempty"`
	ValueRedacted bool         `json:"value_redacted,omitempty"`
	Rect          rectBody     `json:"rect"`
	Enabled       bool         `json:"enabled"`
	Children      []uiNodeBody `json:"children,omitempty"`
}

type uiTreeBody struct {
	WindowID  string     `json:"window_id"`
	Truncated bool       `json:"truncated"`
	Root      uiNodeBody `json:"root"`
}

// addWindowTools はウィンドウ・クリップボード・UI ツリーのツールを登録する: FR-M11〜M14。
func (s *Server) addWindowTools() {
	addAuditedTool(s, "list_windows",
		"List the top-level windows. rect is in the scaled coordinates of the monitor the window overlaps most, "+
			"clipped to that monitor. Input into elevated windows is not possible. "+
			"blocked is true (with blocked_reason) for windows that reject input: elevated_window, and own_window for "+
			"Nefos Remote's own windows, which are not captured in screenshots (so they do not appear there) - avoid clicking or typing inside their rect.",
		true, noArgsSummary, func(ctx context.Context, _ domain.Actor, _ noArgs) (toolResult, error) {
			wins, err := s.control.Windows(ctx)
			if err != nil {
				return toolResult{}, err
			}
			conv, err := s.converter(ctx)
			if err != nil {
				return toolResult{}, err
			}
			out := windowsBody{Windows: make([]windowBody, 0, len(wins))}
			for _, w := range wins {
				out.Windows = append(out.Windows, windowBodyOf(conv, w))
			}
			return toolResult{Structured: out}, nil
		})

	addTool(s, "focus_window", "Bring a window to the foreground. Needs the control lease (acquired implicitly).",
		false, func(ctx context.Context, who domain.Actor, in focusWindowIn) (toolResult, error) {
			return s.do(ctx, who, domain.FocusWindow{ID: in.ID})
		})

	addTool(s, "close_window",
		"Ask a top-level window to close gently (like its close button; WM_CLOSE), by window_id from list_windows. "+
			"It never ends the process and never touches other windows, even of the same app or with the same process name. "+
			"It returns once the request is posted, not when the window is gone: the app may ask to save first or refuse, so confirm with wait_for (state disappear) or list_windows, "+
			"and answer a dialog it opens with the normal tools. "+
			"Errors: window_not_found, input_blocked (own_window: a Nefos Remote window; elevated_window: the app is elevated so the request cannot reach it), "+
			"outside_target_group when the lease is bound to another window. "+
			"Needs the control lease (acquired implicitly), is stopped by the kill switch, and is audited. It does not move the mouse or the keyboard focus and is not paused while the host person is using the mouse or keyboard.",
		false, func(ctx context.Context, who domain.Actor, in closeWindowIn) (toolResult, error) {
			return s.do(ctx, who, domain.CloseWindow{ID: in.WindowID})
		})

	addTool(s, "clipboard_read",
		"Read the clipboard text (up to 1 MiB; empty when the clipboard holds no text). Needs the control lease (acquired implicitly).",
		true, func(ctx context.Context, who domain.Actor, _ noArgs) (toolResult, error) {
			res, err := s.control.Do(ctx, who, domain.ClipboardRead{})
			if err != nil {
				return toolResult{}, err
			}
			return toolResult{Structured: clipboardBody{Text: res.Text}}, nil
		})

	addTool(s, "clipboard_write", "Write text to the clipboard (up to 1 MiB). Needs the control lease (acquired implicitly).",
		false, func(ctx context.Context, who domain.Actor, in clipboardWriteIn) (toolResult, error) {
			return s.do(ctx, who, domain.ClipboardWrite{Text: in.Text})
		})

	addTool(s, "get_ui_tree",
		"Read the UI Automation tree of a window. rect is in scaled coordinates; password fields have value_redacted instead of value. "+
			"Each node has id (an element id, the same format find_ui_element returns), control_type, automation_id, class_name and patterns (supported UI Automation patterns). "+
			"With element_id, only the subtree rooted at that element is returned (the element is the root, depth 0; its window is the target, so window_id is not needed): "+
			"use it to read one part of a big window with a deeper max_depth. stale_element means the element or its window is gone. "+
			"Needs the control lease (acquired implicitly).",
		true, func(ctx context.Context, who domain.Actor, in uiTreeIn) (toolResult, error) {
			res, err := s.control.Do(ctx, who, domain.GetUITree{WindowID: in.WindowID, ElementID: in.ElementID, MaxDepth: in.MaxDepth, MaxNodes: in.MaxNodes})
			if err != nil {
				return toolResult{}, err
			}
			if res.Tree == nil {
				return toolResult{}, domain.ErrWindowNotFound
			}
			conv, err := s.converter(ctx)
			if err != nil {
				return toolResult{}, err
			}
			id := in.WindowID
			if ref, err := domain.ParseElementRef(in.ElementID); err == nil {
				id = ref.WindowID() // Control.Do が検査済み。部分木の窓は要素の窓
			}
			win := s.treeWindow(ctx, id)
			monitor := conv.monitorOf(win, res.Tree.Rect)
			root, truncated := conv.node(monitor, *res.Tree)
			if id == "" {
				id = win.ID
			}
			return toolResult{Structured: uiTreeBody{WindowID: id, Truncated: truncated, Root: root}}, nil
		})
}

// treeWindow は get_ui_tree の対象ウィンドウを返す（指定の ID、省略時は前面）。見つからなければゼロ値。
func (s *Server) treeWindow(ctx context.Context, id string) domain.WindowInfo {
	wins, err := s.control.Windows(ctx)
	if err != nil {
		return domain.WindowInfo{}
	}
	i := slices.IndexFunc(wins, func(w domain.WindowInfo) bool {
		if id != "" {
			return w.ID == id
		}
		return w.Foreground
	})
	if i < 0 {
		return domain.WindowInfo{}
	}
	return wins[i]
}

// converter は物理座標を縮小座標へ直す。モニター一覧と縮小の最大辺はツール 1 回の間で固定する。
type converter struct {
	monitors []domain.Monitor
	maxDim   int
}

func (s *Server) converter(ctx context.Context) (converter, error) {
	mons, err := s.control.Monitors(ctx)
	if err != nil {
		return converter{}, err
	}
	maxDim, err := s.control.MaxDimension(ctx)
	if err != nil {
		return converter{}, err
	}
	return converter{monitors: mons, maxDim: maxDim}, nil
}

func (c converter) monitor(index int) (domain.Monitor, bool) {
	i := slices.IndexFunc(c.monitors, func(m domain.Monitor) bool { return m.Index == index })
	if i < 0 {
		return domain.Monitor{}, false
	}
	return c.monitors[i], true
}

// monitorOf は UI ツリーの座標を縮小するモニターの Index を返す。ウィンドウが分かればそのモニター、
// 分からなければ矩形の中心を含むモニター、それもなければプライマリ（なければ先頭）。
func (c converter) monitorOf(win domain.WindowInfo, root domain.Rect) int {
	if win.ID != "" {
		if _, ok := c.monitor(win.Monitor); ok {
			return win.Monitor
		}
	}
	if m, ok := domain.MonitorAt(c.monitors, domain.Point{X: root.X + root.W/2, Y: root.Y + root.H/2}); ok {
		return m.Index
	}
	for _, m := range c.monitors {
		if m.Primary {
			return m.Index
		}
	}
	if len(c.monitors) > 0 {
		return c.monitors[0].Index
	}
	return domain.MonitorPrimary
}

// rect は物理座標の矩形を、モニターの範囲に切り詰めたうえで縮小座標にする。
// 範囲外（モニターが不明・最小化などで重ならない）なら空の矩形。
func (c converter) rect(monitor int, r domain.Rect) rectBody {
	m, ok := c.monitor(monitor)
	if !ok {
		return rectBody{}
	}
	scaled, ok := m.ScaledRect(r, c.maxDim)
	if !ok {
		return rectBody{}
	}
	return rectOf(scaled)
}

// node は UI ツリーを縮小座標にし、どこかの節点が打ち切られていたかを返す。
func (c converter) node(monitor int, n domain.UINode) (uiNodeBody, bool) {
	patterns := n.Patterns
	if patterns == nil {
		patterns = []string{}
	}
	out := uiNodeBody{
		ID:            n.ID,
		Role:          n.Role,
		ControlType:   n.Role,
		Name:          n.Name,
		AutomationID:  n.AutomationID,
		ClassName:     n.ClassName,
		Patterns:      patterns,
		Offscreen:     n.Offscreen,
		ValueRedacted: n.ValueRedacted,
		Rect:          c.rect(monitor, n.Rect),
		Enabled:       n.Enabled,
	}
	if !n.ValueRedacted {
		out.Value = n.Value
	}
	truncated := n.Truncated
	if len(n.Children) > 0 {
		out.Children = make([]uiNodeBody, 0, len(n.Children))
		for _, k := range n.Children {
			child, t := c.node(monitor, k)
			out.Children = append(out.Children, child)
			truncated = truncated || t
		}
	}
	return out, truncated
}
