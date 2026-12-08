package web_test

import (
	"regexp"
	"strings"
	"testing"
)

// C10・C13: ダークの面の三段。浮かぶ面（ナビ・上のバー・モーダル・承認ダイアログ・トースト）は dark:glass、普通の内容の面（カード・一覧・パネル・空状態）は dark:soft-glass、
// 文字がびっしり詰まった面（長い表・全文表示・ライセンス全文）だけ dark:opaque-surface。ライトは従来のクラス（bg-surface など）のまま変えない。
func TestDarkSurfaceTiersAreAppliedToTheRightParts(t *testing.T) {
	type want struct{ file, line, class string }
	for _, w := range []want{
		// 浮かぶガラス
		{"organisms/chrome.templ", "<header class=", "dark:glass"},
		{"organisms/chrome.templ", `<nav id="sidebar-nav"`, "dark:glass"},
		{"layout/remote.templ", "<header class=", "dark:glass"},
		{"molecules/modal.templ", "motion-modal-rise-in", "dark:glass"},
		{"atoms/toast.templ", "data-toast", "dark:glass"},
		{"organisms/approval.templ", "data-approval-done", "dark:glass"},
		{"organisms/approval.templ", "data-approval-gone", "dark:glass"},
		{"organisms/approval.templ", `<section id="approval-dialog" class="space-y-4`, "dark:glass"},
		// ソフトガラス
		{"molecules/card.templ", "<section class=", "dark:soft-glass"},
		{"molecules/empty_state.templ", "border-dashed", "dark:soft-glass"},
		{"organisms/tasks.templ", "data-task-card=", "dark:hover:bg-(--row-hover)"}, // 表の行と同じホバー色（選択の --accent-soft と同じにしない）
		// ダークの入れ子の面（--surface-sel）と、その上の補助文字（C8・C12）
		{"organisms/update_panel.templ", `data-update="latest"`, "dark:bg-surface-sel"},
		{"organisms/update_panel.templ", "{ v.Latest.PublishedAt }", "dark:text-mute-on-soft"},
		{"organisms/app_list.templ", "<article", "dark:soft-glass"},
		{"organisms/clients.templ", "<article", "dark:soft-glass"},
		{"organisms/requests.templ", "<article", "dark:soft-glass"},
		{"organisms/viewer_toolbar.templ", "flex-wrap items-start", "dark:soft-glass"},
		{"organisms/tasks.templ", "data-task-card=", "dark:soft-glass"},
		// 不透明（文字がびっしり詰まった面）
		{"organisms/audit.templ", "overflow-x-auto rounded-card", "dark:opaque-surface"},
		{"organisms/tasks.templ", "hidden overflow-x-auto rounded-card", "dark:opaque-surface"},
		{"organisms/app_log.templ", "overflow-x-auto rounded-card", "dark:opaque-surface"},
		{"organisms/request_history.templ", "overflow-x-auto rounded-card", "dark:opaque-surface"},
		{"organisms/tasks.templ", "data-task-prompt>{ v.Prompt }", "dark:opaque-surface"},
		{"organisms/tasks.templ", "data-task-result>{ v.ResultText }", "dark:opaque-surface"},
		{"organisms/update_panel.templ", "data-field=\"release-notes\"", "dark:opaque-surface"},
		{"organisms/approval.templ", "data-approval-detail", "dark:opaque-surface"},
		{"pages/licenses.templ", "rounded-card card-edge", "dark:opaque-surface"},
	} {
		found := false
		for _, line := range strings.Split(readFile(t, w.file), "\n") {
			if strings.Contains(line, w.line) {
				found = true
				if !strings.Contains(line, w.class) {
					t.Errorf("%s: %q の行に %s が無い:\n%s", w.file, w.line, w.class, strings.TrimSpace(line))
				}
			}
		}
		if !found {
			t.Errorf("%s: %q を含む行が無い（検査の対象が見つからない）", w.file, w.line)
		}
	}
}

// C13: 行（tr）には縁・ハイライトを付けない。表の面（dark:opaque-surface）だけが縁を持つ。ダークの面の 3 クラスは、<tr> と行の中身には付けない。
func TestDarkSurfaceClassesAreNotOnRows(t *testing.T) {
	onRow := regexp.MustCompile(`<(?:tr|td|th)\b[^>]*dark:(?:glass|soft-glass|opaque-surface)`)
	for _, file := range []string{
		"organisms/app_log.templ", "organisms/audit.templ", "organisms/clients.templ", "organisms/request_history.templ", "organisms/tasks.templ",
	} {
		if m := onRow.FindString(readFile(t, file)); m != "" {
			t.Errorf("%s: 行・セルにダークの面のクラスを付けない: %s", file, m)
		}
	}
}
