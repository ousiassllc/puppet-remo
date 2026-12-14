package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

func status(t *testing.T, cs *mcpsdk.ClientSession) statusBody {
	t.Helper()
	res := callTool(t, cs, "get_control_status", nil)
	if res.IsError {
		t.Fatalf("get_control_status: %s", res.text())
	}
	var s statusBody
	res.decode(t, &s)
	return s
}

func TestControlStatusWhenIdle(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")
	got := status(t, cs)
	if got.State != "idle" || got.Holder != nil || got.Mine || got.IdleRemainingSec != nil {
		t.Errorf("status = %+v, want idle without holder", got)
	}
}

func TestExplicitAcquireAndRelease(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")

	res := callTool(t, cs, "acquire_control", nil)
	if res.IsError {
		t.Fatal(res.text())
	}
	var got statusBody
	res.decode(t, &got)
	want := statusBody{State: "held", Holder: &holderBody{Kind: "mcp", Label: "client-c1"}, Mine: true}
	if got.State != want.State || *got.Holder != *want.Holder || !got.Mine {
		t.Errorf("acquire_control = %+v, want %+v", got, want)
	}
	if got.IdleRemainingSec == nil || *got.IdleRemainingSec != 300 {
		t.Errorf("idle_remaining_sec = %v, want 300 (the 5 minute lease idle timeout)", got.IdleRemainingSec)
	}

	// 再取得は同じ保持者なので成功する。
	if res := callTool(t, cs, "acquire_control", nil); res.IsError {
		t.Errorf("re-acquire by the holder failed: %s", res.text())
	}
	if s := status(t, cs); s.State != "held" || !s.Mine {
		t.Errorf("status = %+v", s)
	}

	rel := callTool(t, cs, "release_control", nil)
	var ok okBody
	rel.decode(t, &ok)
	if rel.IsError || !ok.OK {
		t.Fatalf("release_control = %v %s", rel.IsError, rel.text())
	}
	if s := status(t, cs); s.State != "idle" {
		t.Errorf("status after release = %+v", s)
	}
	// 保持者でなければ何もしない。
	if res := callTool(t, cs, "release_control", nil); res.IsError {
		t.Errorf("release without holding failed: %s", res.text())
	}
	if e.ctl.callCount() != 0 {
		t.Error("lease tools must not go through Control.Do")
	}
}

// 操作系ツールは、リース未保持なら暗黙に取得する（FR-L04）。閲覧系・wait・リースのツールは取得しない。
func TestImplicitAcquisition(t *testing.T) {
	needLease := []struct {
		tool string
		args map[string]any
	}{
		{"mouse_move", map[string]any{"x": 1, "y": 1}},
		{"left_click", nil},
		{"right_click", nil},
		{"middle_click", nil},
		{"double_click", nil},
		{"triple_click", nil},
		{"left_click_drag", map[string]any{"from": map[string]any{"x": 1, "y": 1}, "to": map[string]any{"x": 2, "y": 2}}},
		{"scroll", map[string]any{"x": 1, "y": 1, "direction": "up", "amount": 1}},
		{"key", map[string]any{"keys": "enter"}},
		{"type", map[string]any{"text": "a"}},
		{"focus_window", map[string]any{"id": "1"}},
		{"clipboard_read", nil},
		{"clipboard_write", map[string]any{"text": "a"}},
		{"get_ui_tree", nil},
		{"find_ui_element", map[string]any{"name": "OK"}},
		{"wait_for", map[string]any{"title": "x", "state": "appear", "timeout_ms": 1000}},
		{"ui_action", map[string]any{"element_id": "uie:1:2:3", "action": "invoke"}},
	}
	for _, tt := range needLease {
		t.Run("acquires/"+tt.tool, func(t *testing.T) {
			e := newEnv(t)
			e.ctl.tree = sampleTree()
			cs := e.connect("c1")
			if res := callTool(t, cs, tt.tool, tt.args); res.IsError {
				t.Fatalf("%s: %s", tt.tool, res.text())
			}
			if s := status(t, cs); s.State != "held" || !s.Mine {
				t.Errorf("status after %s = %+v, want held by this session", tt.tool, s)
			}
		})
	}

	noLease := []struct {
		tool string
		args map[string]any
	}{
		{"get_screen_info", nil},
		{"screenshot", nil},
		{"cursor_position", nil},
		{"wait", map[string]any{"ms": 0}},
		{"list_windows", nil},
		{"get_control_status", nil},
		{"release_control", nil},
	}
	for _, tt := range noLease {
		t.Run("does not acquire/"+tt.tool, func(t *testing.T) {
			e := newEnv(t)
			cs := e.connect("c1")
			if res := callTool(t, cs, tt.tool, tt.args); res.IsError {
				t.Fatalf("%s: %s", tt.tool, res.text())
			}
			if _, held := e.leases.Holder(); held {
				t.Errorf("%s acquired the lease", tt.tool)
			}
		})
	}
}

func TestLeaseHeldByAnotherSession(t *testing.T) {
	e := newEnv(t)
	a, b := e.connect("a"), e.connect("b")

	if res := callTool(t, a, "mouse_move", map[string]any{"x": 1, "y": 1}); res.IsError {
		t.Fatal(res.text())
	}

	// 他のセッションの操作系ツールは lease_held_by_other。保持者の種別と表示名が structuredContent に入る。
	res := callTool(t, b, "mouse_move", map[string]any{"x": 2, "y": 2})
	if got := res.errCode(t); got != domain.CodeLeaseHeldByOther {
		t.Fatalf("code = %s, want lease_held_by_other", got)
	}
	var body errorBody
	res.decode(t, &body)
	if body.Holder == nil || *body.Holder != (holderBody{Kind: "mcp", Label: "client-a"}) {
		t.Errorf("holder = %+v", body.Holder)
	}
	if !strings.HasPrefix(res.text(), "lease_held_by_other: ") {
		t.Errorf("text = %q, want the code as a prefix (API 仕様 §3.4)", res.text())
	}

	// acquire_control も同じ。get_control_status は他者の保持を mine=false で見せる。
	if got := callTool(t, b, "acquire_control", nil).errCode(t); got != domain.CodeLeaseHeldByOther {
		t.Errorf("acquire_control code = %s", got)
	}
	if s := status(t, b); s.State != "held" || s.Mine || s.Holder == nil || s.Holder.Label != "client-a" {
		t.Errorf("b sees %+v", s)
	}
	if s := status(t, a); !s.Mine {
		t.Errorf("a sees %+v", s)
	}

	// 保持者でない b の release_control は何もしない。
	if res := callTool(t, b, "release_control", nil); res.IsError {
		t.Fatal(res.text())
	}
	if s := status(t, a); s.State != "held" || !s.Mine {
		t.Errorf("the lease was released by a non-holder: %+v", s)
	}

	// a が解放すれば b が取れる。
	callTool(t, a, "release_control", nil)
	if res := callTool(t, b, "left_click", nil); res.IsError {
		t.Errorf("b after release: %s", res.text())
	}
	if s := status(t, b); !s.Mine {
		t.Errorf("b sees %+v", s)
	}
}

// リースは MCP セッションに紐づく。同じクライアントの別セッションは別の保持者（FR-L05）。
func TestLeaseIsBoundToTheSession(t *testing.T) {
	e := newEnv(t)
	first, second := e.connect("same"), e.connect("same")
	callTool(t, first, "acquire_control", nil)

	if got := callTool(t, second, "mouse_move", map[string]any{"x": 1, "y": 1}).errCode(t); got != domain.CodeLeaseHeldByOther {
		t.Errorf("code = %s, want lease_held_by_other", got)
	}
	if s := status(t, second); s.Mine {
		t.Errorf("the second session shows the first session's lease as its own: %+v", s)
	}
}

func TestSessionCloseReleasesTheLease(t *testing.T) {
	e := newEnv(t)
	a := e.connect("a")
	callTool(t, a, "mouse_move", map[string]any{"x": 1, "y": 1}) // 暗黙取得
	e.waitEvent(func(ev domain.LeaseEvent) bool { return ev.To == domain.LeaseHeld })

	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	ev := e.waitEvent(isRelease)
	if ev.Reason != domain.ReleaseDisconnect {
		t.Errorf("reason = %q, want %q (FR-L05)", ev.Reason, domain.ReleaseDisconnect)
	}
	if _, held := e.leases.Holder(); held {
		t.Error("the lease is still held after the session closed")
	}
}

// 見張りはツールを呼んだセッションだけに張る。リースを持たないセッションの切断で、他者のリースは解放されない。
func TestClosingAnotherSessionKeepsTheLease(t *testing.T) {
	e := newEnv(t)
	a, b := e.connect("a"), e.connect("b")
	callTool(t, a, "acquire_control", nil)
	callTool(t, b, "get_control_status", nil)

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	// b の切断は a のリースに影響しない。a の呼び出しが通る＝b の切断の処理が終わった後も保持している。
	if s := status(t, a); s.State != "held" || !s.Mine {
		t.Errorf("a sees %+v", s)
	}
}

func TestCloseSessionsReleasesLeasesAndEndsSessions(t *testing.T) {
	e := newEnv(t)
	a := e.connect("a")
	callTool(t, a, "acquire_control", nil)

	if err := e.srv.CloseSessions(context.Background()); err != nil {
		t.Fatalf("CloseSessions: %v", err)
	}
	ev := e.waitEvent(isRelease)
	if ev.Reason != domain.ReleaseDisconnect {
		t.Errorf("reason = %q", ev.Reason)
	}
	// 閉じたセッションでの呼び出しは通らない（クライアントは再初期化が必要）。
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	if _, err := a.CallTool(ctx, &mcpsdk.CallToolParams{Name: "get_control_status"}); err == nil {
		t.Error("a call on a closed session succeeded")
	}
	// 再初期化すれば使える。
	again := e.connect("a")
	if s := status(t, again); s.State != "idle" {
		t.Errorf("status = %+v", s)
	}
}

func TestKillSwitchActive(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")
	callTool(t, cs, "acquire_control", nil)
	e.kill.active.Store(true)

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"get_screen_info", nil},
		{"screenshot", nil},
		{"cursor_position", nil},
		{"list_windows", nil},
		{"mouse_move", map[string]any{"x": 1, "y": 1}},
		{"left_click", nil},
		{"key", map[string]any{"keys": "enter"}},
		{"type", map[string]any{"text": "a"}},
		{"wait", map[string]any{"ms": 0}},
		{"clipboard_read", nil},
		{"get_ui_tree", nil},
		{"find_ui_element", map[string]any{"name": "OK"}},
		{"wait_for", map[string]any{"title": "x", "state": "appear", "timeout_ms": 1000}},
		{"ui_action", map[string]any{"element_id": "uie:1:2:3", "action": "invoke"}},
		{"acquire_control", nil},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			res := callTool(t, cs, tt.tool, tt.args)
			if got := res.errCode(t); got != domain.CodeKillSwitchActive {
				t.Errorf("code = %s, want kill_switch_active", got)
			}
		})
	}
}

// own_window の入力拒否は、puppet-remo のウィンドウの範囲（縮小座標の monitor と rect）を detail.own_windows に載せる。
func TestErrorOwnWindowDetailIsSerialized(t *testing.T) {
	e := newEnv(t)
	e.ctl.err = domain.ErrInputBlocked.
		WithMsg("the target is a Nefos Remote window").
		WithDetail("reason", domain.ReasonOwnWindow).
		WithDetail(service.DetailOwnWindows, []domain.OwnRegion{
			{Monitor: 0, Rect: domain.Rect{X: 784, Y: 0, W: 393, H: 442}},
			{Monitor: 1, Rect: domain.Rect{X: 0, Y: 10, W: 20, H: 30}},
		})
	cs := e.connect("c1")

	res := callTool(t, cs, "mouse_move", map[string]any{"x": 900, "y": 100})
	if got := res.errCode(t); got != domain.CodeInputBlocked {
		t.Fatalf("code = %s", got)
	}
	const want = `{"code":"input_blocked","message":"the target is a Nefos Remote window","detail":{"reason":"own_window","own_windows":[` +
		`{"monitor":0,"rect":{"x":784,"y":0,"width":393,"height":442}},` +
		`{"monitor":1,"rect":{"x":0,"y":10,"width":20,"height":30}}]}}`
	var wantBody any
	if err := json.Unmarshal([]byte(want), &wantBody); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.StructuredContent, wantBody) {
		t.Errorf("structuredContent =\n %#v\nwant\n %#v", res.StructuredContent, wantBody)
	}
	// 元のエラーの Detail は書き換えない。
	var de *domain.Error
	if !errors.As(e.ctl.err, &de) {
		t.Fatal("not a domain error")
	}
	if _, ok := de.Detail[service.DetailOwnWindows].([]domain.OwnRegion); !ok {
		t.Errorf("source detail was modified: %#v", de.Detail[service.DetailOwnWindows])
	}
}

func TestErrorMapping(t *testing.T) {
	wrapped := fmt.Errorf("while clicking: %w", domain.ErrInputBlocked.WithDetail("reason", "elevated_window"))
	tests := []struct {
		name        string
		err         error
		wantCode    domain.Code
		wantMessage string
		wantDetail  map[string]any
	}{
		{"lease_required", domain.ErrLeaseRequired, domain.CodeLeaseRequired, "the operation requires the control lease", nil},
		{"lease_revoked", domain.ErrLeaseRevoked, domain.CodeLeaseRevoked, "the lease was revoked", nil},
		{"kill_switch_active", domain.ErrKillSwitchActive, domain.CodeKillSwitchActive, "the kill switch is active", nil},
		{"invalid_coordinates", domain.ErrInvalidCoordinates.WithMsg("(9, 9) is outside the 10x10 screenshot").WithDetail("monitor", 0),
			domain.CodeInvalidCoordinates, "(9, 9) is outside the 10x10 screenshot", map[string]any{"monitor": float64(0)}},
		{"invalid_argument", domain.ErrInvalidArgument.WithMsg("bad"), domain.CodeInvalidArgument, "bad", nil},
		{"window_not_found", domain.ErrWindowNotFound, domain.CodeWindowNotFound, "window not found", nil},
		{"input_blocked wrapped", wrapped, domain.CodeInputBlocked, "input is blocked for this target", map[string]any{"reason": "elevated_window"}},
		{"desktop_unavailable", domain.ErrDesktopUnavailable, domain.CodeDesktopUnavailable, "the desktop is unavailable", nil},
		{"approval_denied", domain.ErrApprovalDenied, domain.CodeApprovalDenied, "the host denied the request", nil},
		{"approval_timeout", domain.ErrApprovalTimeout, domain.CodeApprovalTimeout, "no approval response within the time limit", nil},
		// ドメインエラーでないもの（想定外）は internal。内容はクライアントへ出さない（API 仕様 §2）。
		{"unexpected error", errors.New(`open C:\Users\secret\path: access denied`), domain.CodeInternal, "an internal error occurred", nil},
		{"internal domain error", domain.NewError(domain.CodeInternal, "stack: secret detail", nil), domain.CodeInternal, "an internal error occurred", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.ctl.err = tt.err
			cs := e.connect("c1")

			// 同じ失敗が、操作系（Do）と閲覧系（Screenshot）の両方で同じ形になる。
			for _, tool := range []struct {
				name string
				args map[string]any
			}{{"left_click", nil}, {"screenshot", nil}} {
				res := callTool(t, cs, tool.name, tool.args)
				if got := res.errCode(t); got != tt.wantCode {
					t.Fatalf("%s: code = %s, want %s", tool.name, got, tt.wantCode)
				}
				var body errorBody
				res.decode(t, &body)
				if body.Message != tt.wantMessage {
					t.Errorf("%s: message = %q, want %q", tool.name, body.Message, tt.wantMessage)
				}
				if want := fmt.Sprintf("%s: %s", tt.wantCode, tt.wantMessage); res.text() != want {
					t.Errorf("%s: text = %q, want %q", tool.name, res.text(), want)
				}
				if len(body.Detail) != len(tt.wantDetail) {
					t.Errorf("%s: detail = %v, want %v", tool.name, body.Detail, tt.wantDetail)
				}
				for k, v := range tt.wantDetail {
					if body.Detail[k] != v {
						t.Errorf("%s: detail[%s] = %v, want %v", tool.name, k, body.Detail[k], v)
					}
				}
				if strings.Contains(res.text(), "secret") {
					t.Errorf("%s: the error text leaks internal detail: %q", tool.name, res.text())
				}
			}
		})
	}
}

// 既定では keepalive の ping を送らない。GET ストリームを張らない（POST だけの）クライアントは ping に応えられず、
// 有効にすると、ツールを呼べている生きたセッションとリースを 3 回の ping の失敗（45 秒）で失う。
func TestPostOnlyClientKeepsItsSessionAndLeaseByDefault(t *testing.T) {
	e := newEnv(t)
	a := e.connect("a") // DisableStandaloneSSE: POST のみ
	if res := callTool(t, a, "acquire_control", nil); res.IsError {
		t.Fatal(res.text())
	}
	// keepalive を 20ms にした下のテストなら、これだけの間に 3 回の失敗でリースが解放される。
	quiet := time.After(300 * time.Millisecond)
wait:
	for {
		select {
		case ev := <-e.events:
			if isRelease(ev) {
				t.Fatalf("the lease was released (%s) although no ping is sent", ev.Reason)
			}
		case <-quiet:
			break wait
		}
	}
	if res := callTool(t, a, "get_control_status", nil); res.IsError {
		t.Fatalf("the session was closed: %s", res.text())
	}
	if _, held := e.leases.Holder(); !held {
		t.Error("the lease was released")
	}
}

// KeepAlive を有効にした場合、ping に応答できないセッションは閉じられ、リースが解放される。
func TestKeepAliveFailureReleasesTheLease(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.KeepAlive = 20 * time.Millisecond })
	a := e.connect("a")
	callTool(t, a, "acquire_control", nil)

	ev := e.waitEvent(isRelease)
	if ev.Reason != domain.ReleaseDisconnect {
		t.Errorf("reason = %q, want %q", ev.Reason, domain.ReleaseDisconnect)
	}
}

// 強制剥奪（FR-L06）された MCP セッションの操作系ツールは、取得し直すまで lease_revoked（409）を返す（FR-M17）。
// 暗黙には取得し直さない。get_control_status は idle を見せ、acquire_control で戻れる。
func TestRevokedSessionGetsLeaseRevokedUntilItAcquiresAgain(t *testing.T) {
	e := newEnv(t)
	a, b := e.connect("a"), e.connect("b")
	if res := callTool(t, a, "mouse_move", map[string]any{"x": 1, "y": 1}); res.IsError {
		t.Fatal(res.text())
	}

	if err := e.leases.Revoke(service.HostActor); err != nil {
		t.Fatal(err)
	}

	res := callTool(t, a, "left_click", nil)
	if got := res.errCode(t); got != domain.CodeLeaseRevoked {
		t.Fatalf("code = %s, want lease_revoked", got)
	}
	if !strings.HasPrefix(res.text(), "lease_revoked: ") {
		t.Errorf("text = %q, want the code as a prefix (API 仕様 §3.4)", res.text())
	}
	if got := domain.CodeLeaseRevoked.HTTPStatus(); got != 409 {
		t.Errorf("lease_revoked HTTP status = %d, want 409", got)
	}
	if got := callTool(t, a, "type", map[string]any{"text": "x"}).errCode(t); got != domain.CodeLeaseRevoked {
		t.Errorf("second call code = %s, want lease_revoked (it lasts until the next Acquire)", got)
	}
	if s := status(t, a); s.State != "idle" || s.Holder != nil || s.Mine {
		t.Errorf("status after the revoke = %+v, want idle", s)
	}
	if _, held := e.leases.Holder(); held {
		t.Error("a revoked session re-acquired the lease implicitly")
	}
	// 他のセッションは影響を受けず、暗黙に取得できる。
	if res := callTool(t, b, "mouse_move", map[string]any{"x": 1, "y": 1}); res.IsError {
		t.Fatalf("other session: %s", res.text())
	}
	callTool(t, b, "release_control", nil)

	// 取得し直せば戻る。
	if res := callTool(t, a, "acquire_control", nil); res.IsError {
		t.Fatalf("acquire_control after the revoke: %s", res.text())
	}
	if res := callTool(t, a, "left_click", nil); res.IsError {
		t.Errorf("left_click after acquiring again: %s", res.text())
	}
}

// get_control_status は保持者種別 web も見せる（FR-L06。web のリースを取得するのは viewer の子 Issue）。
func TestControlStatusShowsAWebHolder(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("c1")
	viewer := domain.Actor{Kind: domain.ActorWeb, ClientID: "client-v", Label: "laptop", SessionID: "viewer-1"}
	if _, err := e.leases.Acquire(context.Background(), viewer); err != nil {
		t.Fatal(err)
	}
	s := status(t, cs)
	if s.State != "held" || s.Mine || s.Holder == nil || *s.Holder != (holderBody{Kind: "web", Label: "laptop"}) {
		t.Errorf("status = %+v, want held by web 'laptop', not mine", s)
	}
	res := callTool(t, cs, "mouse_move", map[string]any{"x": 1, "y": 1})
	if got := res.errCode(t); got != domain.CodeLeaseHeldByOther {
		t.Fatalf("code = %s, want lease_held_by_other", got)
	}
	var body errorBody
	res.decode(t, &body)
	if body.Holder == nil || body.Holder.Kind != "web" {
		t.Errorf("holder = %+v, want kind web", body.Holder)
	}

	// ホストが剥奪すれば、web の保持者は消え、mcp は暗黙に取得できる。
	if err := e.leases.Revoke(service.HostActor); err != nil {
		t.Fatal(err)
	}
	if res := callTool(t, cs, "mouse_move", map[string]any{"x": 1, "y": 1}); res.IsError {
		t.Errorf("after revoking the web lease: %s", res.text())
	}
}
