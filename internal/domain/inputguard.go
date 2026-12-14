package domain

import (
	"slices"
	"strings"
)

// 入力を拒否する宛先の reason（ErrInputBlocked の Detail["reason"]。API 仕様 §3.4）。
const (
	ReasonOwnWindow      = "own_window"
	ReasonElevatedWindow = "elevated_window"
)

// InputBlockReason は w への入力を拒否する理由（ReasonOwnWindow / ReasonElevatedWindow）を返す。拒否しないウィンドウは空文字。
// 自ウィンドウかつ昇格のときは自ウィンドウを優先する。CheckInputTarget と list_windows の blocked の印が同じ規則を使う。
// 自ウィンドウでも、クリックスルーの操作中オーバーレイ（Overlay）だけは拒否しない（入力は下のウィンドウへ通るため。#69）。
// ダイアログなどそのほかの自ウィンドウは、オーバーレイの下にあっても own_window のまま拒否する
// （そのため WindowManager.At はオーバーレイを飛ばして、下の実ウィンドウを返す）。
func InputBlockReason(w WindowInfo) string {
	switch {
	case w.Own && w.Overlay:
		return ""
	case w.Own:
		return ReasonOwnWindow
	case w.Elevated:
		return ReasonElevatedWindow
	}
	return ""
}

// CheckInputTarget は、入力の宛先ウィンドウに対する InputGuard の判定規則（NFR-S06）。
// 自プロセスのウィンドウ（ホスト GUI・承認ダイアログ。クリックスルーのオーバーレイを除く）と、昇格ウィンドウ（UIPI で入力できない）を
// ErrInputBlocked で拒否する。ウィンドウの事実（Own・Elevated）は platform が返す。
func CheckInputTarget(w WindowInfo) error {
	switch InputBlockReason(w) {
	case ReasonOwnWindow:
		return ErrInputBlocked.
			WithMsg("the target is a Nefos Remote window").
			WithDetail("reason", ReasonOwnWindow)
	case ReasonElevatedWindow:
		return ErrInputBlocked.
			WithMsg("the target window is elevated (UIPI)").
			WithDetail("reason", ReasonElevatedWindow).
			WithDetail("window_id", w.ID)
	}
	return nil
}

// CheckUIActionTarget は、UI Automation のパターンで要素を操作する ui_action の宛先ウィンドウに対する規則（NFR-S06）。
// 入力と同じく昇格ウィンドウ（UIPI）は拒否し、自ウィンドウは、クリックスルーのオーバーレイも含めて拒否する
// （ui_action は座標を通らないので、オーバーレイの下へ入力が抜ける理屈が成り立たない。ホスト GUI の部品を AI が操作してはならない）。
func CheckUIActionTarget(w WindowInfo) error {
	if w.Own {
		return CheckObserveTarget(w)
	}
	return CheckInputTarget(w)
}

// CheckObserveTarget は、ウィンドウの内容を読む操作（UI ツリー）に対する規則。
// 自ウィンドウは、設定値・API キーの入力欄を AI に見せないために拒否する（NFR-S06）。昇格ウィンドウは読み取りのみで入力しないため拒否しない。
func CheckObserveTarget(w WindowInfo) error {
	if w.Own {
		return ErrInputBlocked.
			WithMsg("the target is a Nefos Remote window").
			WithDetail("reason", ReasonOwnWindow)
	}
	return nil
}

// CheckKeyCombo は、送ってはならないキーの組み合わせを拒否する。
// Ctrl+Alt+Delete（SAS）は注入できず、セキュアデスクトップへ遷移させるため ErrInputBlocked とする（API 仕様 §3.3）。
func CheckKeyCombo(k KeyCombo) error {
	if k.Key == "delete" && slices.Contains(k.Mods, ModCtrl) && slices.Contains(k.Mods, ModAlt) {
		return ErrInputBlocked.
			WithMsg("ctrl+alt+delete (secure attention sequence) cannot be sent").
			WithDetail("reason", "secure_attention_sequence")
	}
	return nil
}

// CheckKeyEvent は、Web UI のキー 1 つの down / up に対する CheckKeyCombo 相当の規則。
// Ctrl と Alt が押された状態の Delete（SAS）は ErrInputBlocked とする。Delete は KeyboardEvent の code か key で判定する。
func CheckKeyEvent(e KeyEvent) error {
	if e.Code == "Delete" || strings.EqualFold(e.Key, "delete") {
		return CheckKeyCombo(KeyCombo{Mods: e.Mods, Key: "delete"})
	}
	return nil
}
