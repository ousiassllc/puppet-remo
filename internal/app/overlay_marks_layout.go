package app

import (
	"math"
	"unicode/utf8"

	"github.com/ousiassllc/puppet-remo/internal/domain"
)

// ライブ操作の印（丸・矢印・短い文字。FR-LV04）の配置。Windows ではモニターの物理座標の上に、印 1 つにつき 1 枚の透明なネイティブウィンドウを出す
// （wails_overlay_marks_windows.go）。このファイルは配置の計算だけ（OS に依存しない）。ウィンドウの描画と出し入れは Windows 側が行う。
//
// 印の座標は仮想デスクトップの物理座標（domain.ScreenMark。縮小座標からの変換は印を出す側が Monitor.ScaledToPhysical で済ませている）。
// 「印が指す場所」は At（丸の中心・矢印の根元・文字の中心）と To（矢の先）で、ここで求める窓の矩形・図形の点は、必ずその座標から逆算できる。

const (
	// 太さ・大きさは DIP（100% の DPI での px）。モニターの DPI で物理 px にする（overlayPx）。
	markRadiusDIP     = 28 // 丸の半径（線の中心まで）
	markOuterDIP      = 6  // 外側の線（--ink）の太さ。内側の線（--bone）の外へ、片側 (markOuterDIP-markInnerDIP)/2 だけはみ出して縁取りになる
	markInnerDIP      = 2  // 内側の線（--bone）の太さ
	markEdgeDIP       = 2  // 矢じり・札の縁取りの太さ
	markPadDIP        = 2  // 窓の矩形に足す余白（線の端・縁取りが切れないように）
	markHeadLenDIP    = 18 // 矢じりの長さ（先から底辺まで）
	markLabelGapDIP   = 8  // 丸・矢印の根元と文字の札の間
	markLabelPadXDIP  = 8  // 文字の札の余白
	markLabelPadYDIP  = 3
	markHeadLineShare = 0.8 // 矢の線は矢じりの長さのこの割合だけ手前で止める（先が線の太さではみ出さない）
)

// markColorKey は印のウィンドウで透明にする色（0xRRGGBB のマゼンタ）。WS_EX_LAYERED + LWA_COLORKEY で、この色のピクセルだけを抜く。
// 印の色（overlayColorsFor の --ink・--bone・--surface）は無彩色なので、この色とは重ならない。図形は GDI の塗りつぶしと線だけで描き（アンチエイリアスなし）、
// 縁が抜き色と混ざって色づくことはない。文字は不透明な札（地付き）の上にだけ描くので、文字の縁も札の地と混ざるだけで抜き色とは混ざらない。
const markColorKey = 0xff00ff

// markGeometry は印 1 つの配置。Bounds は窓の矩形（物理座標。印のあるモニターの範囲に収まる）で、それ以外の座標は窓の左上が原点。
type markGeometry struct {
	Monitor int     // 印のあるモニター（domain.Monitor.Index）
	DPI     float64 // そのモニターの DPI（札のフォントの大きさ。0 なら 96）
	Kind    domain.MarkKind
	Bounds  domain.Rect

	At      domain.Point // 丸の中心・矢の根元・文字の中心
	To      domain.Point // 矢の先（矢印のとき。モニターの範囲に収めた座標）
	LineEnd domain.Point // 矢の線の終点（矢じりの底の少し先。矢印のとき）
	Radius  int          // 丸の半径（丸のとき）
	Head    [3]domain.Point

	OuterW, InnerW, EdgeW int // 外側・内側の線と、矢じり・札の縁取りの太さ（物理 px）

	Text     string      // 札の文字（空なら札なし）
	TextRect domain.Rect // 札の矩形（縁取りと余白を含む。Text が空なら空）
	PadX     int         // 札の左右の余白
	PadY     int         // 札の上下の余白
}

// AtPhysical は At の物理座標（印の座標に戻す。テストと窓の位置合わせの確認用）。
func (g markGeometry) AtPhysical() domain.Point {
	return domain.Point{X: g.Bounds.X + g.At.X, Y: g.Bounds.Y + g.At.Y}
}

// markTextMeasure は札の文字 text を m の DPI で 1 行に描いたときの幅と高さ（物理 px。余白を含まない）を測る（Windows は GDI で測る）。
type markTextMeasure func(m domain.Monitor, text string) (w, h int)

// layoutMarks は marks を monitors の上の窓の配置にする。
//   - 先頭から domain.MaxMarks 個まで。
//   - At がどのモニターの内側にも無い印は捨てる。印のあるモニターは At を含むモニター（重なるときは先に挙げたほう）。
//   - 矢の先 To がモニターの外なら、そのモニターの範囲へ寄せる（矢の向きは保つ）。
//   - 文字は制御文字を取り、domain.MaxMarkTextRunes 文字までにする。text の印で文字が空になったものは捨てる。
//   - 窓も札もモニターの範囲に収める（札は At の脇に置き、はみ出すなら反対側へ、それでも入らなければモニターの内側へ寄せる）。
func layoutMarks(monitors []domain.Monitor, marks []domain.ScreenMark, measure markTextMeasure) []markGeometry {
	var out []markGeometry
	for _, mk := range marks {
		if len(out) >= domain.MaxMarks {
			break
		}
		m, ok := markMonitor(monitors, mk.At)
		if !ok {
			continue
		}
		text := cleanMarkText(mk.Text)
		var g markGeometry
		switch mk.Kind {
		case domain.MarkCircle:
			g = layoutCircleMark(m, mk.At, text, measure)
		case domain.MarkArrow:
			if mk.To == nil {
				continue
			}
			g = layoutArrowMark(m, mk.At, *mk.To, text, measure)
		case domain.MarkText:
			if text == "" {
				continue
			}
			g = layoutTextMark(m, mk.At, text, measure)
		default:
			continue
		}
		out = append(out, g)
	}
	return out
}

// markMonitor は p を含む最初のモニター。
func markMonitor(monitors []domain.Monitor, p domain.Point) (domain.Monitor, bool) {
	for _, m := range monitors {
		if m.ContainsPhysical(p) {
			return m, true
		}
	}
	return domain.Monitor{}, false
}

// cleanMarkText は印の文字の制御文字と前後の空白を取り、domain.MaxMarkTextRunes 文字までにする（超えた分は捨てる）。
func cleanMarkText(s string) string {
	s = cleanOverlayLine(s)
	if utf8.RuneCountInString(s) <= domain.MaxMarkTextRunes {
		return s
	}
	return string([]rune(s)[:domain.MaxMarkTextRunes])
}

// setStrokes は m の DPI での線の太さを g に入れる。
func (g *markGeometry) setStrokes(m domain.Monitor) {
	g.DPI = m.DPI
	g.OuterW = overlayPx(m, markOuterDIP)
	g.InnerW = min(overlayPx(m, markInnerDIP), g.OuterW)
	g.EdgeW = overlayPx(m, markEdgeDIP)
	g.PadX, g.PadY = overlayPx(m, markLabelPadXDIP), overlayPx(m, markLabelPadYDIP)
}

func layoutCircleMark(m domain.Monitor, at domain.Point, text string, measure markTextMeasure) markGeometry {
	g := markGeometry{Monitor: m.Index, Kind: domain.MarkCircle}
	g.setStrokes(m)
	g.Radius = overlayPx(m, markRadiusDIP)
	reach := g.Radius + g.OuterW/2 + overlayPx(m, markPadDIP)
	shape := domain.Rect{X: at.X - reach, Y: at.Y - reach, W: 2*reach + 1, H: 2*reach + 1}
	label := markLabelRect(m, &g, at, g.Radius+g.OuterW/2+overlayPx(m, markLabelGapDIP), +1, text, measure)
	g.finish(m, at, shape, label)
	return g
}

func layoutArrowMark(m domain.Monitor, at, to domain.Point, text string, measure markTextMeasure) markGeometry {
	g := markGeometry{Monitor: m.Index, Kind: domain.MarkArrow}
	g.setStrokes(m)
	to = clampToMonitor(m, to)
	lineEnd, head := arrowHead(at, to, overlayPx(m, markHeadLenDIP))
	pad := g.OuterW/2 + overlayPx(m, markPadDIP)
	shape := pointsBounds([]domain.Point{at, to, lineEnd, head[1], head[2]}, pad)
	// 文字は根元の脇で、矢の向きと反対側（矢と重ならない側）に置く。
	side := +1
	if to.X > at.X {
		side = -1
	}
	label := markLabelRect(m, &g, at, g.OuterW/2+overlayPx(m, markLabelGapDIP), side, text, measure)
	g.finish(m, at, shape, label)
	// finish が窓の原点を決めたあとで、窓の左上が原点の座標にする。
	ox, oy := g.Bounds.X, g.Bounds.Y
	g.To = domain.Point{X: to.X - ox, Y: to.Y - oy}
	g.LineEnd = domain.Point{X: lineEnd.X - ox, Y: lineEnd.Y - oy}
	for i, p := range head {
		g.Head[i] = domain.Point{X: p.X - ox, Y: p.Y - oy}
	}
	return g
}

func layoutTextMark(m domain.Monitor, at domain.Point, text string, measure markTextMeasure) markGeometry {
	g := markGeometry{Monitor: m.Index, Kind: domain.MarkText}
	g.setStrokes(m)
	// 文字だけの印は、At を札の中心にする（札を At の脇へずらさない）。
	label := markLabelRect(m, &g, at, 0, 0, text, measure)
	g.finish(m, at, label, label)
	return g
}

// finish は図形の矩形 shape と札の矩形 label（どちらも物理座標。label が空なら札なし）から、窓の矩形（モニターの範囲に収める）と、
// 窓の左上が原点の At・札の矩形を決める。
func (g *markGeometry) finish(m domain.Monitor, at domain.Point, shape, label domain.Rect) {
	box := shape
	if !label.Empty() {
		box = rectUnion(box, label)
	}
	g.Bounds = rectIntersect(box, domain.Rect{X: m.Origin.X, Y: m.Origin.Y, W: m.Size.W, H: m.Size.H})
	g.At = domain.Point{X: at.X - g.Bounds.X, Y: at.Y - g.Bounds.Y}
	if !label.Empty() {
		g.TextRect = domain.Rect{X: label.X - g.Bounds.X, Y: label.Y - g.Bounds.Y, W: label.W, H: label.H}
	}
}

// markLabelRect は at の脇に置く札の矩形（物理座標。text が空なら空の矩形）。g.Text を text にする。
// offset は at から札までの距離（水平方向）。side が +1 なら at の右、-1 なら左、0 なら at を中心にする。
// 札の幅は overlayLabelMaxTextWidth を超えない（長い文字は描画側が末尾を「…」にする）。モニターの範囲に収める。
func markLabelRect(m domain.Monitor, g *markGeometry, at domain.Point, offset, side int, text string, measure markTextMeasure) domain.Rect {
	if text == "" {
		return domain.Rect{}
	}
	g.Text = text
	tw, th := measure(m, text)
	w := min(max(tw, 0), overlayLabelMaxTextWidth(m)) + 2*g.PadX
	h := max(th, 0) + 2*g.PadY
	w, h = min(w, m.Size.W), min(h, m.Size.H)
	y := at.Y - h/2
	left, right := m.Origin.X, m.Origin.X+m.Size.W
	var x int
	switch {
	case side == 0:
		x = at.X - w/2
	case side > 0:
		x = at.X + offset
		if x+w > right { // 右に入らなければ左へ
			x = at.X - offset - w
		}
	default:
		x = at.X - offset - w
		if x < left { // 左に入らなければ右へ
			x = at.X + offset
		}
	}
	x = min(max(x, left), right-w)
	y = min(max(y, m.Origin.Y), m.Origin.Y+m.Size.H-h)
	return domain.Rect{X: x, Y: y, W: w, H: h}
}

// clampToMonitor は p をモニターの範囲（右端・下端は含まない）へ寄せる。
func clampToMonitor(m domain.Monitor, p domain.Point) domain.Point {
	return domain.Point{
		X: min(max(p.X, m.Origin.X), m.Origin.X+max(m.Size.W, 1)-1),
		Y: min(max(p.Y, m.Origin.Y), m.Origin.Y+max(m.Size.H, 1)-1),
	}
}

// arrowHead は根元 from から先 to への矢の、線の終点と矢じり（先・底の両端の 3 点。先は to）を返す。矢じりの長さは headLen（物理 px）。
// 線は矢じりの長さの markHeadLineShare 倍だけ手前で止める。矢が矢じりより短ければ線は無い（終点 = from）。
// from と to が同じなら、下向きにする（向きを決められないときの決め打ち）。
func arrowHead(from, to domain.Point, headLen int) (lineEnd domain.Point, head [3]domain.Point) {
	dx, dy := float64(to.X-from.X), float64(to.Y-from.Y)
	length := math.Hypot(dx, dy)
	ux, uy := 0.0, 1.0
	if length > 0 {
		ux, uy = dx/length, dy/length
	}
	hl := float64(headLen)
	baseX, baseY := float64(to.X)-ux*hl, float64(to.Y)-uy*hl
	half := hl / 2 // 矢じりの底辺は長さの 1 倍（開き角は約 53°）
	head = [3]domain.Point{
		to,
		{X: markRound(baseX - uy*half), Y: markRound(baseY + ux*half)},
		{X: markRound(baseX + uy*half), Y: markRound(baseY - ux*half)},
	}
	if length <= hl*markHeadLineShare {
		return from, head
	}
	return domain.Point{X: markRound(float64(to.X) - ux*hl*markHeadLineShare), Y: markRound(float64(to.Y) - uy*hl*markHeadLineShare)}, head
}

func markRound(f float64) int { return int(math.Round(f)) }

// pointsBounds は pts を囲む最小の矩形に、四方へ pad を足したもの。
func pointsBounds(pts []domain.Point, pad int) domain.Rect {
	x0, y0, x1, y1 := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
	for _, p := range pts[1:] {
		x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
	}
	return domain.Rect{X: x0 - pad, Y: y0 - pad, W: x1 - x0 + 1 + 2*pad, H: y1 - y0 + 1 + 2*pad}
}

func rectUnion(a, b domain.Rect) domain.Rect {
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return domain.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// rectIntersect は a と b の重なり。重ならなければ空の矩形。
func rectIntersect(a, b domain.Rect) domain.Rect {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return domain.Rect{}
	}
	return domain.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}
