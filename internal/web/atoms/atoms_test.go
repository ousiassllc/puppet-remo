package atoms_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"github.com/ousiassllc/puppet-remo/internal/web/atoms"
	"github.com/ousiassllc/puppet-remo/internal/web/molecules"
	"github.com/ousiassllc/puppet-remo/internal/web/view"
	"github.com/ousiassllc/puppet-remo/internal/web/webtest"
)

func has(t *testing.T, out string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in:\n%s", s, out)
		}
	}
}

func hasNot(t *testing.T, out string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(out, s) {
			t.Errorf("unexpected %q in:\n%s", s, out)
		}
	}
}

// デザインガイド（C2）: Tailwind の既定のパレット（slate・indigo など）と鮮やかな原色を出さない。トークンだけを使う。
func TestAtomsUseOnlyDesignTokens(t *testing.T) {
	outs := []string{
		webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "a", Variant: atoms.ButtonPrimary})),
		webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "a", Variant: atoms.ButtonDanger})),
		webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "a", Variant: atoms.ButtonSecondary})),
		webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "a", Variant: atoms.ButtonGhost})),
		webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n", Invalid: true})),
		webtest.Render(t, atoms.Select("s", "s", nil)),
		webtest.Render(t, atoms.Checkbox("c", "c", true)),
		webtest.Render(t, atoms.Badge(atoms.BadgeOK, "ok")),
		webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: atoms.AlertDanger, Heading: "h", Message: "m"})),
		webtest.Render(t, atoms.Toast(view.Toast{Message: "m"})),
		webtest.Render(t, atoms.Spinner("sp")),
	}
	for _, out := range outs {
		hasNot(t, out, "slate-", "indigo-", "emerald-", "amber-", "rose-", "red-", "bg-white", "text-white", "bg-black", "ring-", "outline-none", "shadow-sm")
		webtest.AssertCSPCompliantHTML(t, out)
	}
}

// 状態はアイコン + 文言 + 状態色で伝える（色だけにしない）。中立のバッジ（状態の中立 BadgeNeutral・状態でない BadgeLabel）にはアイコンを付けない。
func TestBadgeShowsAStateIconExceptNeutral(t *testing.T) {
	for tone, color := range map[atoms.BadgeTone]string{atoms.BadgeOK: "success", atoms.BadgeWarn: "warning", atoms.BadgeDanger: "danger"} {
		out := webtest.Render(t, atoms.Badge(tone, "状態"))
		has(t, out, "<svg", `aria-hidden="true"`, "text-"+color, "border-"+color+"-line", "状態")
		if !strings.HasSuffix(strings.TrimSpace(strings.TrimSuffix(out, "</span>")), "状態") {
			t.Errorf("the text must follow the icon: %s", out)
		}
	}
	for tone, c := range map[atoms.BadgeTone]string{atoms.BadgeNeutral: "text-mute-on-soft", atoms.BadgeLabel: "text-ink"} {
		out := webtest.Render(t, atoms.Badge(tone, "MCP"))
		hasNot(t, out, "<svg")
		has(t, out, "MCP", c, "border-border", "bg-accent-soft", "text-desc")
	}
}

// 中立のバッジは 2 つに分ける（C4）: 状態の中立（空き・無効・最小化。ガイドの中立の「下書き」）は --mute 系の文字（--bone・行ホバーの --accent-soft 上で
// AA に届くよう --mute-on-soft）、状態でない表示（種別・経路・件数。ガイドに規定が無い）は --ink。互いの色を持たない。
func TestNeutralBadgeSeparatesStateFromLabel(t *testing.T) {
	state := webtest.Render(t, atoms.Badge(atoms.BadgeNeutral, "空き"))
	hasNot(t, state, "text-ink")
	label := webtest.Render(t, atoms.Badge(atoms.BadgeLabel, "MCP"))
	hasNot(t, label, "text-mute")
}

// インラインアラート: 4 種（お知らせ・成功・注意・エラー）の見出し・本文・アイコン。地は --surface-sel・枠なし（エラーだけ --danger-line の 1px）。
// 状態色は先頭のアイコンだけに使う（地・枠・文字は状態色にしない）。閉じるボタンは Dismissible のときだけ。
func TestAlertTonesIconsAndDismiss(t *testing.T) {
	for tone, color := range map[atoms.AlertTone]string{atoms.AlertInfo: "info", atoms.AlertSuccess: "success", atoms.AlertWarning: "warning", atoms.AlertDanger: "danger"} {
		out := webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: tone, Code: "conflict", Heading: "見出し", Message: "本文"}))
		has(t, out, `role="alert"`, `data-error-code="conflict"`, `data-alert-tone="`+string(tone)+`"`, "bg-surface-sel", "text-ink", `<span class="flex h-6 shrink-0 items-center text-`+color+`">`, "<svg", "見出し", "本文", `<p class="mt-2 text-ink" data-alert-message>`)
		hasNot(t, out, "data-clear", "bg-"+color+"-wash", "border-"+color+"-line-strong")
		if tone == atoms.AlertDanger {
			has(t, out, "border border-danger-line")
		} else {
			hasNot(t, out, "border")
		}
		// 通知の帯は --r-card（16）。Notice と角を揃える（S1）。
		has(t, out, "rounded-card")
		hasNot(t, out, "rounded-lg", "rounded-md")
	}
	out := webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: atoms.AlertDanger, Heading: "h", Message: "m", Dismissible: true}))
	has(t, out, `data-clear="#alert-root"`, `aria-label="閉じる"`, "data-ripple")
	// 閉じるボタンはゴースト（アイコン）ボタン: 32px の正方形・ピル（--r-full。#295）・ホバーで --bone 地（--surface-sel の上で --accent-soft は差が出ない）。
	has(t, out, "size-8", "hover:bg-bone", "rounded-full")
	hasNot(t, out, "rounded-md", "data-error-code")
	// 雛形（app.ts が複製する）は role を持たない（ページに常に置くので、常時のエラーに見えないようにする）。
	tmpl := webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: atoms.AlertDanger, Heading: "h", Template: true}))
	hasNot(t, tmpl, `role="alert"`)
}

// 題なしのインラインアラート: Alert と同形（--surface-sel 地・--r-card・枠なし。エラーだけ --danger-line の 1px）。左の線は持たない。アイコンは状態色・本文は ink。
// 見出しと閉じるボタンは持たず、role などは attrs で渡す。
func TestNoticeTonesIconsAndBody(t *testing.T) {
	for tone, color := range map[atoms.AlertTone]string{atoms.AlertInfo: "info", atoms.AlertSuccess: "success", atoms.AlertWarning: "warning", atoms.AlertDanger: "danger"} {
		body := templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, "本文")
			return err
		})
		var sb strings.Builder
		if err := atoms.Notice(tone, atoms.Attrs{"role": "note", "data-notice": "n"}).Render(templ.WithChildren(context.Background(), body), &sb); err != nil {
			t.Fatal(err)
		}
		out := sb.String()
		has(t, out, `role="note"`, `data-notice="n"`, "bg-surface-sel", "rounded-card", "px-4 py-3", "text-"+color, "<svg", "text-sm text-ink", `class="min-w-0 flex-1 space-y-2"`, ">本文</div>")
		hasNot(t, out, "<h3", "<button", "text-xs", "border-l-", "border-border", "bg-surface ", "bg-"+color+"-wash")
		if tone == atoms.AlertDanger {
			has(t, out, "border border-danger-line")
		} else {
			hasNot(t, out, "border")
		}
		webtest.AssertCSPCompliantHTML(t, out)
	}
}

// 操作の結果として現れる Notice は Alert・FormField のエラーと同じフェードイン（M5）。常設の Notice は静かなまま。
func TestNoticeAnimatedRisesInOnlyWhenAsked(t *testing.T) {
	body := templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "本文")
		return err
	})
	render := func(c templ.Component) string {
		var sb strings.Builder
		if err := c.Render(templ.WithChildren(context.Background(), body), &sb); err != nil {
			t.Fatal(err)
		}
		return sb.String()
	}
	attrs := atoms.Attrs{"role": "alert", "data-notice": "n"}
	animated := render(atoms.NoticeAnimated(atoms.AlertDanger, attrs))
	has(t, animated, `class="motion-rise-in flex items-start gap-3`, `role="alert"`, `data-notice="n"`, "border-danger-line", "text-danger", "<svg", ">本文</div>")
	hasNot(t, animated, "border-l-")
	hasNot(t, render(atoms.Notice(atoms.AlertDanger, attrs)), "motion-")
}

// トースト: 完了の短い通知。ピル・インク地・role や閉じるボタンは持たない（3 秒で自動消去）。エラーの表示には使わない。
// 高さは --toast-h（40）で、長い文でも折り返さず 1 行（truncate）。min-h・py での可変にしない（O3）。
func TestToastIsAShortInkPill(t *testing.T) {
	out := webtest.Render(t, atoms.Toast(view.Toast{Message: "保存しました。"}))
	has(t, out, "data-toast", "rounded-full", "bg-ink", "text-bone", "h-(--toast-h)", `<span class="min-w-0 truncate">保存しました。</span>`)
	hasNot(t, out, "data-toast-dismiss", "data-toast-level", "data-error-code", "<button", "min-h-10", "py-2")
}

// ボタン: 4 種（主・サブ・ゴースト・危険）。ピル（rounded-full）・SemiBold・disabled は opacity .4・高さ 40・item 15（小は 32・sm 14）。押下のリップルの対象。
// 危険は塗りでなく、透明地・--danger の文字・--danger 45% の枠（in srgb の --color-danger-line-strong。O7。主より弱い見た目）。
func TestButtonVariantsAndSizes(t *testing.T) {
	for v, want := range map[atoms.ButtonVariant]string{
		atoms.ButtonPrimary: "btn-primary bg-accent text-bone", atoms.ButtonDanger: "border border-danger-line-strong bg-transparent text-danger hover:bg-danger-wash",
		atoms.ButtonSecondary: "border border-border", atoms.ButtonGhost: "bg-transparent text-ink",
	} {
		out := webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "操作", Variant: v}))
		has(t, out, want, "font-semibold", "disabled:opacity-40", "rounded-full", "h-10", "text-item", "data-ripple", "motion-hover")
		hasNot(t, out, "rounded-md", "text-base")
		hasNot(t, out, "font-medium", "disabled:opacity-50")
		hasNot(t, out, "bg-danger text-bone", "danger/45", "danger/10")
	}
	small := webtest.Render(t, atoms.Button(atoms.ButtonProps{Label: "操作", Small: true}))
	has(t, small, "h-8", "text-sm", "rounded-full")
	hasNot(t, small, "h-10")
}

// フォームの入力: 高さ 40・--r-md・1px の --border・--surface 地・影なし・本文と同じ sm 14（640px 未満だけ 16。iOS の自動拡大を防ぐ。T3・#294）。不正なときは --danger の枠。
func TestFieldsFollowTheFormSpec(t *testing.T) {
	ok := webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n"}))
	has(t, ok, "h-10", "rounded-md", "border-border", "bg-surface", "text-sm", "max-sm:text-base")
	hasNot(t, ok, "shadow", "border-danger", " text-base")
	bad := webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n", Invalid: true}))
	has(t, bad, "border-danger", `aria-invalid`)
	area := webtest.Render(t, atoms.Textarea(atoms.TextareaProps{ID: "t", Name: "t"}))
	has(t, area, "py-2", "rounded-md", "text-sm", "max-sm:text-base")
	hasNot(t, area, "h-10", " text-base")
	// 無効（disabled）の見た目は opacity .5（O7）。入力・複数行・選択・秘密の入力が同じ指定を共有する。
	sel := webtest.Render(t, atoms.Select("s", "s", []atoms.SelectOption{{Value: "a", Label: "A"}}))
	for _, out := range []string{ok, area, sel} {
		has(t, out, "disabled:opacity-50", "disabled:cursor-not-allowed", "max-sm:text-base")
	}
}

// 選択欄も、不正なときは --danger の枠と aria-invalid を出す（入力欄と同じ）。Select（エラーを持たない欄）は出さない。
func TestSelectShowsInvalidState(t *testing.T) {
	opts := []atoms.SelectOption{{Value: "a", Label: "A"}}
	bad := webtest.Render(t, atoms.SelectWith(atoms.SelectProps{ID: "s", Name: "s", Options: opts, Invalid: true}))
	has(t, bad, "border-danger", `aria-invalid`, `<option value="a">A</option>`)
	for _, out := range []string{webtest.Render(t, atoms.Select("s", "s", opts)), webtest.Render(t, atoms.SelectWith(atoms.SelectProps{ID: "s", Name: "s", Options: opts}))} {
		has(t, out, "border-border")
		hasNot(t, out, "border-danger", "aria-invalid")
	}
}

func renderIn(t *testing.T, ctx context.Context, c templ.Component) string {
	t.Helper()
	var sb strings.Builder
	if err := c.Render(ctx, &sb); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// チェックボックスも、不正なときだけ aria-invalid を出し、WithDescribedBy で伝えられた id が一致するときだけ aria-describedby を出す。
func TestCheckboxShowsInvalidAndDescribedBy(t *testing.T) {
	p := atoms.CheckboxProps{ID: "c", Name: "c", Invalid: true}
	bad := webtest.Render(t, atoms.CheckboxWith(p))
	has(t, bad, `aria-invalid`)
	hasNot(t, bad, "aria-describedby")

	ctx := atoms.WithDescribedBy(context.Background(), "c", "c-error")
	described := renderIn(t, ctx, atoms.CheckboxWith(p))
	has(t, described, `aria-invalid`, `aria-describedby="c-error"`)
	other := renderIn(t, atoms.WithDescribedBy(context.Background(), "x", "x-error"), atoms.CheckboxWith(p))
	hasNot(t, other, "aria-describedby")

	for _, out := range []string{webtest.Render(t, atoms.Checkbox("c", "c", true)), webtest.Render(t, atoms.CheckboxWith(atoms.CheckboxProps{ID: "c", Name: "c"}))} {
		hasNot(t, out, "aria-invalid", "aria-describedby")
	}
}

// 読み取り専用の --bone 地は readonly 属性のある要素だけ。:read-only は select・range にも一致するので使わない（使うと select の地が変わる）。
func TestReadonlyBackgroundNeedsTheReadonlyAttribute(t *testing.T) {
	ok := webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n"}))
	sel := webtest.Render(t, atoms.Select("s", "s", nil))
	area := webtest.Render(t, atoms.Textarea(atoms.TextareaProps{ID: "t", Name: "t"}))
	for _, out := range []string{ok, sel, area} {
		has(t, out, "[&amp;[readonly]]:bg-bone", "bg-surface")
		hasNot(t, out, "read-only:")
	}
	// 選択欄は標準の矢印を消す（app.css の select）ので、矢印の分の右 padding を --s-8（32）で持つ（36 の pr-9 は --s-* に無い）。
	has(t, sel, "pr-(--s-8)")
	hasNot(t, sel, "pr-9")
}

// スライダー（P1）: 1 行入力欄の枠（高さ・border・背景・padding）を持たず、幅いっぱいに置く。
func TestRangeHasNoFieldFrame(t *testing.T) {
	out := webtest.Render(t, atoms.Range(atoms.RangeProps{ID: "r", Name: "r", Value: "70", Invalid: true, Attrs: atoms.Attrs{"min": "1", "max": "100"}}))
	has(t, out, `type="range"`, `value="70"`, `min="1"`, `max="100"`, "w-full", "aria-invalid")
	hasNot(t, out, "h-10", "border", "bg-surface", "px-3", "rounded-md")
	webtest.AssertCSPCompliantHTML(t, out)
}

// アイコン: Iconoir の SVG（currentColor・線 1.5）。サイズは sm 16 / md 20 / lg 24 / xl 32。装飾なので読み上げない。
func TestIconIsAnIconoirSVG(t *testing.T) {
	for size, class := range map[atoms.IconSize]string{atoms.IconSM: "size-4", atoms.IconMD: "size-5", atoms.IconLG: "size-6", atoms.IconXL: "size-8"} {
		out := webtest.Render(t, atoms.Icon(atoms.IconXmark, size))
		has(t, out, "<svg", `class="shrink-0 `+class+`"`, `stroke="currentColor"`, `stroke-width="1.5"`, `viewBox="0 0 24 24"`, `aria-hidden="true"`, "<path d=")
		webtest.AssertCSPCompliantHTML(t, out)
	}
	for _, name := range []atoms.IconName{atoms.IconXmark, atoms.IconArrowLeft, atoms.IconArrowRight, atoms.IconCheckCircle, atoms.IconWarningTriangle, atoms.IconInfoCircle, atoms.IconXmarkCircle, atoms.IconEmptyPage} {
		has(t, webtest.Render(t, atoms.Icon(name, atoms.IconSM)), "<path d=")
	}
}

// スピナー: 20px の回る円 + 文言（処理中を文言でも伝える）。
func TestSpinnerHasTheCircleAndTheText(t *testing.T) {
	out := webtest.Render(t, atoms.Spinner("sp"))
	has(t, out, `id="sp"`, `role="status"`, "htmx-indicator", `class="spinner"`, "処理中…")
	// 待機していない間は支援技術からも隠す（#255）。htmx は .htmx-request を indicator 自身か祖先に付けるので、両方で visible に戻す。
	has(t, out, " invisible ", "in-[.htmx-request]:visible", "[&.htmx-request]:visible", "[transition-property:opacity,visibility]")
}

// 空状態: 破線・rounded-card・padding 48/24・アイコン + 文言（本文 text-sm）。data-empty に名前を持つ。
func TestEmptyState(t *testing.T) {
	out := webtest.Render(t, molecules.EmptyState("clients"))
	has(t, out, `data-empty="clients"`, "border-dashed", "rounded-card", "px-6 py-12", "text-sm text-ink", "<svg")
	hasNot(t, out, "text-base", "rounded-lg")
}

// 枠なしの空状態（#272。起動許可アプリの空・拒否リストの空）: アイコン + 1 行だけ。線（border）も面の地（bg-surface）も角丸も持たない。
func TestEmptyStatePlainHasNoFrame(t *testing.T) {
	out := webtest.Render(t, molecules.EmptyStatePlain("apps"))
	has(t, out, `data-empty="apps"`, "text-sm text-ink", "<svg")
	hasNot(t, out, "border", "bg-surface", "rounded")
}

// 確認モーダル: --z-modal・rounded-xl・影はモーダルだけ。外側（スクラム）のクリックは app.ts が閉じる（#modal の id が目印）。
func TestModalFollowsTheOverlaySpec(t *testing.T) {
	out := webtest.Render(t, molecules.Modal(view.ConfirmModal{Title: "削除しますか？", Message: "元に戻せません。", Label: "削除する", ConfirmURL: "/x", Method: "delete", Target: "#t", Swap: "outerHTML"}))
	has(t, out, `id="modal"`, `role="dialog"`, `aria-modal="true"`, "z-(--z-modal)", "bg-scrim", "rounded-xl", "border border-line-soft", "shadow-modal", "motion-modal-in", "motion-modal-rise-in")
	hasNot(t, out, "border-border")
	// 右上の × はキャンセルと同じ data-clear（app.ts が #modal-root を空にして、開いた要素へフォーカスを戻す）。見出しと同じ行・パネルの中にある。
	has(t, out, `aria-label="閉じる" data-clear="#modal-root"`)
	if strings.Count(out, `data-clear="#modal-root"`) != 2 {
		t.Errorf("modal must have two data-clear buttons (cancel and ×): %s", out)
	}
	// M5: モーダルの出現は --motion-slow（280ms）の専用クラス。出現 320ms の motion-fade-in・motion-rise-in は使わない。
	hasNot(t, out, "motion-fade-in", "motion-rise-in")
	hasNot(t, out, "shadow-xl", "z-40")
}

// O7: 確認モーダルの確定ボタンは、破壊的な操作（Destructive）だけ危険（--danger）。そうでない確認は主。既定の見た目は持たない（Destructive を付けなければ主）。
func TestModalConfirmButtonFollowsDestructive(t *testing.T) {
	base := view.ConfirmModal{Title: "確認", Message: "本当に？", Label: "実行", ConfirmURL: "/x", Method: "post", Target: "#t", Swap: "outerHTML"}
	destructive := base
	destructive.Destructive = true
	out := webtest.Render(t, molecules.Modal(destructive))
	has(t, out, "border border-danger-line-strong bg-transparent text-danger")
	hasNot(t, out, "bg-accent text-bone")
	out = webtest.Render(t, molecules.Modal(base))
	has(t, out, "bg-accent text-bone", ">実行<")
	hasNot(t, out, "text-danger", "border-danger")
}

// 確認モーダルのチェックボックス・「キャンセル」なし・hx-vals（解除の「別のアカウントでサインインする」・初回の確認など。#247）。
func TestModalCheckboxAndNoCancel(t *testing.T) {
	base := view.ConfirmModal{Title: "解除", Message: "m", Label: "解除する", ConfirmURL: "/x", Method: "delete", Target: "#t", Swap: "outerHTML"}
	out := webtest.Render(t, molecules.Modal(base))
	hasNot(t, out, `type="checkbox"`, "hx-include", "hx-vals")
	withBox := base
	withBox.Checkbox = &view.ConfirmCheckbox{Name: "forget_account", Label: "別のアカウント"}
	out = webtest.Render(t, molecules.Modal(withBox))
	has(t, out, `id="modal-checkbox"`, `name="forget_account"`, `type="checkbox"`, "別のアカウント", `hx-include="#modal-checkbox"`, ">キャンセル<")
	if strings.Contains(out, "checked") {
		t.Errorf("the modal checkbox must start unchecked: %s", out)
	}
	noCancel := base
	noCancel.NoCancel, noCancel.Method, noCancel.Vals = true, "put", `{"a":"1"}`
	out = webtest.Render(t, molecules.Modal(noCancel))
	hasNot(t, out, ">キャンセル<")
	has(t, out, `hx-put="/x"`, "hx-vals=", `aria-label="閉じる"`)
}

// T5: Mono を指定した入力欄だけ font-mono（識別子・トークンの判読用）。既定は Sora のまま。
func TestInputMonoIsOptIn(t *testing.T) {
	has(t, webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n", Mono: true})), "font-mono", "h-10")
	hasNot(t, webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n"})), "font-mono")
	// 桁を揃える数値の入力欄（ポート・上限・秒数など。Type が number）は、Mono を渡さなくても font-mono。
	has(t, webtest.Render(t, atoms.Input(atoms.InputProps{ID: "i", Name: "n", Type: "number"})), "font-mono", `type="number"`)
}

// #169: ツールチップは、フォーカスできる出す側（tabindex="0"）から、aria-describedby で role="tooltip" の本文につなぐ（ホバーのほかキーボードでも出る）。
// 標準の title 属性は使わない。本文は隠れていても DOM に残る（読み上げ用）。
func TestTooltipLinksTheTriggerToTheTooltip(t *testing.T) {
	out := webtest.Render(t, atoms.Tooltip("tip-1", "ステップ 3 に付く行"))
	has(t, out, `class="tip-host" tabindex="0" aria-describedby="tip-1"`, `<span role="tooltip" id="tip-1" class="tip">ステップ 3 に付く行</span>`)
	hasNot(t, out, "title=", "<button", "<a ")
}

// detail.reason を持つエラー（接続方式の agent_disabled）は data-error-code に加えて data-error-reason を出し、reason が無ければ出さない（API 仕様 §1・§3.4）。
func TestAlertErrorReason(t *testing.T) {
	out := webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: atoms.AlertDanger, Code: "agent_disabled", Reason: "chatgpt_not_signed_in", Heading: "h", Message: "m"}))
	has(t, out, `data-error-code="agent_disabled"`, `data-error-reason="chatgpt_not_signed_in"`)
	out = webtest.Render(t, atoms.Alert(atoms.AlertProps{Tone: atoms.AlertDanger, Code: "conflict", Heading: "h", Message: "m"}))
	hasNot(t, out, "data-error-reason")
}
