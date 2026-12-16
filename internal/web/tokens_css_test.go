package web_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readAppCSS(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "static", "src", "css", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// S1・S2: ガイドの名前付きトークン（--r-*・--s-*・--gap-*・--pad-card*・--menu-*・--toast-*・--icon-*・--table-*）は
// app.css に定義がある。docs・コメントが名前で説明するトークン（--gap-h1・--gap-h2 など）が実在することを保証する。
func TestAppCSSDefinesTheGuideNamedTokens(t *testing.T) {
	css := readAppCSS(t)
	for _, name := range []string{
		"--r-none", "--r-sm", "--r-md", "--r-lg", "--r-xl", "--r-full",
		"--s-1", "--s-2", "--s-3", "--s-4", "--s-6", "--s-8", "--s-12", "--s-16",
		"--gap-menu", "--menu-item-h", "--menu-pad-x", "--gap-option",
		"--gap-grid", "--gap-grid-lg", "--gap-grid-dense",
		"--gap-label", "--gap-help", "--gap-field",
		"--gap-h1", "--gap-h2", "--gap-h3", "--gap-heading-body", "--gap-para",
		"--pad-card", "--pad-card-sm", "--gap-card-section", "--gap-inline",
		"--surface-sel", "--line-soft", "--r-card", "--card-edge-w",
		"--gap-section", "--gap-section-sm",
		"--bp-sm", "--bp-md", "--bp-lg", "--bp-xl",
		"--tip-pad-y", "--tip-pad-x", "--z-popup", "--sb-size", "--sb-thumb", "--sb-thumb-hover", "--sb-thumb-active",
		"--toast-h", "--icon-sm", "--icon-md", "--icon-lg", "--icon-xl",
		"--table-pad-y", "--table-pad-x", "--table-pad-y-compact", "--table-pad-x-compact",
		"--table-head-size", "--table-body-size", "--row-hover", "--table-divider",
	} {
		if !regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(name) + `:`).MatchString(css) {
			t.Errorf("app.css does not define %s", name)
		}
	}
}

// S2: ラベルと入力欄のすき間 --gap-label はガイドの 6px（#171）。--s-* のスケールには 6 が無いので px で直に持つ。
// 入力欄の上に積むラベル（<label ... block>）は、このトークン（mb-(--gap-label)）で入力欄との間をあける。mb-2（8px）などに戻ると 2px ずれるので、templ を走査して検出する。
func TestLabelGapIsSixPixelsAndLabelsUseIt(t *testing.T) {
	if css := readAppCSS(t); !regexp.MustCompile(`(?m)^\s*--gap-label:\s*6px;`).MatchString(css) {
		t.Error("app.css must define --gap-label as 6px (the guide's label-to-field gap)")
	}
	stacked := regexp.MustCompile(`<label [^>]*\bblock\b[^>]*>`)
	found := 0
	err := filepath.WalkDir(filepath.Join("..", "web"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, m := range stacked.FindAllString(line, -1) {
				found++
				if !strings.Contains(m, "mb-(--gap-label)") {
					t.Errorf("%s:%d: a stacked label (block) must use mb-(--gap-label) for the gap to its field: %s", path, i+1, m)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no stacked <label> found; the test is looking in the wrong place")
	}
}

// S1・S2: Tailwind の --radius-*・--spacing は、ガイドの名前付きトークンを var() で参照する（値の定義は 1 か所）。
func TestTailwindThemeReferencesTheNamedTokens(t *testing.T) {
	css := readAppCSS(t)
	for _, want := range []string{
		"--spacing: var(--s-1);",
		"--radius-sm: var(--r-sm);", "--radius-md: var(--r-md);", "--radius-lg: var(--r-lg);",
		"--radius-xl: var(--r-xl);", "--radius-card: var(--r-card);", "--radius-full: var(--r-full);",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css @theme must contain %q", want)
		}
	}
}

// T3・面: 文字の段（app.css の @theme）と、カードの面（--surface-sel・--line-soft・--card-edge-w）の値。表の見出しは説明の段（13px）、カードの余白 --pad-card は 22px。
// カードの枠はライトもダークも --card-edge-w: 0px（枠なし。面の色で分ける）。text-xs は @theme から外してある。
func TestAppCSSTypeScaleAndCardSurfaceTokens(t *testing.T) {
	css := readAppCSS(t)
	for _, pat := range []string{
		`(?m)^\s*--text-section:\s*1rem;`, `(?m)^\s*--text-section--line-height:\s*1\.5;`,
		`(?m)^\s*--text-item:\s*0\.9375rem;`, `(?m)^\s*--text-item--line-height:\s*1\.5;`,
		`(?m)^\s*--text-sm:\s*0\.875rem;`, `(?m)^\s*--text-sm--line-height:\s*1\.7;`,
		`(?m)^\s*--text-desc:\s*0\.8125rem;`, `(?m)^\s*--text-desc--line-height:\s*1\.6;`,
		`(?m)^\s*--text-tip:\s*0\.75rem;`,
		`(?m)^\s*--table-head-size:\s*13px;`, `(?m)^\s*--pad-card:\s*22px;`,
		`(?m)^\s*--card-edge-w:\s*0px;`,
		`(?m)^\s*--r-card:\s*var\(--r-xl\);`,
	} {
		if !regexp.MustCompile(pat).MatchString(css) {
			t.Errorf("app.css must match %s", pat)
		}
	}
	if regexp.MustCompile(`(?m)^\s*--text-(?:xs|xl|2xl|3xl):`).MatchString(css) {
		t.Error("app.css must not define --text-xs / xl / 2xl / 3xl (the type scale has no such rung)")
	}
}

// #272: 表の行（td の行間 1.5・hover は --row-hover。#283・行頭の名前は項目名の段）と字間（見出し・項目 .01em / 本文・説明 .02em / ナビ・ボタン 0）は、
// app.css のトークンで持つ。テンプレートは値（px・em・行間）を直書きせず、トークンのクラス（tracking-ui・text-item・hover:bg-(--row-hover)）で参照する。
func TestTableRowAndTrackingTokens(t *testing.T) {
	css := readAppCSS(t)
	for _, pat := range []string{
		`(?m)^\s*--table-body-leading:\s*1\.5;`,
		`(?m)^\s*--tracking-heading:\s*0\.01em;`, `(?m)^\s*--tracking-body:\s*0\.02em;`, `(?m)^\s*--tracking-ui:\s*0;`,
		`(?m)^\s*--text-page-title--letter-spacing:\s*var\(--tracking-heading\);`, `(?m)^\s*--text-section--letter-spacing:\s*var\(--tracking-heading\);`,
		`(?m)^\s*--text-item--letter-spacing:\s*var\(--tracking-heading\);`, `(?m)^\s*--text-lg--letter-spacing:\s*var\(--tracking-heading\);`,
		`(?m)^\s*--text-sm--letter-spacing:\s*var\(--tracking-body\);`, `(?m)^\s*--text-desc--letter-spacing:\s*var\(--tracking-body\);`,
		`(?m)^\s*--text-base--letter-spacing:\s*var\(--tracking-body\);`, `(?m)^\s*--text-tip--letter-spacing:\s*var\(--tracking-body\);`,
		`(?s)\btd \{\s*line-height:\s*var\(--table-body-leading\);\s*\}`,
		`(?s)body \{[^}]*letter-spacing:\s*var\(--tracking-body\);`,
		// forced-colors: hover の背景色の差は消えるので、Highlight の輪郭で示す。
		`(?s)@media \(forced-colors: active\) \{\s*tbody tr:hover \{[^}]*outline:\s*1px solid Highlight;`,
	} {
		if !regexp.MustCompile(pat).MatchString(css) {
			t.Errorf("app.css must match %s", pat)
		}
	}
	// テンプレートの表の行は --row-hover を参照し、字間・行間の値を直書きしない。ボタンとナビは tracking-ui で字間 0。
	hard := regexp.MustCompile(`\btracking-\[|\[letter-spacing:|-?[0-9.]+em\b`)
	err := fs.WalkDir(os.DirFS(filepath.Join(".")), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src := readFile(t, path)
		if strings.Contains(src, "<tr class=") && strings.Contains(src, "hover:bg-accent-soft") {
			for _, line := range strings.Split(src, "\n") {
				if strings.Contains(line, "<tr class=") && strings.Contains(line, "hover:bg-accent-soft") {
					t.Errorf("%s: 表の行の hover は hover:bg-(--row-hover)（--accent-soft ではない）: %s", path, strings.TrimSpace(line))
				}
			}
		}
		if m := hard.FindString(src); m != "" {
			t.Errorf("%s: 字間・行間を直書きしている（%q）。app.css のトークンを使う", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"atoms/button.templ":     "font-semibold tracking-ui",
		"organisms/chrome.templ": "text-item font-semibold tracking-ui",
	} {
		if !strings.Contains(readFile(t, file), want) {
			t.Errorf("%s: ボタン・ナビは %q（字間 0）", file, want)
		}
	}
}

// #282: forced-colors（ハイコントラスト）で、主ボタン（.btn-primary）・ナビの現在地（aria-current="page"）・ロゴは、システム色に置き換える。
// #285: ナビの「接続要求」件数バッジは、塗りが消えるので CanvasText の 1px の輪郭で丸を残す（現在地の行の中は HighlightText）。
// 状態チップはアイコンで区別できるので変えない。Chromium の forcedColors エミュレーションで確かめた（docs/screenshots/issue-282）。実機のハイコントラストでは確かめていない。
func TestForcedColorsPrimaryButtonNavAndLogo(t *testing.T) {
	css := readAppCSS(t)
	for _, pat := range []string{
		// 主ボタン: ButtonText の塗り・ButtonFace の字・ButtonText の 1px の輪郭。バックプレートを敷かせない（forced-color-adjust: none）。
		`(?s)@media \(forced-colors: active\) \{\s*\.btn-primary \{[^}]*forced-color-adjust:\s*none;[^}]*background:\s*ButtonText !important;[^}]*color:\s*ButtonFace !important;[^}]*border:\s*1px solid ButtonText;`,
		// ナビの現在地: Highlight の地・HighlightText の字。
		`(?s)@media \(forced-colors: active\) \{\s*#sidebar-nav \[aria-current="page"\] \{[^}]*forced-color-adjust:\s*none;[^}]*background:\s*Highlight !important;[^}]*color:\s*HighlightText !important;`,
		// 件数バッジ: CanvasText の 1px の輪郭。現在地の行（Highlight の地）の中では HighlightText。
		`(?s)@media \(forced-colors: active\) \{\s*#sidebar-nav \[data-pending-count\] \{\s*border:\s*1px solid CanvasText;\s*\}\s*#sidebar-nav \[aria-current="page"\] \[data-pending-count\] \{\s*border-color:\s*HighlightText;`,
		// ロゴ: 画像（地の板つき）は隠し、形だけのマスクを CanvasText で塗る。
		`(?s)\.brand-forced \{\s*display:\s*none;\s*\}`,
		`(?s)@media \(forced-colors: active\) \{\s*\.brand-light,\s*\.brand-dark \{\s*display:\s*none !important;`,
		`(?s)\.brand-forced \{[^}]*display:\s*block;[^}]*background-color:\s*CanvasText;`,
		`\.brand-forced-lockup \{\s*mask-image:\s*url\("/static/brand/lockup-mono\.svg"\);`,
		`\.brand-forced-symbol \{\s*mask-image:\s*url\("/static/brand/symbol-mono\.svg"\);`,
	} {
		if !regexp.MustCompile(pat).MatchString(css) {
			t.Errorf("app.css must match %s", pat)
		}
	}
	// マスクの素材は、地の板（rect）・グラデーション・色つきの塗りを持たない（形だけ。色は CSS の CanvasText が決める）。
	for _, name := range []string{"lockup-mono.svg", "symbol-mono.svg"} {
		svg := readFile(t, filepath.Join("..", "..", "static", "src", "brand", name))
		for _, bad := range []string{"<rect", "<defs", "linearGradient", "url(#", "filter="} {
			if strings.Contains(svg, bad) {
				t.Errorf("%s に %q がある（地の板・プリズムの線は除く）", name, bad)
			}
		}
		if strings.Count(svg, "<path") == 0 {
			t.Errorf("%s に形（path）が無い", name)
		}
	}
}

// S3: モーダルの影は 0 1px 2px で、色だけテーマで変える（ガイド「モーダルの影」: ライト 6%・ダーク 40%）。
// 色は --shadow-modal-color で、:root（ライト）と、ダークの 2 ブロック（[data-theme="dark"]・prefers-color-scheme）に同じ値を置く。
func TestModalShadowColorFollowsTheTheme(t *testing.T) {
	css := readAppCSS(t)
	if got := strings.Count(css, "--shadow-modal-color:"); got != 3 {
		t.Errorf("--shadow-modal-color defined %d times, want 3 (:root and the two dark blocks)", got)
	}
	for name, re := range map[string]string{
		":root (light) 6%":                        `(?s):root \{[^}]*--shadow-modal-color: rgb\(0 0 0 / 0\.06\);`,
		`[data-theme="dark"] 40%`:                 `(?s)\[data-theme="dark"\] \{[^}]*--shadow-modal-color: rgb\(0 0 0 / 0\.4\);`,
		"prefers-color-scheme: dark (system) 40%": `(?s)@media \(prefers-color-scheme: dark\) \{[^}]*--shadow-modal-color: rgb\(0 0 0 / 0\.4\);`,
	} {
		if !regexp.MustCompile(re).MatchString(css) {
			t.Errorf("--shadow-modal-color must be set in %s", name)
		}
	}
	if !strings.Contains(css, "--shadow-modal: 0 1px 2px var(--shadow-modal-color);") {
		t.Error("--shadow-modal must reference --shadow-modal-color")
	}
	if !regexp.MustCompile(`@theme inline \{[^}]*--shadow-modal:`).MatchString(css) {
		t.Error("--shadow-modal must be in @theme inline so that the utility keeps the variable")
	}
}

// C4: 状態色の枠・地はガイドの式（in srgb の 40% / 10%）で混色する名前付きの色（-line・-wash）。Tailwind の /40・/10 は in oklab になる。
func TestStatusLineAndWashColorsMixInSRGB(t *testing.T) {
	css := readAppCSS(t)
	for _, tone := range []string{"success", "warning", "danger", "info"} {
		for suffix, pct := range map[string]string{"line": "40", "wash": "10"} {
			want := "--color-" + tone + "-" + suffix + ": color-mix(in srgb, var(--" + tone + ") " + pct + "%, transparent);"
			if !strings.Contains(css, want) {
				t.Errorf("app.css must contain %q", want)
			}
		}
	}
}

// C4: 危険ボタンの枠（45%）も in srgb の名前付きの色にする（Tailwind の /45 は in oklab）。
func TestDangerButtonBorderMixesInSRGB(t *testing.T) {
	css := readAppCSS(t)
	want := "--color-danger-line-strong: color-mix(in srgb, var(--danger) 45%, transparent);"
	if !strings.Contains(css, want) {
		t.Errorf("app.css must contain %q", want)
	}
}

// C3: 離散コントロール（ボタン・チェックボックス・スライダーのつまみ）のフォーカスは 3px の --focus の実線（offset 2px）。
// --ring（--focus の 40%）の halo は背景に溶けて 3:1 に届かないので、単独の目印に使わない（ガイド「フォーカスリング」）。
func TestDiscreteControlFocusRingIsASolidFocusOutline(t *testing.T) {
	css := readAppCSS(t)
	for name, pattern := range map[string]string{
		"checkbox":     `input\[type="checkbox"\]:focus-visible \{\s*outline: 3px solid var\(--focus\);\s*outline-offset: 2px;`,
		"range thumb":  `input\[type="range"\]:focus-visible::-webkit-slider-thumb \{\s*outline: 3px solid var\(--focus\);\s*outline-offset: 2px;`,
		"range (moz)":  `input\[type="range"\]:focus-visible::-moz-range-thumb \{\s*outline: 3px solid var\(--focus\);\s*outline-offset: 2px;`,
		"button, link": `button:focus-visible,\s*\[data-ripple\]:focus-visible \{\s*outline-width: 3px;`,
	} {
		if !regexp.MustCompile(pattern).MatchString(css) {
			t.Errorf("app.css must give the %s :focus-visible a 3px solid --focus outline", name)
		}
	}
	if strings.Contains(css, "box-shadow: 0 0 0 3px var(--ring)") {
		t.Error("app.css must not use the --ring halo as the only focus indicator")
	}
}

// M1: スピナーの回転はガイドの 0.9s を :root の --spinner-duration 1 か所で持ち、.spinner はそれを参照する（独自の秒数を直書きしない）。
func TestSpinnerDurationIsOneToken(t *testing.T) {
	css := readAppCSS(t)
	if got := strings.Count(css, "--spinner-duration: 0.9s;"); got != 1 {
		t.Errorf("--spinner-duration: 0.9s defined %d times, want 1", got)
	}
	if !strings.Contains(css, "animation: motion-spin var(--spinner-duration) linear infinite;") {
		t.Error(".spinner must use var(--spinner-duration)")
	}
	if strings.Contains(css, "0.8s linear") {
		t.Error("app.css must not hard-code a spinner duration")
	}
}

// M3: スピナーなど処理中表示は reduced-motion でも維持する（ガイド Feedback 節・check-criteria M3）。
// app.css の .spinner と Lit のビューアの .spinner は、prefers-reduced-motion: reduce で回転を止めない。
func TestSpinnerKeepsSpinningUnderReducedMotion(t *testing.T) {
	stopped := regexp.MustCompile(`prefers-reduced-motion:\s*reduce\)\s*\{\s*\.spinner\s*\{[^}]*animation:\s*none`)
	viewer, err := os.ReadFile(filepath.Join("..", "..", "static", "src", "components", "screen-viewer", "remo-screen-viewer.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"app.css": readAppCSS(t), "remo-screen-viewer.ts": string(viewer)} {
		if stopped.MatchString(src) {
			t.Errorf("%s must not stop the .spinner rotation under prefers-reduced-motion", name)
		}
	}
}

// C8: 暗幕（--scrim）は大きな面なので、ダークでも純黒にせず、ライトは --ink（#050505）系 0.4、ダークはページの地 --page（#0e0e0e）系 0.6 にする。
func TestScrimIsNeverPureBlack(t *testing.T) {
	css := readAppCSS(t)
	if got := strings.Count(css, "--scrim: rgb(5 5 5 / 0.4);"); got != 1 {
		t.Errorf("light --scrim defined %d times, want 1", got)
	}
	if got := strings.Count(css, "--scrim: rgb(14 14 14 / 0.6);"); got != 2 {
		t.Errorf("dark --scrim defined %d times, want 2 ([data-theme=\"dark\"] and prefers-color-scheme)", got)
	}
	if strings.Contains(css, "--scrim: rgb(0 0 0") {
		t.Error("--scrim must not be pure black")
	}
}

// O10・#203: forced-colors（ハイコントラスト）では背景色が Canvas に置き換わり、ON の地（--accent）とチェック（--bone）が同じ色になって ON が見えなくなる。
// システムカラーは強制色でも残るので、ON の枠・地を Highlight、チェックを HighlightText にする。
func TestCheckedCheckboxSurvivesForcedColors(t *testing.T) {
	css := readAppCSS(t)
	if !regexp.MustCompile(`(?s)@media \(forced-colors: active\) \{\s*input\[type="checkbox"\]:checked \{[^}]*border-color: Highlight;[^}]*background-color: Highlight;[^}]*\}\s*input\[type="checkbox"\]:checked::before \{[^}]*background-color: HighlightText;`).MatchString(css) {
		t.Error("the checked checkbox needs Highlight / HighlightText under @media (forced-colors: active)")
	}
}

// I1・I2: チェックボックスのチェックと select の矢印は、自作の形（clip-path・グラデーション）ではなく Iconoir（check・nav-arrow-down。線 1.5・丸い端）の SVG を data URI で出す。
// select の矢印は疑似要素を持てず色を変数にできないので、線の色は --mute の値（ライト #6b6b6e・ダーク #8b8b8e）で持つ。
func TestCSSIconsAreIconoir(t *testing.T) {
	css := readAppCSS(t)
	for _, bad := range []string{"clip-path", "linear-gradient(45deg", "linear-gradient(135deg"} {
		if strings.Contains(css, bad) {
			t.Errorf("app.css must not draw icons with %s", bad)
		}
	}
	for name, pattern := range map[string]string{
		"--icon-check":         `--icon-check: url\("data:image/svg\+xml,[^"]*stroke-width='1\.5' stroke-linecap='round' stroke-linejoin='round'[^"]*d='M5 13L9 17L19 7'`,
		"--select-arrow-light": `--select-arrow-light: url\("data:image/svg\+xml,[^"]*stroke='%236b6b6e' stroke-width='1\.5'[^"]*d='M6 9L12 15L18 9'`,
		"--select-arrow-dark":  `--select-arrow-dark: url\("data:image/svg\+xml,[^"]*stroke='%238b8b8e' stroke-width='1\.5'[^"]*d='M6 9L12 15L18 9'`,
	} {
		if !regexp.MustCompile(pattern).MatchString(css) {
			t.Errorf("app.css must define %s as an Iconoir data URI", name)
		}
	}
	if !regexp.MustCompile(`input\[type="checkbox"\]::before \{[^}]*width: var\(--icon-sm\);[^}]*mask: var\(--icon-check\)`).MatchString(css) {
		t.Error("the checkbox check must be the --icon-check mask at --icon-sm")
	}
	if !regexp.MustCompile(`select \{[^}]*background-image: var\(--select-arrow\);[^}]*background-size: var\(--icon-sm\)`).MatchString(css) {
		t.Error("the select arrow must be --select-arrow at --icon-sm")
	}
	// ダークの矢印は [data-theme="dark"] と prefers-color-scheme の 2 か所で切り替える。
	if got := strings.Count(css, "--select-arrow: var(--select-arrow-dark);"); got != 2 {
		t.Errorf("--select-arrow switched to dark %d times, want 2", got)
	}
	if got := strings.Count(css, "--select-arrow: var(--select-arrow-light);"); got != 1 {
		t.Errorf("--select-arrow defaults to light %d times, want 1", got)
	}
}

// O7: フォーム部品（チェックボックス・スライダー）の無効は、入力欄・選択欄（disabled:opacity-50）と同じ opacity .5。ボタンだけ .4。
func TestFormControlsDisabledOpacityIsHalf(t *testing.T) {
	css := readAppCSS(t)
	for _, sel := range []string{`input\[type="checkbox"\]:disabled`, `input\[type="range"\]:disabled`} {
		if !regexp.MustCompile(sel + ` \{\s*opacity: 0\.5;`).MatchString(css) {
			t.Errorf("app.css must give %s opacity 0.5", sel)
		}
	}
}

// C6: --mute はライトが #6b6b6e（--bone・--surface 上で AA 4.5:1）、ダークが #8b8b8e。
// ダークの値は [data-theme="dark"] と prefers-color-scheme の 2 か所に置く。
func TestMuteTokenIsSplitByTheme(t *testing.T) {
	css := readAppCSS(t)
	if got := strings.Count(css, "--mute: #6b6b6e;"); got != 1 {
		t.Errorf("light --mute: #6b6b6e defined %d times, want 1", got)
	}
	if got := strings.Count(css, "--mute: #8b8b8e;"); got != 2 {
		t.Errorf("dark --mute: #8b8b8e defined %d times, want 2 ([data-theme=\"dark\"] and prefers-color-scheme)", got)
	}
	if !regexp.MustCompile(`(?s):root \{[^}]*--mute: #6b6b6e;`).MatchString(css) {
		t.Error("light --mute must be in :root")
	}
	if !regexp.MustCompile(`(?s)\[data-theme="dark"\] \{[^}]*--mute: #8b8b8e;`).MatchString(css) {
		t.Error("dark --mute must be in [data-theme=\"dark\"]")
	}
	if !regexp.MustCompile(`(?s):root:not\(\[data-theme="light"\]\) \{[^}]*--mute: #8b8b8e;`).MatchString(css) {
		t.Error("dark --mute must be in the prefers-color-scheme: dark :root:not([data-theme=\"light\"]) block")
	}
}

// C6: プレースホルダーは --mute（Tailwind の既定は文字色の 50% 混色）。
func TestPlaceholderUsesMuteToken(t *testing.T) {
	css := readAppCSS(t)
	if !regexp.MustCompile(`input::placeholder,\s*textarea::placeholder\s*\{\s*color: var\(--mute\);\s*opacity: 1;`).MatchString(css) {
		t.Error("app.css must set input/textarea ::placeholder to var(--mute) with opacity 1")
	}
}

// C3・C4: 入力系のフォーカスは 2px の --focus の実線（offset -1px。枠も --focus）。不正な入力欄（aria-invalid="true"）は枠が --danger のまま、
// リングだけ枠の外側（offset 1px）に出す（ガイド「フォーカスリング」）。--ring の halo だけを目印にしない。
func TestInputFocusRingIsASolidFocusOutline(t *testing.T) {
	css := readAppCSS(t)
	if !regexp.MustCompile(`textarea:focus-visible \{\s*outline: 2px solid var\(--focus\);\s*outline-offset: -1px;\s*border-color: var\(--focus\);`).MatchString(css) {
		t.Error("app.css must give inputs a 2px solid --focus outline at offset -1px with a --focus border")
	}
	if !regexp.MustCompile(`\[aria-invalid="true"\]:focus-visible\s*\{\s*border-color: var\(--danger\);\s*outline-offset: 1px;`).MatchString(css) {
		t.Error("app.css must keep the --danger border and move the ring outside (offset 1px) for [aria-invalid=\"true\"]:focus-visible")
	}
}

// M1・M5: 確認モーダルの出現は --motion-slow（280ms）・--ease-out。退出は #modal（スクラム）の data-leaving で --motion-fade-out。
func TestModalMotionUsesTheSlowBand(t *testing.T) {
	css := readAppCSS(t)
	for name, pattern := range map[string]string{
		".motion-modal-in":               `\.motion-modal-in \{\s*animation: motion-fade-in var\(--motion-slow\) var\(--ease-out\) both;`,
		".motion-modal-in[data-leaving]": `\.motion-modal-in\[data-leaving\] \{\s*animation: motion-fade-out var\(--motion-fade-out\) var\(--ease-in\) both;`,
		".motion-modal-rise-in":          `\.motion-modal-rise-in \{\s*animation: motion-rise-in var\(--motion-slow\) var\(--ease-out\) both;`,
	} {
		if !regexp.MustCompile(pattern).MatchString(css) {
			t.Errorf("app.css must define %s with the --motion-slow band", name)
		}
	}
}

// M5（#201）: モバイルナビのドロワー・スクラムと .htmx-indicator は、出現が行き先の状態（開いた・処理中）の transition、退出が既定の側の transition。
// 出現は --motion-slow（インジケーターは --motion-fade-in）・--ease-out、退出は --motion-fade-out（240ms）・--ease-in。--motion-base（ホバー用）は使わない。
func TestDrawerScrimAndIndicatorUseEnterAndExitTokens(t *testing.T) {
	css := readAppCSS(t)
	rule := func(selector string) string {
		t.Helper()
		m := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(selector) + ` \{([^}]*)\}`).FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("app.css has no rule for %s", selector)
		}
		return m[1]
	}
	collapse := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for selector, want := range map[string]string{
		".nav-drawer":                     "transition: opacity var(--motion-fade-out) var(--ease-in), transform var(--motion-fade-out) var(--ease-in), visibility 0s linear var(--motion-fade-out);",
		"body[data-nav-open] .nav-drawer": "transition: opacity var(--motion-slow) var(--ease-out), transform var(--motion-slow) var(--ease-out), visibility 0s linear 0s;",
		".nav-scrim":                      "transition: opacity var(--motion-fade-out) var(--ease-in), visibility 0s linear var(--motion-fade-out);",
		"body[data-nav-open] .nav-scrim":  "transition: opacity var(--motion-slow) var(--ease-out), visibility 0s linear 0s;",
		".htmx-indicator":                 "transition: opacity var(--motion-fade-out) var(--ease-in);",
		".htmx-request.htmx-indicator":    "transition: opacity var(--motion-fade-in) var(--ease-out);",
	} {
		if got := collapse(rule(selector)); !strings.Contains(got, want) {
			t.Errorf("%s must declare %q, got: %s", selector, want, got)
		}
	}
}

// #169: ツールチップ（atoms.Tooltip）はホバーでもキーボードのフォーカスでも出る（ガイド「ツールチップ」）。padding は --tip-pad-*、角丸は --r-sm、
// 表示の遅延はホバーだけ 400ms（フォーカスは即時）。隠れている間は visibility: hidden。
func TestTooltipShowsOnHoverAndFocusVisible(t *testing.T) {
	css := readAppCSS(t)
	rule := func(selector string) string {
		t.Helper()
		m := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(selector) + ` \{([^}]*)\}`).FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("app.css has no rule for %s", selector)
		}
		return m[1]
	}
	base := rule(".tip")
	for _, want := range []string{"visibility: hidden;", "padding: var(--tip-pad-y) var(--tip-pad-x);", "border-radius: var(--radius-sm);", "background: var(--ink);", "color: var(--bone);", "font-size: var(--text-tip);", "z-index: var(--z-dropdown);"} {
		if !strings.Contains(base, want) {
			t.Errorf(".tip lacks %q:\n%s", want, base)
		}
	}
	hover, focus := rule(".tip-host:hover > .tip"), rule(".tip-host:focus-visible > .tip")
	for name, r := range map[string]string{"hover": hover, "focus-visible": focus} {
		if !strings.Contains(r, "visibility: visible;") || !strings.Contains(r, "motion-fade-in var(--motion-fade-in)") {
			t.Errorf("tooltip on %s must become visible with the fade-in:\n%s", name, r)
		}
	}
	// forced-colors では背景が OS の色になって表の文字に重なるので、枠で区切る。
	if !regexp.MustCompile(`(?s)@media \(forced-colors: active\) \{\s*\.tip \{[^}]*border: 1px solid CanvasText;`).MatchString(css) {
		t.Error(".tip needs a CanvasText border under @media (forced-colors: active)")
	}
	if !strings.Contains(hover, "400ms") || strings.Contains(focus, "400ms") {
		t.Errorf("the 400ms show delay applies to hover only (focus is immediate):\nhover: %s\nfocus: %s", hover, focus)
	}
}

// #180・#181: ツールチップは WCAG 1.4.13 を満たす。Esc（app.ts が付ける data-tip-dismissed）で隠れ、本文は pointer-events を切らず（hoverable）、
// 出す側との隙間は ::before / ::after の橋でふさぐ。位置は出す側の真上で、入りきらなければ真下（アンカー位置指定。横にはずらさない）。左右には margin-inline で画面の端から余白を空ける。
func TestTooltipIsDismissableHoverableAndAnchoredAboveOrBelow(t *testing.T) {
	css := strings.Join(strings.Fields(readAppCSS(t)), " ")
	if regexp.MustCompile(`\.tip \{[^}]*pointer-events: none;`).MatchString(css) {
		t.Error(".tip must not set pointer-events: none (the tooltip has to stay when the pointer moves onto it: hoverable)")
	}
	for _, want := range []string{
		".tip-host[data-tip-dismissed] > .tip { visibility: hidden; }",
		".tip::before, .tip::after {",
		"@supports (position-area: top) {",
		"position-area: top;",
		"position-try-fallbacks: flip-block;",
		"justify-self: anchor-center;",
		// #181: 390 幅で画面の左右の端にぴったり付かない余白（最低でも --s-2）。
		"margin-inline: var(--s-4);",
		"anchor-scope: --tip;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css lacks %q", want)
		}
	}
	// 解除の rule は表示の rule（hover・focus-visible）より後ろに置く（同じ詳細度で、後ろが勝つ）。
	if strings.Index(css, ".tip-host[data-tip-dismissed] > .tip") < strings.Index(css, ".tip-host:focus-visible > .tip") {
		t.Error("the data-tip-dismissed rule must come after the hover / focus-visible rules")
	}
}

// S5: ブレークポイントは --bp-*（640/768/1024/1280）で、Tailwind の @theme の --breakpoint-*、app.ts の matchMedia と同じ値。
// Tailwind の既定に暗黙に頼らず、@media は var() を取れないので、同じ値を並べて書き、ここで一致を検査する。
func TestBreakpointTokensMatchTheTailwindThemeAndAppTS(t *testing.T) {
	css := readAppCSS(t)
	for name, px := range map[string]string{"sm": "640", "md": "768", "lg": "1024", "xl": "1280"} {
		for _, prefix := range []string{"--bp-", "--breakpoint-"} {
			if !regexp.MustCompile(`(?m)^\s*` + prefix + name + `:\s*` + px + `px;`).MatchString(css) {
				t.Errorf("app.css must define %s%s as %spx", prefix, name, px)
			}
		}
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "static", "src", "app", "app.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `matchMedia("(min-width: 768px)")`) {
		t.Error("app.ts must use md (--bp-md = 768px) for the desktop width")
	}
}

// O3: トーストの高さ・表示時間・端からの距離は --toast-h 40・--toast-duration 3s・--toast-offset 24px（--s-6）。
// toast.templ・chrome.templ は値を直書きせずトークンで参照し（h-(--toast-h)・bottom-(--toast-offset)）、app.ts は --toast-duration を読む。
// CSS を読めないとき（テストなど）の app.ts の既定 3000ms も、トークンの 3s と同じ値に固定する。
func TestToastTokensAreTheGuideValuesAndSyncedWithAppTS(t *testing.T) {
	css := readAppCSS(t)
	for _, want := range []string{`--toast-h: 40px;`, `--toast-duration: 3s;`, `--toast-offset: var(--s-6);`} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css must define %s", want)
		}
	}
	if !regexp.MustCompile(`(?m)^\s*--s-6:\s*24px;`).MatchString(css) {
		t.Error("--toast-offset (--s-6) must be 24px")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "static", "src", "app", "app.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`TOAST_LIFETIME_FALLBACK_MS = 3000;`, `getPropertyValue("--toast-duration")`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("app.ts must contain %q (the toast lifetime follows --toast-duration, 3s)", want)
		}
	}
}

// O4: Lit ビューアの .sourcebar・.banner の z-index は、--z-* のトークン（--z-dropdown）で書く。数値の直書き（z-index: 1）に戻さない。
func TestViewerLocalStackingUsesZTokens(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "static", "src", "components", "screen-viewer", "remo-screen-viewer.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if bare := regexp.MustCompile(`z-index:\s*[0-9]`).FindString(string(src)); bare != "" {
		t.Errorf("remo-screen-viewer.ts must not hardcode z-index (%q); use var(--z-*)", bare)
	}
	if n := strings.Count(string(src), "z-index: var(--z-dropdown);"); n != 2 {
		t.Errorf("want .sourcebar and .banner to use z-index: var(--z-dropdown), found %d", n)
	}
}

// T1・T3（#209）: 文中・値のインライン code は 1 つの書き方で、app.css の `code` ルールが決める（Mono・--accent-soft 地・--r-sm・左右 4px・
// 大きさは親に従う・文字色 --ink）。テンプレートの <code> には、チップの見た目のクラス（text-desc・px-*・py-*・bg-*・rounded-*・text-*・font-*）を付けない。
// 付けると画面ごとに大きさ・余白が分かれ、本文の中で 12px に縮む。折り返し・レイアウトのクラス（break-all・min-w-0 など）は付けてよい。
func TestInlineCodeHasOneStyleFromAppCSS(t *testing.T) {
	css := readAppCSS(t)
	rule := regexp.MustCompile(`(?s)\n\s*code\s*\{([^}]*)\}`).FindStringSubmatch(css)
	if rule == nil {
		t.Fatal("app.css must define a global `code` rule")
	}
	for _, want := range []string{
		"border-radius: var(--radius-sm);", "background-color: var(--accent-soft);", "padding-inline: var(--s-1);",
		"color: var(--ink);", "font-family: var(--font-mono);", "font-size: inherit;",
	} {
		if !strings.Contains(rule[1], want) {
			t.Errorf("app.css `code` rule lacks %q:\n%s", want, rule[1])
		}
	}

	codeOpen := regexp.MustCompile(`<code\b[^>]*>`)
	classAttr := regexp.MustCompile(`class="([^"]*)"`)
	styled := regexp.MustCompile(`^(text-(sm|desc|item|section|tip|base|lg|2xs|page-title|ink|mute)|px-|py-|p-|bg-|rounded|font-|border)`)
	found := 0
	err := filepath.WalkDir(filepath.Join("..", "web"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, tag := range codeOpen.FindAllString(line, -1) {
				found++
				m := classAttr.FindStringSubmatch(tag)
				if m == nil {
					continue
				}
				for _, c := range strings.Fields(m[1]) {
					if styled.MatchString(c) {
						t.Errorf("%s:%d: <code> must not carry the chip style %q (app.css `code` rule owns it): %s", path, i+1, c, tag)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no <code> found; the test is looking in the wrong place")
	}
}

// T1: --font-mono は JetBrains Mono を先頭に、和文のフォールバックとして Noto Sans JP を挟む（承認済みの逸脱。docs §8.4 の T の行に理由）。
func TestFontMonoKeepsTheApprovedJapaneseFallback(t *testing.T) {
	want := `--font-mono: "JetBrains Mono", "Noto Sans JP", ui-monospace, monospace;`
	if !strings.Contains(readAppCSS(t), want) {
		t.Errorf("app.css must define %s", want)
	}
}

// T1・T5: 文（日本語の文言）の中に素のまま埋めた `{ 値 }` を残さない（#205・#210・#213〜#215・#217 と同じ種類の漏れの再発防止）。
// 文中の値は、識別子（パス・ID・ターゲット名・IP・ショートカット）なら `<code>`、日時・数値・件数・バージョンなら `<span class="font-mono">` で包む。
// 値だけの要素（`<td>{ v }</td>`）は要素の class で決める別の規則なので対象外。この検査は「同じテキストノードに、`{ 値 }` と日本語・英単語の文言が一緒にある」ものを拾う。
// 包まないまま残してよいのは、値が名前・ラベル・文章そのもの（識別子でも数値でもない）の次の表だけで、1 件ごとに理由を書く。
func TestSentenceEmbeddedValuesAreWrapped(t *testing.T) {
	// キーは「ファイル名: 式」。値が人が付けた名前・ラベル・Go 側で組み立てた文言のもの。
	plain := map[string]string{
		"agent.templ: p.Provider":     "プロバイダーの製品名（OpenAI など）で、識別子ではない",
		"clients.templ: c.Approved":   "承認モードの日本語のラベル",
		"clients.templ: c.LoginName":  "利用者の名前。表の同じ列（ユーザー）も Regular",
		"requests.templ: r.LoginName": "同上",
		"dashboard.templ: v.Source":   "発動元の日本語のラベル（ホスト GUI・ホットキー）",
		"token_reveal.templ: v.Label": "利用者が付けたトークンの名前",
	}
	// Go の文（if・for・} else {・@コンポーネント・コメント）の行は、テキストノードから外す。
	goLine := regexp.MustCompile(`^(if |for |switch |case |default:|\} else|\}$|@|\{\{|//)`)
	tag := regexp.MustCompile(`<[a-zA-Z/!][^>]*>`)
	expr := regexp.MustCompile(`\{ [^{}]*\}`)
	words := regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}A-Za-z]`)
	found := 0
	used := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var body []string // templ ブロックの中の行だけ
		in := false
		for _, line := range strings.Split(string(src), "\n") {
			switch {
			case strings.HasPrefix(line, "templ "):
				in = true
			case line == "}":
				in = false
			case in && !goLine.MatchString(strings.TrimSpace(line)):
				body = append(body, line)
			default:
				if in {
					body = append(body, "<go>") // Go の行はテキストノードの区切りにする
				}
			}
		}
		text := strings.Join(body, "\n")
		prev := 0
		last := ""
		nodes := map[string]string{} // テキストノード → 直前のタグ
		var order []string
		for _, loc := range tag.FindAllStringIndex(text, -1) {
			node := text[prev:loc[0]]
			if expr.MatchString(node) {
				nodes[node] = last
				order = append(order, node)
			}
			prev, last = loc[1], text[loc[0]:loc[1]]
		}
		for _, node := range order {
			found++
			if strings.HasPrefix(nodes[node], "<title") {
				continue
			}
			if !words.MatchString(expr.ReplaceAllString(node, "")) {
				continue // 値だけ（または「 / 」「…」のような記号だけをはさむ）
			}
			for _, e := range expr.FindAllString(node, -1) {
				key := filepath.Base(path) + ": " + strings.TrimSpace(strings.Trim(e, "{}"))
				if _, ok := plain[key]; ok {
					used[key] = true
					continue
				}
				t.Errorf("%s: 文中に素のまま埋めた値 %s がある（識別子は <code>、日時・数値・件数は <span class=\"font-mono\"> で包む。名前・ラベルなら plain の表に理由つきで足す）:\n%s", path, e, strings.TrimSpace(node))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no `{ value }` text found; the test is looking in the wrong place")
	}
	for key := range plain {
		if !used[key] {
			t.Errorf("plain の表の %q は、もう文中に無い。表から外す", key)
		}
	}
}

// T1・T5（#219）: `{ }` のない、templ に直書きした文の中の識別子（実行ファイル名・ショートカット・スネークケースの API 名・`名前: 値` の引数）も `<code>` で包む。
// TestSentenceEmbeddedValuesAreWrapped は `{ 値 }` だけを見るので、直書きの識別子が取り残された（#217 の見落とし）。
// 走査するのは templ ブロックのテキストノードだけ（属性値・Go の行・`{ }` の式・`<code>` の中は外す）。FormField の hint のような Go の文字列引数は対象外。
// 包まないまま残してよいものは、`plain` の表に 1 件ずつ理由を書く。
func TestHardcodedIdentifiersInSentencesAreWrapped(t *testing.T) {
	plain := map[string]string{ // キーは「ファイル名: 識別子」。理由を値に書く
		"tasks.templ: window_id": "値（font-mono の span）に付ける項目名のラベル。「pid」と同じく Regular（#220。docs §8.4）",
	}
	goLine := regexp.MustCompile(`^(if |for |switch |case |default:|\} else|\}$|@|\{\{|//)`)
	skipped := regexp.MustCompile(`(?s)<code\b[^>]*>.*?</code>|<!--.*?-->|<[a-zA-Z/!][^>]*>|\{ [^{}]*\}`)
	identifier := regexp.MustCompile(
		`[A-Za-z0-9_-]+\.(?:exe|dll|bat|cmd|ps1|msi)\b` + // 実行ファイル名
			`|\b(?:Ctrl|Alt|Shift|Win)(?:\+[A-Za-z0-9]+)+` + // ショートカット
			`|\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b` + // launch_app・app_id のようなスネークケース
			`|\b[a-z_]+: (?:true|false)\b`) // store: false のような引数
	used := map[string]bool{}
	scanned := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var body []string
		in := false
		for _, line := range strings.Split(string(src), "\n") {
			switch {
			case strings.HasPrefix(line, "templ "):
				in = true
			case line == "}":
				in = false
			case in && !goLine.MatchString(strings.TrimSpace(line)):
				body = append(body, line)
			default:
				if in {
					body = append(body, "<go>") // Go の行は、タグをまたぐ文の区切りにする
				}
			}
		}
		// <code> の中・コメント・タグ（属性値を含む）・式を除いた、素のテキストだけを残す。
		text := skipped.ReplaceAllString(strings.Join(body, "\n"), "\x00")
		for _, node := range strings.Split(text, "\x00") {
			scanned++
			for _, id := range identifier.FindAllString(node, -1) {
				key := filepath.Base(path) + ": " + id
				if _, ok := plain[key]; ok {
					used[key] = true
					continue
				}
				t.Errorf("%s: 文中に素のまま直書きした識別子 %q がある（実行ファイル名・ショートカット・API の名前や引数は <code> で包む）:\n%s", path, id, strings.TrimSpace(node))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("no templ text scanned; the test is looking in the wrong place")
	}
	for key := range plain {
		if !used[key] {
			t.Errorf("plain の表の %q は、もう文中に無い。表から外す", key)
		}
	}
}

// darkBlocks は app.css のダークの値を置く 2 か所（[data-theme="dark"] と prefers-color-scheme: dark の :root:not([data-theme="light"])）の本文。
func darkBlocks(t *testing.T, css string) []string {
	t.Helper()
	var out []string
	for _, head := range []string{"\n[data-theme=\"dark\"] {", "\n  :root:not([data-theme=\"light\"]) {"} {
		start := strings.Index(css, head)
		if start < 0 {
			t.Fatalf("app.css lacks the dark block %q", strings.TrimSpace(head))
		}
		end := strings.Index(css[start:], "}")
		out = append(out, css[start:start+end])
	}
	return out
}

// C8・C9・C13: ダークの値はガイドの最新版（地 --page #0e0e0e・--bone #141413・--surface #1c1c1a・--surface-sel と --accent-soft #2a2a2a・--row-hover #262624・
// ソフトガラスと不透明の縁・ハイライトのトークン）。2 か所（data-theme と prefers-color-scheme）に同じ値を置く。ライトは変えない（--page は --bone と同じ）。
func TestDarkTokensFollowTheGuide(t *testing.T) {
	css := readAppCSS(t)
	want := []string{
		"--page: #0e0e0e;", "--bone: #141413;", "--surface: #1c1c1a;", "--surface-sel: #2a2a2a;", "--accent-soft: #2a2a2a;", "--row-hover: #262624;",
		"--surface-border: rgb(255 255 255 / 0.08);", "--surface-highlight: rgb(255 255 255 / 0.04);",
		"--surface-soft: rgb(20 20 18 / 0.55);", "--surface-soft-border: rgb(255 255 255 / 0.1);", "--surface-soft-highlight: rgb(255 255 255 / 0.05);",
	}
	for i, block := range darkBlocks(t, css) {
		for _, w := range want {
			if !strings.Contains(block, w) {
				t.Errorf("dark block #%d lacks %q", i+1, w)
			}
		}
		for _, old := range []string{"#050505", "#141414", "#1e1e21"} {
			if strings.Contains(block, old) {
				t.Errorf("dark block #%d still has the old value %s", i+1, old)
			}
		}
	}
	root := css[strings.Index(css, "\n:root {"):strings.Index(css, "\n[data-theme=\"dark\"] {")]
	for _, w := range []string{"--bone: #f5f5f4;", "--page: var(--bone);", "--surface: #ffffff;", "--surface-sel: #ebebea;", "--row-hover: #f5f5f4;", "--accent-soft: #e7e7e5;"} {
		if !strings.Contains(root, w) {
			t.Errorf("light :root must keep %q (the light look does not change)", w)
		}
	}
	for _, name := range []string{"--surface-border", "--surface-highlight", "--surface-soft", "--surface-soft-border", "--surface-soft-highlight"} {
		if strings.Contains(root, name+":") {
			t.Errorf("%s is dark-only; light :root must not define it", name)
		}
	}
	if strings.Contains(css, "#000000") || regexp.MustCompile(`(?i)(?:#000|rgb\(0 0 0\))[;)\s]`).MatchString(strings.Join(darkBlocks(t, css), "")) {
		t.Error("app.css must not use #000 for a surface or ground")
	}
}

// C10・C13: ダークの面の三段（浮かぶガラス・ソフトガラス・不透明）は app.css の @utility 3 つに 1 か所ずつ定義し、値はガイドのとおり。
// backdrop-filter 非対応は @supports not で不透明の --surface ＋ --surface-border ＋ --surface-highlight に落とす。
func TestDarkSurfaceUtilitiesFollowTheGuide(t *testing.T) {
	css := readAppCSS(t)
	utility := func(name string) string {
		t.Helper()
		start := strings.Index(css, "@utility "+name+" {")
		if start < 0 {
			t.Fatalf("app.css lacks @utility %s", name)
		}
		end := strings.Index(css[start:], "\n}\n")
		return css[start : start+end]
	}
	glass := utility("glass")
	for _, w := range []string{
		"background: rgba(20, 20, 18, 0.42);", "backdrop-filter: blur(28px) saturate(1.7);", "-webkit-backdrop-filter: blur(28px) saturate(1.7);",
		"border: 1px solid rgba(255, 255, 255, 0.18);", "inset 0 1px 0 rgba(255, 255, 255, 0.28),", "0 12px 32px rgba(0, 0, 0, 0.35);",
	} {
		if !strings.Contains(glass, w) {
			t.Errorf("@utility glass lacks %q", w)
		}
	}
	soft := utility("soft-glass")
	for _, w := range []string{
		"background: var(--surface-soft);", "backdrop-filter: blur(20px) saturate(1.4);", "-webkit-backdrop-filter: blur(20px) saturate(1.4);",
		"border-width: 1px;", "border-color: var(--surface-soft-border);", "box-shadow: inset 0 1px 0 var(--surface-soft-highlight);",
	} {
		if !strings.Contains(soft, w) {
			t.Errorf("@utility soft-glass lacks %q", w)
		}
	}
	if strings.Contains(soft, "0 12px") {
		t.Error("soft-glass has no drop shadow (only the floating glass does)")
	}
	// S4（#298）: border のショートハンドは border-style を solid に戻し、空状態の破線（border-dashed）がダークで実線になる。
	if regexp.MustCompile(`(?m)^\s*border:`).MatchString(soft) {
		t.Error("soft-glass must not use the border shorthand (it resets border-style; the dashed empty state would turn solid in dark)")
	}
	opaque := utility("opaque-surface")
	for _, w := range []string{"background: var(--surface);", "border: 1px solid var(--surface-border);", "box-shadow: inset 0 1px 0 var(--surface-highlight);"} {
		if !strings.Contains(opaque, w) {
			t.Errorf("@utility opaque-surface lacks %q", w)
		}
	}
	for name, body := range map[string]string{"glass": glass, "soft-glass": soft} {
		for _, w := range []string{"@supports not (backdrop-filter: blur(1px)) {", "background: var(--surface);", "border-color: var(--surface-border);", "box-shadow: inset 0 1px 0 var(--surface-highlight);"} {
			if !strings.Contains(body[strings.Index(body, "@supports"):], w) {
				t.Errorf("@utility %s: the @supports fallback lacks %q", name, w)
			}
		}
	}
	// dark: は data-theme="dark" の明示と、prefers-color-scheme: dark（data-theme="light" の明示を除く）の 2 か所に当てる。
	if !strings.Contains(css, `&:where([data-theme="dark"], [data-theme="dark"] *)`) || !strings.Contains(css, `&:where(:root:not([data-theme="light"]) *)`) {
		t.Error("@custom-variant dark must cover data-theme=dark and prefers-color-scheme: dark (unless data-theme=light)")
	}
}

// blend は rgba(fg, α) を bg の上に重ねた合成後の #rrggbb（sRGB。CSS の合成と同じ）。
func blend(t *testing.T, fg string, alpha float64, bg string) string {
	t.Helper()
	return mixHex(t, fg, bg, alpha)
}

// C13: ソフトガラス（--surface-soft rgba(20,20,18,.55)）の上の文字は、地の光のいちばん明るいところ（右上の光の中心 #212121）の上の合成後の背景で --ink 7:1・--mute 4.5:1 以上。
// 実測（Chromium・ダーク）も同じ値: 光の中心 #212121 → 合成 #1a1a19 で --ink 17.4:1・--mute 5.1:1、インクの上 #0e0e0e → #111110 で 18.9:1・5.6:1。
// 選択行 --surface-sel #2a2a2a の上の --mute-on-soft は 5.24:1。--ink は 7:1 を大きく超えるので、--mute 4.5:1 が効く条件。
func TestSoftGlassKeepsInkAndMuteReadable(t *testing.T) {
	css := readAppCSS(t)
	block := `[data-theme="dark"]`
	ink, mute := themeToken(t, css, block, "--ink"), themeToken(t, css, block, "--mute")
	for _, tt := range []struct {
		name, ground string
		ink, mute    float64
	}{
		{"光の中心", "#212121", 17.4, 5.1},
		{"インクの上", themeToken(t, css, block, "--page"), 18.8, 5.5},
	} {
		onSoft := blend(t, "#141412", 0.55, tt.ground)
		if got := contrast(t, ink, onSoft); got < 7 || got < tt.ink {
			t.Errorf("%s: ソフトガラス（%s）の上の --ink のコントラスト比 %.2f が 7:1（実測 %.1f）に届かない", tt.name, onSoft, got, tt.ink)
		}
		if got := contrast(t, mute, onSoft); got < 4.5 || got < tt.mute {
			t.Errorf("%s: ソフトガラス（%s）の上の --mute のコントラスト比 %.2f が 4.5:1（実測 %.1f）に届かない", tt.name, onSoft, got, tt.mute)
		}
	}
	muteOnSoft := mixHex(t, mute, ink, 0.85)
	if got := contrast(t, muteOnSoft, themeToken(t, css, block, "--surface-sel")); got < 5.2 {
		t.Errorf("--mute-on-soft (%s) on --surface-sel = %.2f, want >= 5.24", muteOnSoft, got)
	}
}

// C9: ダークのページの地の 5 枚（光 2・フェード 2・粒）は、固定のコンテナ 1 つ（.page-glow）にまとめ、3 つの外枠（GUI・Dialog・Remote）が <body> の最初の子として置く。
// コンテナは pointer-events: none で、z-index: -1 にしない。ライトには出さない（display: none）。値はガイドのとおり。
func TestPageGlowIsPlacedInEveryLayout(t *testing.T) {
	css := readAppCSS(t)
	for _, w := range []string{
		"top: -33%;", "right: -25%;", "width: 120vh;", "opacity: 0.18;", "rgba(245, 245, 244, 0.45), transparent 60%",
		"bottom: -33%;", "left: -25%;", "width: 100vh;", "opacity: 0.1;", "rgba(245, 245, 244, 0.4), transparent 65%",
		"filter: blur(64px);", "rgba(14, 14, 14, 0.85), transparent", "rgba(14, 14, 14, 0.9), transparent",
		"baseFrequency='0.9'", "numOctaves='2'", "stitchTiles='stitch'", "mix-blend-mode: overlay;", "opacity: 0.13;", "background-size: 160px 160px;",
		"position: fixed;", "pointer-events: none;", "background-color: var(--page);",
	} {
		if !strings.Contains(css, w) {
			t.Errorf("app.css lacks %q (the dark page ground)", w)
		}
	}
	glow := css[strings.Index(css, "  .page-glow {"):strings.Index(css, "  .page-glow > span {")]
	if strings.Contains(glow, "z-index") || !strings.Contains(glow, "display: none;") {
		t.Errorf(".page-glow must be hidden in light and must not use z-index (-1 hides it behind the body background):\n%s", glow)
	}
	// 粒の overlay はコンテナの中の下地と混ざる。コンテナ自身に --page の地が無いと白のまま乗り、光の当たらない所が #191919 前後に浮く（body の地は文脈の外で効かない）。
	if !strings.Contains(glow, "background-color: var(--page);") {
		t.Errorf(".page-glow must carry the --page ground itself so the grain's overlay blends with #0e0e0e, not with transparent:\n%s", glow)
	}
	src := readFile(t, "layout/gui.templ") + readFile(t, "layout/remote.templ")
	if got := strings.Count(src, "@pageGlow()"); got != 3 {
		t.Errorf("layout.GUI・Dialog・Remote must each place @pageGlow() (found %d, want 3)", got)
	}
	for _, file := range []string{"layout/gui.templ", "layout/remote.templ"} {
		if strings.Contains(readFile(t, file), `class="min-h-screen bg-bone`) {
			t.Errorf("%s: <body> must use bg-page", file)
		}
	}
}

// O12（#296）: エンジン取得の <progress> は OS・ブラウザ標準の見た目にしない。app.css が高さ 6・--r-full・トラック --accent-soft・充填 --accent で描き
// （CSP でインライン style は使えない）、forced-colors では充填を Highlight にする。Blink・WebKit と Firefox の疑似要素はルールを分けて書く。
func TestAppCSSStylesTheProgressBar(t *testing.T) {
	css := readAppCSS(t)
	for _, pat := range []string{
		`(?s)\n  progress \{[^}]*appearance:\s*none;[^}]*height:\s*6px;[^}]*border-radius:\s*var\(--r-full\);[^}]*background:\s*var\(--accent-soft\);`,
		`(?s)progress::-webkit-progress-bar \{[^}]*background:\s*var\(--accent-soft\);`,
		`(?s)progress::-webkit-progress-value \{[^}]*background:\s*var\(--accent\);`,
		`(?s)progress::-moz-progress-bar \{[^}]*background:\s*var\(--accent\);`,
		`(?s)@media \(forced-colors: active\) \{\s*progress \{[^}]*border:\s*1px solid CanvasText;`,
		`(?s)@media \(forced-colors: active\) \{[^@]*progress::-webkit-progress-value \{[^}]*background:\s*Highlight;`,
		`(?s)@media \(forced-colors: active\) \{[^@]*progress::-moz-progress-bar \{[^}]*background:\s*Highlight;`,
	} {
		if !regexp.MustCompile(pat).MatchString(css) {
			t.Errorf("app.css must match %s", pat)
		}
	}
}
