package gui_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
	"github.com/ousiassllc/puppet-remo/internal/web/handler/gui/guitest"
)

// このファイルはエージェントのタスクの画面（M4。FR-H10・FR-H02）のテスト。CSP は rig が全 HTML 応答で検査する。

const (
	idRunning  = "01JD0000000000000000RUN001"
	idFinished = "01JD0000000000000000FIN002"
)

// seedTask はタスクを入れる。時計の 12:00 UTC から minutes 分前に作られた、指示 prompt の status のタスク。
func seedTask(f *guitest.Fakes, id string, status domain.TaskStatus, prompt string, minutesAgo int, mutate ...func(*domain.Task)) *domain.Task {
	created := f.Clock.T.Add(-time.Duration(minutesAgo) * time.Minute)
	t := domain.Task{
		ID: id, ClientID: "c1", ClientLabel: "claude-desktop", Prompt: prompt, Status: status, Model: "gpt-6.1-sol",
		MaxSteps: 50, MaxDurationSec: 600, CreatedAt: created,
	}
	if status != domain.TaskPendingApproval && status != domain.TaskDenied {
		started := created.Add(2 * time.Second)
		t.StartedAt = &started
	}
	if status.Terminal() {
		fin := created.Add(95 * time.Second)
		t.FinishedAt = &fin
	}
	for _, m := range mutate {
		m(&t)
	}
	f.Tasks.Items = append(f.Tasks.Items, t)
	return &f.Tasks.Items[len(f.Tasks.Items)-1]
}

func withSteps(fast, openai int) func(*domain.Task) {
	return func(t *domain.Task) { t.FastSteps, t.OpenAISteps, t.StepCount = fast, openai, fast+openai }
}

func TestTasksListPage(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idFinished, domain.TaskCompleted, "メモ帳を開いて\n「こんにちは」と書く", 30, withSteps(1, 2))
		seedTask(f, idRunning, domain.TaskRunning, "ブラウザで天気を調べる", 1, withSteps(0, 3))
		seedTask(f, "01JD0000000000000000FAI003", domain.TaskFailed, "x", 60, func(t *domain.Task) { t.ErrorCode = "judge_denied"; t.ClientLabel = ""; t.ClientID = "" })
	})
	res := r.get("/tasks")
	status(t, res, http.StatusOK)
	contains(t, res, "<html", "<title>タスク - Nefos Remote</title>", `aria-current="page"`, `id="task-list"`,
		// 新しい順（実行中 → 完了 → 失敗）、状態バッジ、ステップ数 / 上限、依頼元（削除済みはその旨）、詳細へのリンク
		"00RUN001", "00FIN002", `href="/tasks/`+idRunning+`"`, `data-status="running"`, `data-status="completed"`, `data-status="failed"`,
		"実行中", "完了", "失敗", "3 / 50", "claude-desktop", "（削除済み）",
		// 指示は改行をたたんで 1 行に
		"メモ帳を開いて 「こんにちは」と書く", "ブラウザで天気を調べる")
	body := res.Body
	if i, j, k := strings.Index(body, "00RUN001"), strings.Index(body, "00FIN002"), strings.Index(body, "00FAI003"); i >= j || j >= k {
		t.Errorf("tasks are not newest first:\n%s", body)
	}
	lacks(t, res, "data-pager-next", `data-empty="task-list"`)
	if r.f.Tasks.LastQuery.Cursor != "" || r.f.Tasks.LastQuery.Limit != 0 {
		t.Errorf("List query = %+v, want the first page with the default limit", r.f.Tasks.LastQuery)
	}
}

func TestTasksListEmpty(t *testing.T) {
	res := newRig(t).get("/tasks")
	status(t, res, http.StatusOK)
	contains(t, res, `data-empty="task-list"`, "まだありません")
	lacks(t, res, "<table", "data-pager-next")
}

// 50 件ずつ: 101 件あれば 3 ページになり、先頭は前へが押せず、端（3 ページ目）は次へが押せない。前へは 1 つ前のページに戻り、
// 同じ行が出る（cursor は次へしか進めないので、back の道のりで戻る）。フラグメントは一覧だけ。
func TestTasksListPaging(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		for i := range 101 {
			seedTask(f, fmt.Sprintf("01JD00000000000000000T%04d", i), domain.TaskCompleted, fmt.Sprintf("task-prompt-%03d", i), i)
		}
	})
	hrefOf := func(res resp, side string) string {
		t.Helper()
		m := regexp.MustCompile(`<a href="([^"]*)"[^>]* data-pager-` + side + `>`).FindStringSubmatch(res.Body)
		if m == nil {
			t.Fatalf("no enabled %s link:\n%s", side, res.Body)
		}
		return html2url(m[1])
	}
	rows := func(res resp) int { return strings.Count(res.Body, "data-task-row=") }

	first := r.get("/tasks")
	status(t, first, http.StatusOK)
	if n := rows(first); n != 50 {
		t.Fatalf("first page rows = %d, want 50", n)
	}
	contains(t, first, ">1</span> ページ目", "disabled data-pager-prev", "data-pager-next", `hx-target="#task-list"`, `hx-push-url="true"`, "task-prompt-000")
	lacks(t, first, "task-prompt-050")

	second := r.get(hrefOf(first, "next"), hx...)
	status(t, second, http.StatusOK)
	contains(t, second, `id="task-list"`, ">2</span> ページ目", "task-prompt-050")
	lacks(t, second, "<html", "task-prompt-000", "disabled data-pager")
	if n := rows(second); n != 50 {
		t.Errorf("second page rows = %d, want 50", n)
	}
	if r.f.Tasks.LastQuery.Cursor == "" {
		t.Error("the cursor was not passed to the service")
	}

	third := r.get(hrefOf(second, "next"), hx...)
	contains(t, third, ">3</span> ページ目", "task-prompt-100", "disabled data-pager-next")
	lacks(t, third, "disabled data-pager-prev", "task-prompt-050")
	if n := rows(third); n != 1 {
		t.Errorf("third page rows = %d, want 1", n)
	}

	// 3 ページ目の「前へ」は 2 ページ目と同じ行、その「前へ」は先頭（cursor なし）。
	back := r.get(hrefOf(third, "prev"), hx...)
	contains(t, back, ">2</span> ページ目", "task-prompt-050", "task-prompt-099")
	if back.Body != second.Body {
		t.Errorf("prev of page 3 is not page 2:\n%s\n---\n%s", back.Body, second.Body)
	}
	if got := hrefOf(back, "prev"); got != "/tasks" {
		t.Errorf("prev of page 2 = %q, want /tasks", got)
	}
}

func html2url(s string) string { return strings.NewReplacer("&amp;", "&", "&#43;", "+").Replace(s) }

func TestTasksListHTMXForms(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, "p", 1) })
	t.Run("boosted", func(t *testing.T) {
		res := r.get("/tasks", "HX-Request", "true", "HX-Boosted", "true")
		contains(t, res, "<title>タスク - Nefos Remote</title>", `id="sidebar-nav-links"`, `hx-swap-oob="true"`, `id="task-list"`)
		lacks(t, res, "<html", "<body")
	})
	t.Run("fragment", func(t *testing.T) {
		res := r.get("/tasks", hx...)
		contains(t, res, `id="task-list"`)
		lacks(t, res, "<html", `id="sidebar-nav-links"`)
	})
	t.Run("history restore gets the full page", func(t *testing.T) {
		contains(t, r.get("/tasks", "HX-Request", "true", "HX-History-Restore-Request", "true"), "<html")
	})
}

func TestTasksListErrors(t *testing.T) {
	t.Run("invalid cursor is 422", func(t *testing.T) {
		res := newRig(t).get("/tasks?cursor=garbage")
		status(t, res, http.StatusUnprocessableEntity)
		contains(t, res, `data-error-code="invalid_argument"`)
	})
	t.Run("back without a cursor is 422", func(t *testing.T) {
		res := newRig(t).get("/tasks?back=01JD00000000000000000T0001")
		status(t, res, http.StatusUnprocessableEntity)
		contains(t, res, `data-error-code="invalid_argument"`)
	})
	t.Run("a read failure is a 500 without the internal message", func(t *testing.T) {
		res := newRig(t, func(f *guitest.Fakes) { f.Tasks.ListErr = errors.New("db: disk I/O error at C:\\secret\\x.db") }).get("/tasks")
		status(t, res, http.StatusInternalServerError)
		contains(t, res, `data-error-code="internal"`)
		lacks(t, res, "disk I/O", "secret")
	})
}

func TestTaskDetailPage(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idFinished, domain.TaskCompleted, "メモ帳を開いて「こんにちは」と書く", 30, withSteps(1, 2), func(t *domain.Task) {
			t.HandoffReason = domain.HandoffLowConfidence
			t.InputTokens, t.OutputTokens = 12345, 678
			t.ResultText = "メモ帳に書きました。"
		})
		f.Tasks.Steps = map[string][]service.TaskStep{idFinished: {
			{No: 2, Route: "openai", Event: "agent.step", Result: "ok", Summary: "クリック (120, 80)", AuditID: 902, Thumb: true,
				Args: []service.AuditArg{{Key: "x", Value: "120"}}, At: f.Clock.T},
			{No: 1, Route: "fast", Event: "agent.step", Result: "ok", Summary: "要素「メモ帳」をクリック", AuditID: 901, At: f.Clock.T},
			{No: 3, Route: "openai", Event: "agent.step", Result: "denied", Summary: "文字を入力（本文は記録しない）", At: f.Clock.T},
		}}
	})
	res := r.get("/tasks/" + idFinished)
	status(t, res, http.StatusOK)
	contains(t, res, "<html", "<title>タスクの詳細 - Nefos Remote</title>", `data-task-detail="`+idFinished+`"`,
		"メモ帳を開いて「こんにちは」と書く", "claude-desktop", "gpt-6.1-sol",
		// 日時・ID・数値は Mono、文章の項目は Regular のまま（ガイド T5）
		`class="break-all text-ink font-mono" data-task-field="id"`, `class="break-all text-ink font-mono" data-task-field="input-tokens"`,
		`class="break-all text-ink font-mono" data-task-field="created"`, `class="break-all text-ink" data-task-field="client"`,
		// 日本語の文言を含む値（上限・ステップ数）は dd を Mono にせず、数値だけを Mono にする（T5）。
		`class="break-all text-ink" data-task-field="limits">ステップ <span class="font-mono">50</span> ・ <span class="font-mono">600</span> 秒`,
		// step_count = fast + openai
		`class="break-all text-ink" data-task-field="step-count"><span class="font-mono">3</span>（高速パス <span class="font-mono">1</span> ・ OpenAI <span class="font-mono">2</span>）`,
		`data-task-steps>3 / 50<`,
		// 引き継ぎ理由は、文言と「（ ）」は Regular、理由コードだけ Mono（#222）。
		`data-task-field="handoff-reason">確信度がしきい値に届かなかった（<span class="font-mono">low_confidence</span>）`, "12345", "678",
		// 完了はモデルの申告（FR-G13）
		"メモ帳に書きました。", "data-task-result-note", "モデル（OpenAI）の申告",
		// ステップは step_no の昇順、経路、結果、監査ログとサムネイル（監査の画面と同じ経路）
		`data-step-no="1" data-route="fast"`, `data-step-no="2" data-route="openai"`, "高速パス", "OpenAI",
		`href="/audit/901"`, `href="/audit/902"`, `src="/audit/902/thumbnail"`, "x:",
		// 指示・最終回答は自然文（T1: <pre> でも等幅にしない）。
		`rounded-md bg-bone p-4 font-sans text-sm text-ink dark:opaque-surface" aria-label="指示の全文" role="region" tabindex="0" data-task-prompt`,
		`rounded-md bg-bone p-4 font-sans text-sm text-ink dark:opaque-surface" aria-label="最終回答の全文" role="region" tabindex="0" data-task-result>`,
		// 操作のリンクは本文サイズ（T3）。
		`class="mt-1 block text-sm link"`,
		// ステップのイベント名は機械的な識別子なので Mono（T5）。
		`<span class="ml-1 font-mono text-desc text-mute-on-row">agent.step</span>`)
	lacks(t, res, `src="/audit/901/thumbnail"`, `hx-post=`, "中断")
	if i, j, k := strings.Index(res.Body, `data-step-no="1"`), strings.Index(res.Body, `data-step-no="2"`), strings.Index(res.Body, `data-step-no="3"`); i >= j || j >= k {
		t.Error("steps are not in step_no order")
	}
}

// 安全チェック・Judge の判定・行動しないパスは、アクションと同じ番号を持ちうるが、ステップの番号は出さず種類を示す
// （同じ番号のステップが 2 つあるように見せない）。
func TestTaskDetailAuxiliaryRowsHaveNoStepNumber(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idFinished, domain.TaskCompleted, "p", 30, withSteps(0, 2))
		f.Tasks.Steps = map[string][]service.TaskStep{idFinished: {
			{No: 1, Kind: service.TaskStepAction, Route: "openai", Event: "agent.step", Result: "ok", Summary: "left_click", At: f.Clock.T},
			{No: 2, Kind: service.TaskStepSafetyCheck, Route: "openai", Event: "agent.safety_check", Result: "ok", Summary: "safety check: allowed", At: f.Clock.T},
			{No: 2, Kind: service.TaskStepAction, Route: "openai", Event: "agent.step", Result: "ok", Summary: "type", At: f.Clock.T},
			{No: 2, Kind: service.TaskStepJudge, Route: "openai", Event: "agent.judge", Result: "ok", Summary: "judge: require_approval", At: f.Clock.T},
			{No: 2, Kind: service.TaskStepPass, Route: "fast", Event: "agent.step", Result: "ok", Summary: "chosen: abstain", At: f.Clock.T},
		}}
	})
	res := r.get("/tasks/" + idFinished)
	status(t, res, http.StatusOK)
	contains(t, res, `data-step-kind="action"`, `data-step-kind="aux"`, "安全チェック", "Judge の判定", "観察のみ（行動なし）", `data-step-kind-label`)
	if n := strings.Count(res.Body, `data-step-kind="action"`); n != 2 {
		t.Errorf("action rows = %d, want 2", n)
	}
	if n := strings.Count(res.Body, `data-step-kind="aux"`); n != 3 {
		t.Errorf("auxiliary rows = %d, want 3", n)
	}
}

func TestTaskDetailStates(t *testing.T) {
	tests := []struct {
		name   string
		status domain.TaskStatus
		mutate func(*domain.Task)
		want   []string
		not    []string
	}{
		{"running offers cancel", domain.TaskRunning, nil, []string{`hx-get="/tasks/` + idRunning + `/cancel/confirm"`, `id="task-status-` + idRunning + `"`, "実行中"}, []string{"data-task-result-note", "エラーコード"}},
		{"pending approval offers cancel", domain.TaskPendingApproval, nil, []string{`hx-get="/tasks/` + idRunning + `/cancel/confirm"`, "承認待ち"}, nil},
		{"failed shows the error code and no cancel", domain.TaskFailed, func(t *domain.Task) { t.ErrorCode = "safety_check_denied" },
			[]string{"失敗", "safety_check_denied", "OpenAI の安全チェックをホストが拒否した"}, []string{"hx-post", "data-task-result-note"}},
		{"unknown error code is shown as is", domain.TaskFailed, func(t *domain.Task) { t.ErrorCode = "something_new" }, []string{"something_new"}, []string{"data-task-field=\"error-label\""}},
		{"limit reached", domain.TaskLimitReached, nil, []string{"上限に到達"}, []string{"hx-post"}},
		{"cancelled", domain.TaskCancelled, nil, []string{"中断</span>"}, []string{"hx-post"}},
		{"aborted", domain.TaskAborted, nil, []string{"異常終了"}, []string{"hx-post"}},
		{"denied", domain.TaskDenied, func(t *domain.Task) { t.ErrorCode = "approval_denied" }, []string{"承認が拒否された", "approval_denied"}, []string{"hx-post"}},
		// completed でも最終回答が無ければ注意書きは出さない。
		{"completed without a result", domain.TaskCompleted, nil, []string{`data-empty="task-result"`}, []string{"data-task-result-note"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(f *guitest.Fakes) {
				var m []func(*domain.Task)
				if tt.mutate != nil {
					m = append(m, tt.mutate)
				}
				seedTask(f, idRunning, tt.status, "p", 5, m...)
			})
			res := r.get("/tasks/" + idRunning)
			status(t, res, http.StatusOK)
			contains(t, res, tt.want...)
			lacks(t, res, tt.not...)
		})
	}
}

// 未知の理由コードは、文言なしでコードだけ（Mono）。プロセス名が無い対象は「pid N」だけ（#220・#222）。
func TestTaskDetailUnknownHandoffAndUnnamedTarget(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idRunning, domain.TaskRunning, "p", 5, func(t *domain.Task) {
			t.HandoffReason = domain.HandoffReason("something_new")
			t.TargetWindowID, t.TargetPID = "1001", 4242
		})
	})
	res := r.get("/tasks/" + idRunning)
	contains(t, res, `data-task-field="handoff-reason"><span class="font-mono">something_new</span></dd>`,
		`data-task-field="target">pid <span class="font-mono">4242</span> <span>・ window_id <span class="font-mono">1001</span></span>`)
	lacks(t, res, "something_new）")
	contains(t, r.get("/"), `data-task-target>pid <span class="font-mono">4242</span>`)
}

func TestTaskDetailNoHandoffNoSteps(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, "p", 1) })
	res := r.get("/tasks/" + idRunning)
	contains(t, res, `data-empty="task-steps"`, "記録されたステップはありません", `data-empty="task-result"`)
	lacks(t, res, "引き継ぎ理由", "<table")
}

func TestTaskDetailNotFoundAndHTMX(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, "p", 1) })
	res := r.get("/tasks/nope")
	status(t, res, http.StatusNotFound)
	contains(t, res, "<html", `data-error-code="not_found"`, "ページが見つかりません")
	res = r.get("/tasks/nope", hx...)
	status(t, res, http.StatusNotFound)
	contains(t, res, `data-error-code="not_found"`)
	lacks(t, res, "<html")
	res = r.get("/tasks/"+idRunning, "HX-Request", "true", "HX-Boosted", "true")
	status(t, res, http.StatusOK)
	contains(t, res, "<title>タスクの詳細 - Nefos Remote</title>", `id="sidebar-nav-links"`)
	lacks(t, res, "<html")
}

// 指示・最終回答・クライアント名・ステップの文字列は HTML エスケープされる。
func TestTaskPagesEscapeUntrustedText(t *testing.T) {
	const xss = `<script>alert(1)</script><img src=x onerror=alert(2)>`
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idRunning, domain.TaskCompleted, xss, 5, func(t *domain.Task) {
			t.ResultText = xss
			t.ClientLabel = xss
			t.ErrorCode = xss
			t.HandoffReason = domain.HandoffReason(xss)
		})
		f.Tasks.Steps = map[string][]service.TaskStep{idRunning: {
			{No: 1, Route: "fast", Event: xss, Result: xss, Summary: xss, Args: []service.AuditArg{{Key: xss, Value: xss}}, At: f.Clock.T},
		}}
	})
	for _, target := range []string{"/tasks", "/tasks/" + idRunning, "/"} {
		res := r.get(target)
		status(t, res, http.StatusOK)
		lacks(t, res, "<script>alert", "<img src=x", "onerror=alert(2)>")
		if target != "/" {
			contains(t, res, "&lt;script&gt;alert(1)&lt;/script&gt;")
		}
	}
}

// 指示の先頭だけを出す（80 文字を超えたら末尾を「…」に）。詳細には全文を出す。
func TestTaskPromptExcerpt(t *testing.T) {
	long := strings.Repeat("あ", 200)
	r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, long, 1) })
	res := r.get("/tasks")
	contains(t, res, strings.Repeat("あ", 79)+"…")
	lacks(t, res, strings.Repeat("あ", 80))
	contains(t, r.get("/tasks/"+idRunning), long)
	contains(t, r.get("/"), strings.Repeat("あ", 79)+"…")
}

func TestCancelTask(t *testing.T) {
	t.Run("running is cancelled and returns the status line with a toast", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, "p", 1, withSteps(0, 4)) })
		res := r.post("/tasks/"+idRunning+"/cancel", nil, hx...)
		status(t, res, http.StatusOK)
		contains(t, res, `data-task-status="cancelled"`, "中断</span>", "4 / 50", "タスクを中断しました。", `hx-swap-oob="beforeend:#toast-root"`, `id="modal-root" hx-swap-oob="true"`)
		lacks(t, res, "<html", "/cancel", "hx-post")
		if got := r.f.Tasks.CancelCalls; len(got) != 1 || got[0] != idRunning {
			t.Errorf("CancelByHost calls = %v", got)
		}
		// 二度目は終了済みなので冪等（状態はそのまま。中断済みと分かる）。
		res = r.post("/tasks/"+idRunning+"/cancel", nil, hx...)
		status(t, res, http.StatusOK)
		contains(t, res, `data-task-status="cancelled"`)
		lacks(t, res, "hx-post")
	})
	t.Run("an already finished task returns its current state", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idFinished, domain.TaskCompleted, "p", 10, withSteps(1, 1)) })
		res := r.post("/tasks/"+idFinished+"/cancel", nil, hx...)
		status(t, res, http.StatusOK)
		contains(t, res, `data-task-status="completed"`, "完了", "2 / 50", "すでに終了しています")
		lacks(t, res, "タスクを中断しました。", "hx-post")
		if got := r.f.Tasks.Items[0].Status; got != domain.TaskCompleted {
			t.Errorf("status changed to %q", got)
		}
	})
	t.Run("pending approval can be cancelled", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskPendingApproval, "p", 1) })
		res := r.post("/tasks/"+idRunning+"/cancel", nil, hx...)
		status(t, res, http.StatusOK)
		contains(t, res, `data-task-status="cancelled"`)
	})
	t.Run("unknown id is the usual 404 error fragment", func(t *testing.T) {
		r := newRig(t)
		res := r.post("/tasks/nope/cancel", nil, hx...)
		status(t, res, http.StatusNotFound)
		contains(t, res, `data-error-code="not_found"`, `role="alert"`, `id="modal-root" hx-swap-oob="true"`) // 確認モーダルを閉じる
		lacks(t, res, "<html")
		if res.Header.Get("HX-Retarget") != "#alert-root" || res.Header.Get("HX-Reswap") != "innerHTML" {
			t.Errorf("retarget headers = %q / %q", res.Header.Get("HX-Retarget"), res.Header.Get("HX-Reswap"))
		}
	})
	t.Run("a service failure is a 500 without the internal message", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) {
			seedTask(f, idRunning, domain.TaskRunning, "p", 1)
			f.Tasks.CancelErr = errors.New("agent: lease release failed: C:\\secret")
		})
		res := r.post("/tasks/"+idRunning+"/cancel", nil, hx...)
		status(t, res, http.StatusInternalServerError)
		contains(t, res, `data-error-code="internal"`)
		lacks(t, res, "secret", "lease release")
	})
}

// ダッシュボードの実行中タスク（FR-H02）: 実行中・承認待ちがあるときだけ、パネルに ID・依頼元・指示の先頭・状態・ステップ・経過・中断を出す。
func TestDashboardShowsTheRunningTask(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idRunning, domain.TaskRunning, "ブラウザで天気を調べる", 2, withSteps(1, 3), func(t *domain.Task) {
			started := t.CreatedAt.Add(time.Second)
			t.StartedAt = &started
		})
		seedTask(f, idFinished, domain.TaskCompleted, "finished-prompt", 30)
	})
	res := r.get("/")
	status(t, res, http.StatusOK)
	contains(t, res, `id="running-tasks"`, "実行中のエージェントタスク", "data-running-task", "00RUN001", "claude-desktop",
		"ブラウザで天気を調べる", "実行中", "4 / 50", "1分59秒",
		`hx-get="/tasks/`+idRunning+`/cancel/confirm"`, `hx-target="#modal-root"`, `href="/tasks/`+idRunning+`"`, `name="rev_tasks"`)
	// 終了済みのタスクは出さない。
	lacks(t, res, "finished-prompt", "00FIN002")
}

func TestDashboardRunningTaskPendingApprovalAndNone(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskPendingApproval, "p", 1) })
	contains(t, r.get("/"), "承認待ち", `hx-get="/tasks/`+idRunning+`/cancel/confirm"`)
	none := newRig(t).get("/")
	lacks(t, none, "data-running-task", "実行中のエージェントタスク", "/cancel")
	contains(t, none, `id="running-tasks"`, `name="rev_tasks"`)
}

// Running が失敗してもダッシュボードは出る（パネルだけ空）。
func TestDashboardSurvivesARunningTasksFailure(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) { f.Tasks.RunningErr = errors.New("db down") })
	res := r.get("/")
	status(t, res, http.StatusOK)
	lacks(t, res, "data-running-task", "db down")
}

// GET /poll: rev_tasks を送ったとき（ダッシュボードを表示中）だけ、版が違えば #running-tasks を差し替える。
func TestPollSwapsTheRunningTasksPanel(t *testing.T) {
	r := newRig(t)
	empty := r.get("/")
	rev := revOf(t, empty, "rev_tasks")

	// 版が同じなら差し替えない。表示していない（rev_tasks 無し）なら送らない。
	same := r.get(pollURL(url.Values{"rev_tasks": {rev}}), hx...)
	lacks(t, same, "running-tasks")
	seedTask(r.f, idRunning, domain.TaskRunning, "ブラウザで天気を調べる", 1, withSteps(0, 1))
	lacks(t, r.get(pollURL(nil), hx...), "running-tasks")

	// タスクが始まった → 版が違うので OOB で差し替える（中断のボタン付き）。
	res := r.get(pollURL(url.Values{"rev_tasks": {rev}}), hx...)
	status(t, res, http.StatusOK)
	contains(t, res, `id="running-tasks"`, `hx-swap-oob="true"`, "ブラウザで天気を調べる", `hx-get="/tasks/`+idRunning+`/cancel/confirm"`, `name="rev_tasks"`)
	lacks(t, res, "<html")

	// 中断すると、パネルは空に戻る（中身を出さない）。
	r.post("/tasks/"+idRunning+"/cancel", nil, hx...)
	rev2 := revOf(t, res, "rev_tasks")
	res = r.get(pollURL(url.Values{"rev_tasks": {rev2}}), hx...)
	contains(t, res, `id="running-tasks"`, `hx-swap-oob="true"`)
	lacks(t, res, "data-running-task", "ブラウザで天気を調べる")
	if revOf(t, res, "rev_tasks") != rev {
		t.Error("the empty panel must have the same rev as before")
	}
}

// 強制剥奪が Revoke を呼ぶ経路は agent でも同じ（host として）。
func TestRevokeAgentLease(t *testing.T) {
	r := newRig(t, func(f *guitest.Fakes) {
		f.Leases.Held = true
		f.Leases.H = service.Holder{LeaseID: "l1", Actor: domain.Actor{Kind: domain.ActorAgent, ClientID: "c1", Label: "claude-desktop", SessionID: idRunning}, Since: f.Clock.T, IdleRemaining: time.Minute}
	})
	res := r.post("/lease/revoke", nil, hx...)
	status(t, res, http.StatusOK)
	must(t, r.f.Leases.RevokeCalls == 1 && r.f.Leases.LastBy == service.HostActor, "Revoke calls=%d by=%+v", r.f.Leases.RevokeCalls, r.f.Leases.LastBy)
	contains(t, res, "空き", "操作権を剥奪しました。")
}

func TestSidebarHasTheTasksEntry(t *testing.T) {
	res := newRig(t).get("/")
	contains(t, res, `href="/tasks"`, ">タスク<")
	contains(t, newRig(t).get("/tasks"), `aria-current="page"`)
}

// window_id つきのタスク（#158）は、ダッシュボードとタスク詳細に対象（プロセス名・pid・window_id）が出て、ウィンドウのタイトルは出ない。
// スコープなしのタスクには「対象」の欄が出ない。
func TestScopedTaskShowsTargetWithoutTitle(t *testing.T) {
	scoped := func(t *domain.Task) {
		t.TargetWindowID, t.TargetProcess, t.TargetPID, t.CapturePartial = "1001", "notepad.exe", 4242, true
	}
	r := newRig(t, func(f *guitest.Fakes) {
		seedTask(f, idRunning, domain.TaskRunning, "保存する", 2, scoped)
		seedTask(f, idFinished, domain.TaskCompleted, "unscoped", 30)
	})
	res := r.get("/")
	status(t, res, http.StatusOK)
	// 識別子（プロセス名・pid・window_id）だけが Mono。「対象:」「（ ）」「pid」「・」は Regular（#220）。
	contains(t, res, `対象: <span class="text-ink" data-task-target><span class="font-mono">notepad.exe</span>（pid <span class="font-mono">4242</span>）`)
	detail := r.get("/tasks/" + idRunning)
	contains(t, detail, "対象ウィンドウ",
		`data-task-field="target"><span class="font-mono">notepad.exe</span>（pid <span class="font-mono">4242</span>） <span>・ window_id <span class="font-mono">1001</span></span>`,
		"表示から除外", "capture_partial")
	plain := r.get("/tasks/" + idFinished)
	lacks(t, plain, "対象ウィンドウ", "表示から除外", "data-task-target")
}

// 中断は破壊的なので、中断のボタンは確認モーダルを経る。確定のボタンだけが POST /tasks/{id}/cancel を送り、状態の 1 行を差し替える。
func TestConfirmCancelTask(t *testing.T) {
	t.Run("running task shows the confirm modal whose confirm button posts the cancel", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idRunning, domain.TaskRunning, "p", 1) })
		res := r.get("/tasks/"+idRunning+"/cancel/confirm", hx...)
		status(t, res, http.StatusOK)
		contains(t, res, `role="dialog"`, "タスクを中断しますか？", "中断する", `hx-post="/tasks/`+idRunning+`/cancel"`,
			`hx-target="#task-status-`+idRunning+`"`, `hx-swap="outerHTML"`, `data-clear="#modal-root"`)
		lacks(t, res, "<html")
		if got := r.f.Tasks.CancelCalls; len(got) != 0 {
			t.Errorf("opening the confirm modal must not cancel: %v", got)
		}
	})
	t.Run("a finished task is a 409 without a modal", func(t *testing.T) {
		r := newRig(t, func(f *guitest.Fakes) { seedTask(f, idFinished, domain.TaskCompleted, "p", 10) })
		res := r.get("/tasks/"+idFinished+"/cancel/confirm", hx...)
		status(t, res, http.StatusConflict)
		contains(t, res, `data-error-code="conflict"`)
		lacks(t, res, `role="dialog"`)
	})
	t.Run("unknown id is a 404 without a modal", func(t *testing.T) {
		res := newRig(t).get("/tasks/nope/cancel/confirm", hx...)
		status(t, res, http.StatusNotFound)
		lacks(t, res, `role="dialog"`)
	})
}
