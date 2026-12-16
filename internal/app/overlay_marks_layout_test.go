package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// ライブ操作の印（FR-LV04）の配置。「印が指す場所に出る」ことと、画面（モニター）からはみ出さないことを確かめる。

// fakeMarkMeasure は 1 文字 10 px・高さ 20 px とみなす（フォントに依存しない測り方）。
func fakeMarkMeasure(_ domain.Monitor, text string) (int, int) {
	return 10 * utf8.RuneCountInString(text), 20
}

func monitorRect(m domain.Monitor) domain.Rect {
	return domain.Rect{X: m.Origin.X, Y: m.Origin.Y, W: m.Size.W, H: m.Size.H}
}

func rectInside(inner, outer domain.Rect) bool {
	ix, iy := rectEnd(inner)
	ox, oy := rectEnd(outer)
	return inner.X >= outer.X && inner.Y >= outer.Y && ix <= ox && iy <= oy
}

func ptr(p domain.Point) *domain.Point { return &p }

// 縮小座標を Monitor.ScaledToPhysical で物理座標にした印は、オフセット・負の原点・拡大率の違うモニターでも、その物理座標を中心にした丸の窓の中に出る。
func TestOverlayMarksCircleLandsWhereTheScaledPointIs(t *testing.T) {
	const maxDim = 1280
	for name, m := range layoutMonitors() {
		t.Run(name, func(t *testing.T) {
			scaled := m.ScaledSize(maxDim)
			for _, sp := range []domain.Point{{X: 0, Y: 0}, {X: scaled.W / 2, Y: scaled.H / 2}, {X: scaled.W - 1, Y: scaled.H - 1}, {X: scaled.W / 3, Y: 5}} {
				phys, err := m.ScaledToPhysical(sp, maxDim)
				if err != nil {
					t.Fatal(err)
				}
				gs := layoutMarks([]domain.Monitor{m}, []domain.ScreenMark{{Kind: domain.MarkCircle, At: phys}}, fakeMarkMeasure)
				if len(gs) != 1 {
					t.Fatalf("scaled %+v → physical %+v: %d marks, want 1", sp, phys, len(gs))
				}
				g := gs[0]
				if got := g.AtPhysical(); got != phys {
					t.Errorf("scaled %+v: window anchor = %+v, want physical %+v", sp, got, phys)
				}
				if !monitorRect(m).Contains(phys) || !rectInside(g.Bounds, monitorRect(m)) {
					t.Errorf("scaled %+v: window %+v leaves the monitor %+v", sp, g.Bounds, monitorRect(m))
				}
				if g.Radius != overlayPx(m, markRadiusDIP) {
					t.Errorf("radius = %d, want %d (DPI-scaled)", g.Radius, overlayPx(m, markRadiusDIP))
				}
				// 丸の線の中心（At から半径 + 線の半分）が、画面の内側にある辺では窓の中に収まる（切れるのは画面の端だけ）。
				ring := domain.Rect{X: phys.X - g.Radius - g.OuterW/2, Y: phys.Y - g.Radius - g.OuterW/2, W: 2*(g.Radius+g.OuterW/2) + 1, H: 2*(g.Radius+g.OuterW/2) + 1}
				if want := rectIntersect(ring, monitorRect(m)); !rectInside(want, g.Bounds) {
					t.Errorf("scaled %+v: ring %+v is cut by the window %+v", sp, want, g.Bounds)
				}
			}
		})
	}
}

func TestOverlayMarksDropsAndLimits(t *testing.T) {
	left := domain.Monitor{Index: 0, Origin: domain.Point{X: 0, Y: 0}, Size: domain.Size{W: 1920, H: 1080}, DPI: 96}
	right := domain.Monitor{Index: 1, Origin: domain.Point{X: 1920, Y: -200}, Size: domain.Size{W: 3840, H: 2160}, DPI: 192}
	monitors := []domain.Monitor{left, right}
	circleAt := func(x, y int) domain.ScreenMark {
		return domain.ScreenMark{Kind: domain.MarkCircle, At: domain.Point{X: x, Y: y}}
	}

	t.Run("anchor outside every monitor is dropped", func(t *testing.T) {
		gs := layoutMarks(monitors, []domain.ScreenMark{
			circleAt(-1, 10), circleAt(10, 1080), circleAt(1920, -201), circleAt(5760, 0), circleAt(100, 100),
		}, fakeMarkMeasure)
		if len(gs) != 1 || gs[0].AtPhysical() != (domain.Point{X: 100, Y: 100}) {
			t.Fatalf("got %+v, want only the mark at (100,100)", gs)
		}
	})
	t.Run("the monitor holding the anchor decides the DPI scale", func(t *testing.T) {
		gs := layoutMarks(monitors, []domain.ScreenMark{circleAt(100, 100), circleAt(2000, 0)}, fakeMarkMeasure)
		if len(gs) != 2 || gs[0].Monitor != 0 || gs[1].Monitor != 1 {
			t.Fatalf("monitors = %+v", gs)
		}
		if gs[1].Radius != 2*gs[0].Radius {
			t.Errorf("radius on the 200%% monitor = %d, want twice %d", gs[1].Radius, gs[0].Radius)
		}
	})
	t.Run("at most MaxMarks, in order", func(t *testing.T) {
		var marks []domain.ScreenMark
		for i := 0; i < domain.MaxMarks+3; i++ {
			marks = append(marks, circleAt(100+i, 100))
		}
		gs := layoutMarks(monitors, marks, fakeMarkMeasure)
		if len(gs) != domain.MaxMarks || gs[domain.MaxMarks-1].AtPhysical().X != 100+domain.MaxMarks-1 {
			t.Fatalf("got %d marks, want the first %d", len(gs), domain.MaxMarks)
		}
	})
	t.Run("invalid shapes are dropped", func(t *testing.T) {
		gs := layoutMarks(monitors, []domain.ScreenMark{
			{Kind: domain.MarkArrow, At: domain.Point{X: 10, Y: 10}},                        // 先が無い
			{Kind: domain.MarkText, At: domain.Point{X: 10, Y: 10}, Text: " \t\x00 "},       // 文字が空
			{Kind: "star", At: domain.Point{X: 10, Y: 10}},                                  // 知らない種類
			{Kind: domain.MarkText, At: domain.Point{X: 10, Y: 10}, Text: "ここ"},             // これだけ出る
			{Kind: domain.MarkCircle, At: domain.Point{X: 10, Y: 10}, Text: "\x00\x01\x02"}, // 文字が空になる円は札なしで出る
		}, fakeMarkMeasure)
		if len(gs) != 2 || gs[0].Kind != domain.MarkText || gs[1].Kind != domain.MarkCircle || gs[1].Text != "" || !gs[1].TextRect.Empty() {
			t.Fatalf("got %+v", gs)
		}
	})
	t.Run("text is cleaned and cut to MaxMarkTextRunes", func(t *testing.T) {
		long := strings.Repeat("あ", domain.MaxMarkTextRunes+10)
		gs := layoutMarks(monitors, []domain.ScreenMark{{Kind: domain.MarkText, At: domain.Point{X: 800, Y: 500}, Text: "\x07" + long}}, fakeMarkMeasure)
		if len(gs) != 1 || gs[0].Text != strings.Repeat("あ", domain.MaxMarkTextRunes) {
			t.Fatalf("text = %q", gs[0].Text)
		}
	})
}

// 窓・札・矢の先は、モニターの角や端でも画面からはみ出さない。札は At の脇（丸は右・矢は矢と反対側）に置き、入らなければ反対側へ。
func TestOverlayMarksStayInsideTheMonitor(t *testing.T) {
	m := domain.Monitor{Index: 2, Origin: domain.Point{X: -2560, Y: -200}, Size: domain.Size{W: 2560, H: 1440}, DPI: 192}
	screen := monitorRect(m)
	corners := []domain.Point{
		{X: m.Origin.X, Y: m.Origin.Y}, {X: m.Origin.X + m.Size.W - 1, Y: m.Origin.Y},
		{X: m.Origin.X, Y: m.Origin.Y + m.Size.H - 1}, {X: m.Origin.X + m.Size.W - 1, Y: m.Origin.Y + m.Size.H - 1},
	}
	for _, c := range corners {
		for _, mk := range []domain.ScreenMark{
			{Kind: domain.MarkCircle, At: c, Text: "ここを押す"},
			{Kind: domain.MarkArrow, At: c, To: ptr(domain.Point{X: c.X + 9999, Y: c.Y - 9999}), Text: "これ"},
			{Kind: domain.MarkText, At: c, Text: "メニュー"},
		} {
			gs := layoutMarks([]domain.Monitor{m}, []domain.ScreenMark{mk}, fakeMarkMeasure)
			if len(gs) != 1 {
				t.Fatalf("%s at %+v dropped", mk.Kind, c)
			}
			g := gs[0]
			if !rectInside(g.Bounds, screen) {
				t.Errorf("%s at %+v: window %+v leaves the monitor %+v", mk.Kind, c, g.Bounds, screen)
			}
			if g.AtPhysical() != c {
				t.Errorf("%s at %+v: anchor moved to %+v", mk.Kind, c, g.AtPhysical())
			}
			local := domain.Rect{W: g.Bounds.W, H: g.Bounds.H}
			if !g.TextRect.Empty() && !rectInside(g.TextRect, local) {
				t.Errorf("%s at %+v: label %+v is outside its window %+v", mk.Kind, c, g.TextRect, local)
			}
			if mk.Kind == domain.MarkArrow && !screen.Contains(domain.Point{X: g.Bounds.X + g.To.X, Y: g.Bounds.Y + g.To.Y}) {
				t.Errorf("arrow tip left the monitor: %+v", g.To)
			}
		}
	}
}

func TestOverlayMarksLabelPlacement(t *testing.T) {
	m := domain.Monitor{Index: 0, Origin: domain.Point{X: 100, Y: 50}, Size: domain.Size{W: 1000, H: 600}, DPI: 96}
	at := func(g markGeometry) domain.Point { return g.AtPhysical() }
	labelRect := func(g markGeometry) domain.Rect {
		return domain.Rect{X: g.Bounds.X + g.TextRect.X, Y: g.Bounds.Y + g.TextRect.Y, W: g.TextRect.W, H: g.TextRect.H}
	}
	one := func(mk domain.ScreenMark) markGeometry {
		gs := layoutMarks([]domain.Monitor{m}, []domain.ScreenMark{mk}, fakeMarkMeasure)
		if len(gs) != 1 {
			t.Fatalf("got %d marks", len(gs))
		}
		return gs[0]
	}

	t.Run("circle label is to the right", func(t *testing.T) {
		g := one(domain.ScreenMark{Kind: domain.MarkCircle, At: domain.Point{X: 400, Y: 300}, Text: "OK"})
		if l := labelRect(g); l.X <= at(g).X+g.Radius {
			t.Errorf("label %+v overlaps the ring (center %+v, radius %d)", l, at(g), g.Radius)
		}
	})
	t.Run("circle label flips to the left at the right edge", func(t *testing.T) {
		g := one(domain.ScreenMark{Kind: domain.MarkCircle, At: domain.Point{X: 1090, Y: 300}, Text: "OK"})
		if l := labelRect(g); l.X+l.W > at(g).X-g.Radius {
			t.Errorf("label %+v should be left of the ring (center %+v)", l, at(g))
		}
	})
	t.Run("arrow label is on the side opposite to the arrow", func(t *testing.T) {
		right := one(domain.ScreenMark{Kind: domain.MarkArrow, At: domain.Point{X: 500, Y: 300}, To: ptr(domain.Point{X: 800, Y: 300}), Text: "ここ"})
		if l := labelRect(right); l.X+l.W > at(right).X {
			t.Errorf("label %+v should be left of the tail %+v for an arrow pointing right", l, at(right))
		}
		left := one(domain.ScreenMark{Kind: domain.MarkArrow, At: domain.Point{X: 500, Y: 300}, To: ptr(domain.Point{X: 200, Y: 300}), Text: "ここ"})
		if l := labelRect(left); l.X < at(left).X {
			t.Errorf("label %+v should be right of the tail %+v for an arrow pointing left", l, at(left))
		}
	})
	t.Run("text mark is centered on the anchor", func(t *testing.T) {
		g := one(domain.ScreenMark{Kind: domain.MarkText, At: domain.Point{X: 500, Y: 300}, Text: "ここ"})
		l := labelRect(g)
		if !l.Contains(at(g)) || l.X+l.W/2 != at(g).X {
			t.Errorf("label %+v is not centered on %+v", l, at(g))
		}
	})
	t.Run("a long text stays within the label width limit", func(t *testing.T) {
		g := one(domain.ScreenMark{Kind: domain.MarkText, At: domain.Point{X: 500, Y: 300}, Text: strings.Repeat("あ", domain.MaxMarkTextRunes)})
		if max := overlayLabelMaxTextWidth(m) + 2*g.PadX; g.TextRect.W > max {
			t.Errorf("label width = %d, want <= %d", g.TextRect.W, max)
		}
	})
}

func TestOverlayMarksArrowHead(t *testing.T) {
	tests := []struct {
		name           string
		from, to       domain.Point
		wantLineEnd    domain.Point
		wantW1, wantW2 domain.Point
	}{
		{"right", domain.Point{X: 0, Y: 0}, domain.Point{X: 100, Y: 0}, domain.Point{X: 86, Y: 0}, domain.Point{X: 82, Y: 9}, domain.Point{X: 82, Y: -9}},
		{"down", domain.Point{X: 0, Y: 0}, domain.Point{X: 0, Y: 100}, domain.Point{X: 0, Y: 86}, domain.Point{X: -9, Y: 82}, domain.Point{X: 9, Y: 82}},
		{"left", domain.Point{X: 100, Y: 50}, domain.Point{X: 0, Y: 50}, domain.Point{X: 14, Y: 50}, domain.Point{X: 18, Y: 41}, domain.Point{X: 18, Y: 59}},
		{"too short for a line", domain.Point{X: 0, Y: 0}, domain.Point{X: 10, Y: 0}, domain.Point{X: 0, Y: 0}, domain.Point{X: -8, Y: 9}, domain.Point{X: -8, Y: -9}},
		{"zero length points down", domain.Point{X: 5, Y: 5}, domain.Point{X: 5, Y: 5}, domain.Point{X: 5, Y: 5}, domain.Point{X: -4, Y: -13}, domain.Point{X: 14, Y: -13}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lineEnd, head := arrowHead(tt.from, tt.to, 18)
			if head[0] != tt.to {
				t.Errorf("tip = %+v, want the arrow end %+v", head[0], tt.to)
			}
			if lineEnd != tt.wantLineEnd {
				t.Errorf("lineEnd = %+v, want %+v", lineEnd, tt.wantLineEnd)
			}
			if head[1] != tt.wantW1 || head[2] != tt.wantW2 {
				t.Errorf("wings = %+v %+v, want %+v %+v", head[1], head[2], tt.wantW1, tt.wantW2)
			}
		})
	}
}

// 矢印の窓は、根元・矢の先・矢じりの両端・線の終点をすべて含み、窓の左上が原点の座標から物理座標に戻せる。矢の先がモニターの外なら寄せる。
func TestOverlayMarksArrowWindowCoversTheShape(t *testing.T) {
	m := domain.Monitor{Index: 1, Origin: domain.Point{X: 1920, Y: 0}, Size: domain.Size{W: 3840, H: 2160}, DPI: 144}
	at, to := domain.Point{X: 2500, Y: 400}, domain.Point{X: 3300, Y: 900}
	g := layoutMarks([]domain.Monitor{m}, []domain.ScreenMark{{Kind: domain.MarkArrow, At: at, To: &to}}, fakeMarkMeasure)[0]
	local := domain.Rect{W: g.Bounds.W, H: g.Bounds.H}
	for name, p := range map[string]domain.Point{"at": g.At, "to": g.To, "lineEnd": g.LineEnd, "wing1": g.Head[1], "wing2": g.Head[2]} {
		if !local.Contains(p) {
			t.Errorf("%s %+v is outside the window %+v", name, p, local)
		}
	}
	if got := (domain.Point{X: g.Bounds.X + g.To.X, Y: g.Bounds.Y + g.To.Y}); got != to {
		t.Errorf("tip in physical coordinates = %+v, want %+v", got, to)
	}

	outside := domain.Point{X: 99999, Y: 400}
	g = layoutMarks([]domain.Monitor{m}, []domain.ScreenMark{{Kind: domain.MarkArrow, At: at, To: &outside}}, fakeMarkMeasure)[0]
	if tip := (domain.Point{X: g.Bounds.X + g.To.X, Y: g.Bounds.Y + g.To.Y}); tip != (domain.Point{X: m.Origin.X + m.Size.W - 1, Y: 400}) {
		t.Errorf("tip = %+v, want it clamped to the right edge at y=400", tip)
	}
}

// 印の色は無彩色（--ink・--bone・--surface）で、抜き色（マゼンタ）と重ならない。重なると、その色の線や札が透けてしまう。
func TestOverlayMarksColorKeyIsNotAPaletteColor(t *testing.T) {
	key := colorRef(markColorKey)
	for _, dark := range []bool{false, true} {
		c := overlayColorsFor(dark)
		for name, v := range map[string]uint32{"outer": c.Outer, "inner": c.Inner, "labelBG": c.LabelBG, "labelText": c.LabelText} {
			if v == key {
				t.Errorf("dark=%v: %s collides with the color key", dark, name)
			}
		}
	}
}
