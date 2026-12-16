package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/service"
)

// GUIHandler はホスト GUI のハンドラ。Wails の AssetOptions.Handler に渡す。ソケットは開かない。
func (a *App) GUIHandler() http.Handler { return a.gui }

// RemoteHandler はリモートルーター。tailnet の IP の Listener が配信する（テストでは直接呼べる）。
func (a *App) RemoteHandler() http.Handler { return a.remote }

// KillSwitch はシェル（トレイ）が使うキルスイッチの窓口。
func (a *App) KillSwitch() KillSwitchControl { return a.kill }

// Bus は GUI・シェルが購読する通知。
func (a *App) Bus() *service.Bus { return a.bus }

// PendingRequests は保留中の接続要求の件数（トレイの表示に使う）。
func (a *App) PendingRequests(ctx context.Context) (int, error) {
	reqs, err := a.admin.PendingRequests(ctx)
	return len(reqs), err
}

// ServerStatus は tailnet・Listen の状態（GUI のダッシュボードと同じもの）。
func (a *App) ServerStatus(ctx context.Context) service.ServerStatus {
	return a.tracker.ServerStatus(ctx)
}

// allowedHosts は Host ヘッダーとして許す tailnet の IP・MagicDNS 名と、設定のポート（NFR-S02）。
func (a *App) allowedHosts() ([]string, int) {
	st := a.tracker.ServerStatus(context.Background())
	hosts := slices.Clone(st.TailnetIPs)
	if st.DNSName != "" {
		hosts = append(hosts, st.DNSName)
	}
	return hosts, int(a.port.Load())
}

// triggerKillSwitch はホットキー・トレイからのキルスイッチ。失敗は（段ごとの失敗を含めて）ログに残す。
// 発動状態は失敗しても変わらない（service.KillSwitch.Trigger の契約）。
func (a *App) triggerKillSwitch(source string) {
	if err := a.kill.Trigger(source); err != nil {
		a.log.Error("kill switch trigger reported errors", "source", source, "err", err)
	}
}

// SetQuit はアプリを終える関数を設定する（Wails の起動後。更新の適用の開始後に呼ばれる）。
func (a *App) SetQuit(quit func()) { a.quit.Store(&quit) }

// requestQuit は更新の適用の開始後にアプリを終える。呼び出し元（適用の HTTP ハンドラ）の応答を妨げないよう、別の goroutine で終える。
// SetQuit が済んでいなければ何もしない（インストーラは動いているので、ユーザーが手で終了する）。
func (a *App) requestQuit() {
	if q := a.quit.Load(); q != nil {
		go (*q)()
		return
	}
	a.log.Warn("the installer was started, but no quit function is set; quit the app manually")
}

// toast は GUI へ通知を出す（購読者がいなければ捨てられる）。
func (a *App) toast(level, msg string) {
	a.bus.Publish(service.Event{Topic: service.TopicToast, Data: service.Toast{Level: level, Message: msg}})
}

// onSettingsChange は設定の保存後に、影響のあるコンポーネントへ変更を渡す（HostSettingsConfig.OnChange）。
func (a *App) onSettingsChange(old, updated service.HostSettings) {
	if old.Port != updated.Port {
		a.log.Info("server port changed", "old", old.Port, "new", updated.Port)
		a.port.Store(int32(updated.Port))
		a.listen.Reload()
	}
	if old.KillSwitchHotkey != updated.KillSwitchHotkey {
		if err := a.hotkey.Bind(updated.KillSwitchHotkey); err != nil {
			a.log.Error("kill switch hotkey was not changed", "err", err)
			a.toast("error", "ホットキーを登録できませんでした。これまでのホットキーを使い続けます。（"+updated.KillSwitchHotkey+"）")
		}
	}
	if old.HostInputPauseEnabled != updated.HostInputPauseEnabled || old.HostInputPauseIdleSec != updated.HostInputPauseIdleSec {
		policy := service.HostInputPolicy{Enabled: updated.HostInputPauseEnabled, Idle: time.Duration(updated.HostInputPauseIdleSec) * time.Second}
		if err := a.hostPause.SetPolicy(policy); err != nil {
			a.log.Error("host input pause settings were not changed", "err", err)
		} else if err := a.hostInput.Apply(policy.Enabled); err != nil {
			a.log.Error("host input watcher was not changed", "err", err)
			a.toast("error", "ホストの操作の検知を開始できませんでした。リモートの入力は一時停止されません。")
		}
	}
	if old.LeaseIdleTimeoutSec != updated.LeaseIdleTimeoutSec {
		if err := a.leases.SetIdleTimeout(time.Duration(updated.LeaseIdleTimeoutSec) * time.Second); err != nil {
			a.log.Error("lease idle timeout was not changed", "err", err)
		}
	}
}

// Start は常駐の処理を動かす: リース変化の通知、tailscaled の監視、リモートルーターの Listen、保守、ホットキー。
// ctx の終了または Shutdown で止まる。1 度しか呼べない。
func (a *App) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	if a.started || a.stopped {
		a.mu.Unlock()
		cancel()
		return errors.New("app: Start was already called, or the app is shut down")
	}
	a.started = true
	a.cancel = cancel
	a.mu.Unlock()

	// 前回の実行で残った実行中・承認待ちのタスクを aborted にする（NFR-A08）。Listener（MCP の受付）・Agent を動かす前に、同期で行う
	// （Maintenance.Run に任せると、先に動き出したタスクを巻き込みうる。Run は回収済みなら回収しない）。失敗しても起動は続ける。
	if _, err := a.maint.AbortActiveTasks(runCtx); err != nil {
		a.log.Error("task recovery failed", "err", err)
	}

	bridgeDone := service.BridgeLeaseEvents(runCtx, a.leases, a.bus)
	a.spawn(func() { <-bridgeDone })
	// エージェントのタスクのリースが他者の操作（強制剥奪・アイドルタイムアウト・切断・キルスイッチ）で解放されたら、そのタスクを
	// 中断する（FR-L08）。購読は Watch の中で済む（これより後の解放は取りこぼさない）。
	agentWatchDone := a.agent.Watch(runCtx)
	a.spawn(func() { <-agentWatchDone })
	// 承認ダイアログ（FR-H05）。購読は Watch の中で済む（ここより後の承認要求は取りこぼさない）。runCtx の終了（Shutdown）で、
	// 開いているダイアログを閉じてから戻る。
	dialogsDone := a.dialogs.Watch(runCtx)
	a.spawn(func() { <-dialogsDone })
	// 操作中オーバーレイ（#69）。購読は Watch の中で済む。runCtx の終了（Shutdown）で、出しているオーバーレイを隠してから戻る。
	overlayDone := a.overlay.Watch(runCtx)
	a.spawn(func() { <-overlayDone })
	a.spawn(func() {
		if err := a.tracker.Run(runCtx); err != nil {
			a.log.Error("tailscaled status tracker stopped", "err", err)
		}
	})
	a.spawn(func() { a.maint.Run(runCtx) })
	// ホストの実入力による一時停止（#270）。検知は設定が有効の間だけ動かす。止まる停止の再開の監査は Run が遅れずに書く。
	// 検知を始められなくてもアプリは動かす（一時停止が効かないだけ）。
	if err := a.hostInput.Apply(a.hostPause.Policy().Enabled); err != nil {
		a.log.Error("host input watcher is not active; remote input will not pause for host input", "err", err)
		a.toast("error", "ホストの操作の検知を開始できませんでした。リモートの入力は一時停止されません。")
	}
	a.spawn(func() { a.hostPause.Run(runCtx) })
	// 起動の 1 分後と 6 時間ごとに新版を確認する（dev ビルドは何もしない）。止めるのは Shutdown。
	a.updater.Start()
	a.spawn(func() { _ = a.listen.Run(runCtx) }) // 異常終了は supervisor がログに残す

	// ホットキーの登録に失敗しても（他のアプリが同じキーを使っているなど）、アプリは動かす。
	// トレイとダッシュボードのキルスイッチは使える。
	if err := a.hotkey.Bind(a.initialKey); err != nil {
		a.log.Error("kill switch hotkey is not active; use the tray or the dashboard", "err", err)
		a.toast("error", "キルスイッチのホットキーを登録できませんでした。トレイまたはダッシュボードから発動できます。")
	} else {
		a.log.Info("kill switch hotkey registered", "hotkey", a.initialKey)
	}
	return nil
}

func (a *App) spawn(fn func()) {
	a.running.Add(1)
	go func() {
		defer a.running.Done()
		fn()
	}()
}

// Shutdown はアプリを止める（docs/components/overview.md §9 の終了順）: ホットキーの解除 → Listener の停止 → エージェントのタスクの中断 →
// MCP セッション・WebSocket を閉じる → リースの解放 → 押下中の入力の解放 → 監査のキューの書き切り → 資源（DB など）を閉じる。
// 各段の失敗は後続を止めず、まとめて返す。複数回呼んでもよい（2 回目以降は何もしない）。
func (a *App) Shutdown(ctx context.Context) error {
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return nil
	}
	a.stopped = true
	cancel := a.cancel
	a.mu.Unlock()
	a.log.Info("puppet-remo is shutting down")

	var errs []error
	a.hotkey.Close()
	a.hostInput.Close()
	if cancel != nil {
		cancel()
	}
	if err := waitGroup(ctx, &a.running); err != nil {
		errs = append(errs, fmt.Errorf("stop background tasks: %w", err))
	}
	a.updater.Close()
	// 声の入力のセッション（OpenAI Realtime への接続）を閉じる（タスクの中断より先に、新しい発話でタスクが始まらないようにする。#313）。
	if err := a.live.Close(ctx); err != nil {
		errs = append(errs, fmt.Errorf("close the voice sessions: %w", err))
	}
	// 実行中のエージェントのタスクを中断し、終了状態の保存・押下中の入力の解放・リースの解放が済むのを待つ（受付を止めたあと。docs §9）。
	if err := a.agent.Close(ctx); err != nil {
		errs = append(errs, fmt.Errorf("cancel the agent task: %w", err))
	}
	// ChatGPT のサインインの受信口（開いていれば）を閉じ、Codex の app-server（動いていれば）を止める（API §7.6。#247）。
	a.chatgpt.Close()
	if err := a.codex.Close(ctx); err != nil {
		errs = append(errs, fmt.Errorf("stop the codex app-server: %w", err))
	}
	if err := a.mcp.CloseSessions(ctx); err != nil {
		errs = append(errs, fmt.Errorf("close mcp sessions: %w", err))
	}
	a.ws.Close()
	a.leases.ReleaseAll(string(domain.ReleaseDisconnect))
	if err := a.cfg.Platform.Input.ReleaseAll(); err != nil {
		errs = append(errs, fmt.Errorf("release held input: %w", err))
	}
	if err := a.audit.Close(ctx); err != nil {
		errs = append(errs, fmt.Errorf("flush audit: %w", err))
	}
	for _, c := range a.cfg.Closers {
		if err := c.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close resource: %w", err))
		}
	}
	return errors.Join(errs...)
}

// waitGroup は wg の完了を、ctx の期限まで待つ。
func waitGroup(ctx context.Context, wg *sync.WaitGroup) error {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
