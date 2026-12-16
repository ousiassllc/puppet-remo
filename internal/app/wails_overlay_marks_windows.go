//go:build windows

package app

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// ライブ操作の印（丸・矢印・短い文字。FR-LV04）の Windows 実装。印 1 つにつき 1 枚のネイティブウィンドウを、操作中オーバーレイと同じスレッド
// （overlayThread）・同じ窓クラス・同じ拡張スタイルで出す。
//   - クリックスルー（WS_EX_TRANSPARENT|LAYERED）・フォーカスを奪わない（NOACTIVATE）・最前面（TOPMOST）・タスクバーに出さない（TOOLWINDOW）。
//   - SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE) で、エージェント自身のスクリーンショットにもライブ画面にも写さない。
//     設定できなければ印を 1 つも出さない（写ってしまうより出さないほうを選ぶ）。
//   - 透明は WS_EX_LAYERED + SetLayeredWindowAttributes(LWA_COLORKEY)。抜き色は markColorKey（マゼンタ）で、窓の地を抜き色で塗り、
//     図形（GDI の線・楕円・多角形。アンチエイリアスなし）と文字の札（不透明な地付き）だけを重ねる。ピクセルごとのアルファ
//     （UpdateLayeredWindow）にすると縁をなめらかにできるが、GDI の描画がアルファを持たないので、抜き色方式にした。
//   - 色は overlayColorsFor（--ink・--bone・--surface）。丸と矢の線は外側 --ink・内側 --bone の 2 色の重ね描き、矢じりは --bone の塗りに --ink の縁、
//     札は --surface の地に --ink の縁取り。明るい背景でも暗い背景でも、どちらかの色が背景と分かれる。
//   - 座標は物理ピクセル（スレッドは Per-Monitor DPI Aware V2。overlayThread.run）。配置の計算は overlay_marks_layout.go（OS 非依存・テスト済み）。
//
// 実機が要るため CI では動かない（コンパイルだけ確かめている）。実機スモーク（docs/operations/smoke-windows.md）で確認する。

var (
	overlayProcCreatePen = overlayGdi32.NewProc("CreatePen")
	overlayProcPolygon   = overlayGdi32.NewProc("Polygon")
)

// wailsMarks は WailsHost が持つ印の状態。ShowMarks・HideMarks は overlayController が marksMu で順序づけて呼ぶが、念のため mu で守る。
type wailsMarks struct {
	mu    sync.Mutex
	shown bool
}

// ShowMarks は Windows の実装。今の印の窓をすべて閉じて、marks の窓を作り直す。marks が空なら消すだけ。
// 失敗したら半端に出さずに全部閉じて、ログに残す。
func (w wailsWindows) ShowMarks(monitors []domain.Monitor, marks []domain.ScreenMark) {
	if len(monitors) == 0 || len(marks) == 0 {
		w.HideMarks()
		return
	}
	m := &w.h.marks
	m.mu.Lock()
	defer m.mu.Unlock()

	o := &w.h.overlay
	o.mu.Lock()
	err := o.ensureThread()
	th := o.th
	o.mu.Unlock()
	if err != nil {
		w.h.log.Warn("marks are not shown", "error", err)
		return
	}
	colors := overlayColorsFor(w.h.wails.Env.IsDarkMode())
	err = th.do(func() error { return th.buildMarks(monitors, marks, colors, w.h.warnMarkBounds) })
	m.shown = err == nil
	if err != nil {
		w.h.log.Warn("marks are not shown", "error", err)
	}
}

// HideMarks は Windows の実装。出している印の窓をすべて閉じる。
func (w wailsWindows) HideMarks() {
	m := &w.h.marks
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.shown {
		return
	}
	m.shown = false
	o := &w.h.overlay
	o.mu.Lock()
	th := o.th
	o.mu.Unlock()
	if th == nil {
		return
	}
	if err := th.do(func() error { th.destroyMarks(); return nil }); err != nil {
		w.h.log.Warn("marks are not closed", "error", err)
	}
}

func (h *WailsHost) warnMarkBounds(monitor int, want, got domain.Rect) {
	h.log.Warn("a mark window is not exactly where it was placed", "monitor", monitor, "want", want, "got", got)
}

// --- 以下はオーバーレイのスレッドだけが呼ぶ ---

// buildMarks は今の印の窓を閉じて、marks の窓を作る。どれか 1 枚でも作れなければ（キャプチャ除外を設定できないときを含む）、作ったものを全部閉じて失敗にする。
func (t *overlayThread) buildMarks(monitors []domain.Monitor, marks []domain.ScreenMark, colors overlayColors, warnBounds func(int, domain.Rect, domain.Rect)) error {
	t.destroyMarks()
	t.markColors = colors
	for _, g := range layoutMarks(monitors, marks, t.measureMarkText) {
		win := &overlayWin{mark: &g}
		t.marks = append(t.marks, win) // 作る前に登録する（途中で失敗しても destroyMarks が閉じられる）
		if g.Text != "" {
			win.fontFirst = createOverlayFont(overlayFontDIP, markDPI(g.DPI), w32.FW_SEMIBOLD)
			if win.fontFirst == 0 {
				t.destroyMarks()
				return errors.New("marks: CreateFontIndirect failed")
			}
		}
		if err := t.show(win, g.Bounds, 255, g.Monitor, warnBounds); err != nil {
			t.destroyMarks()
			return err
		}
	}
	return nil
}

func markDPI(dpi float64) int {
	if dpi <= 0 {
		return 96
	}
	return int(dpi)
}

func (t *overlayThread) destroyMarks() {
	for _, w := range t.marks {
		t.destroyWindow(w)
	}
	t.marks = nil
}

// measureMarkText は札の文字（SemiBold・sm 14px。モニターの DPI）の 1 行の幅と高さ（物理 px）。測れなければ 0・0。
func (t *overlayThread) measureMarkText(m domain.Monitor, text string) (int, int) {
	font := createOverlayFont(overlayFontDIP, markDPI(m.DPI), w32.FW_SEMIBOLD)
	if font == 0 {
		return 0, 0
	}
	defer w32.DeleteObject(font)
	hdc := w32.GetDC(0)
	if hdc == 0 {
		return 0, 0
	}
	defer w32.ReleaseDC(0, hdc)
	return measureOverlayText(hdc, font, text)
}

// paintMark は印の窓 w を描く: 地を抜き色で塗り、丸・矢印を 2 色の線で、札を地付きで重ねる。
func (t *overlayThread) paintMark(hdc uintptr, rc *w32.RECT, w *overlayWin) {
	g, c := w.mark, t.markColors
	key := w32.CreateSolidBrush(colorRef(markColorKey))
	w32.FillRect(hdc, rc, key)
	w32.DeleteObject(key)

	switch g.Kind {
	case domain.MarkCircle:
		hollow := w32.SelectObject(hdc, w32.GetStockObject(w32.NULL_BRUSH))
		for _, s := range []struct {
			width int
			color uint32
		}{{g.OuterW, c.Outer}, {g.InnerW, c.Inner}} {
			withMarkPen(hdc, s.width, s.color, func() {
				w32.Ellipse(hdc, int32(g.At.X-g.Radius), int32(g.At.Y-g.Radius), int32(g.At.X+g.Radius), int32(g.At.Y+g.Radius))
			})
		}
		w32.SelectObject(hdc, hollow)
	case domain.MarkArrow:
		if g.LineEnd != g.At {
			for _, s := range []struct {
				width int
				color uint32
			}{{g.OuterW, c.Outer}, {g.InnerW, c.Inner}} {
				withMarkPen(hdc, s.width, s.color, func() {
					w32.MoveToEx(hdc, g.At.X, g.At.Y, nil)
					w32.LineTo(hdc, int32(g.LineEnd.X), int32(g.LineEnd.Y))
				})
			}
		}
		fill := w32.CreateSolidBrush(c.Inner)
		oldBrush := w32.SelectObject(hdc, fill)
		pts := [3]w32.POINT{}
		for i, p := range g.Head {
			pts[i] = w32.POINT{X: int32(p.X), Y: int32(p.Y)}
		}
		withMarkPen(hdc, g.EdgeW, c.Outer, func() {
			_, _, _ = overlayProcPolygon.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
		})
		w32.SelectObject(hdc, oldBrush)
		w32.DeleteObject(fill)
	}

	if g.Text == "" || g.TextRect.Empty() {
		return
	}
	r := g.TextRect
	edge := w32.CreateSolidBrush(c.Outer)
	w32.FillRect(hdc, &w32.RECT{Left: int32(r.X), Top: int32(r.Y), Right: int32(r.X + r.W), Bottom: int32(r.Y + r.H)}, edge)
	w32.DeleteObject(edge)
	bg := w32.CreateSolidBrush(c.LabelBG)
	e := int32(g.EdgeW)
	w32.FillRect(hdc, &w32.RECT{Left: int32(r.X) + e, Top: int32(r.Y) + e, Right: int32(r.X+r.W) - e, Bottom: int32(r.Y+r.H) - e}, bg)
	w32.DeleteObject(bg)
	_, _, _ = overlayProcSetBkMode.Call(hdc, w32.TRANSPARENT)
	_, _, _ = overlayProcSetTextColor.Call(hdc, uintptr(c.LabelText))
	drawOverlayLine(hdc, w.fontFirst, g.Text, &w32.RECT{
		Left: int32(r.X + g.PadX), Top: int32(r.Y + g.PadY), Right: int32(r.X + r.W - g.PadX), Bottom: int32(r.Y + r.H - g.PadY),
	})
}

// withMarkPen は太さ width・色 color の実線のペンを選んで draw を呼び、元に戻してペンを捨てる。
func withMarkPen(hdc uintptr, width int, color uint32, draw func()) {
	pen, _, _ := overlayProcCreatePen.Call(w32.PS_SOLID, uintptr(max(width, 1)), uintptr(color))
	if pen == 0 {
		return
	}
	old := w32.SelectObject(hdc, pen)
	draw()
	w32.SelectObject(hdc, old)
	w32.DeleteObject(pen)
}
