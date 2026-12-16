package domain

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// このファイルはライブ操作モード（#313）の型。声や文字でその場で指示して、画面を見ながら即操作する。
// 内蔵エージェントのタスク（Task）に「方式（LiveMode）」と「印（Mark）」を足したもので、キルスイッチ・リース・Judge・承認はそのまま使う。

// LiveMode はライブ操作の方式。
type LiveMode string

const (
	// LiveModeAct は指示に合わせてクリック・入力・スクロールを続けて行う（印も出せる）。
	LiveModeAct LiveMode = "act"
	// LiveModeGuide は操作しない。「どこを押せばいい？」に、画面に印を出して教えるだけ（入力の操作は実行前に拒否する）。
	LiveModeGuide LiveMode = "guide"
)

// Valid は定義済みの方式か。
func (m LiveMode) Valid() bool { return m == LiveModeAct || m == LiveModeGuide }

// MarkKind は印の種類。
type MarkKind string

const (
	MarkCircle MarkKind = "circle" // At を中心にした丸（Text があれば丸の脇に短い文字）
	MarkArrow  MarkKind = "arrow"  // At から To へ向かう矢印（矢の先が To。Text があれば At の脇に短い文字）
	MarkText   MarkKind = "text"   // At に短い文字（Text 必須）
)

// 印の上限。1 回の annotate で出せる数と、文字の長さ。
const (
	MaxMarks         = 8
	MaxMarkTextRunes = 40
)

// Mark は画面の上に出す印 1 つ。座標は Op と同じ縮小スクリーンショットの座標（プライマリモニター。FR-G06）で、
// 物理座標への変換は印を出す側（service の Marks）が Monitor.ScaledToPhysical で行う。
type Mark struct {
	Kind MarkKind
	At   Point
	To   *Point // arrow のときだけ（矢の先）
	Text string // text は必須、circle・arrow は任意。MaxMarkTextRunes 文字まで
}

// Validate は印の形を検査する（座標が画面の中かは変換する側が見る）。
func (m Mark) Validate() error {
	if n := utf8.RuneCountInString(m.Text); n > MaxMarkTextRunes {
		return fmt.Errorf("mark text must be at most %d characters", MaxMarkTextRunes)
	}
	switch m.Kind {
	case MarkCircle:
		if m.To != nil {
			return fmt.Errorf("a circle mark has no end point")
		}
	case MarkArrow:
		if m.To == nil {
			return fmt.Errorf("an arrow mark needs an end point")
		}
	case MarkText:
		if m.To != nil {
			return fmt.Errorf("a text mark has no end point")
		}
		if m.Text == "" {
			return fmt.Errorf("a text mark needs text")
		}
	default:
		return fmt.Errorf("unknown mark kind %q", string(m.Kind))
	}
	return nil
}

// Annotate は画面に印を出す関数ツール annotate の呼び出し（ライブ操作だけ。入力ではなく、ホストの画面の上に描くだけ）。
// Marks は今の印をすべて置き換える（空なら全部消す）。MaxMarks まで。Control.Do は通さず、タスクのループが直接扱う。
type Annotate struct{ Marks []Mark }

func (Annotate) isOp() {}

// Validate は Marks の数と各印を検査する。
func (a Annotate) Validate() error {
	if len(a.Marks) > MaxMarks {
		return fmt.Errorf("at most %d marks", MaxMarks)
	}
	for i, m := range a.Marks {
		if err := m.Validate(); err != nil {
			return fmt.Errorf("mark %d: %w", i+1, err)
		}
	}
	return nil
}

// ScreenMark は物理座標（仮想デスクトップ）に変換した印。オーバーレイ（platform の描画）が受け取る。
type ScreenMark struct {
	Kind MarkKind
	At   Point
	To   *Point
	Text string
}

// Confirm はライブ操作の関数ツール confirm_with_owner の呼び出し: 送金・メッセージ送信・削除など取り返しのつかない操作の前に、
// ホスト所有者の承認を求める（今の承認の仕組み。ApprovalKindJudgeAction のダイアログ）。Summary は 200 文字まで。入力ではないので Control.Do は通さず、
// タスクのループが直接扱う。拒否・無応答はタスクの終了（approval_denied・approval_timeout）。
type Confirm struct{ Summary string }

func (Confirm) isOp() {}

// MaxConfirmSummaryRunes は Confirm.Summary の上限。
const MaxConfirmSummaryRunes = 200

// stopPhrases は「止めて」の類の文（正規化後に完全一致したときだけ止める。部分一致にすると「止めないで」「ストップウォッチを開いて」も止まる）。
var stopPhrases = map[string]bool{
	"stop": true, "stop it": true, "stop please": true, "please stop": true, "cancel": true, "abort": true, "halt": true,
	"止めて": true, "止めてください": true, "とめて": true, "とめてください": true, "止まって": true, "止まれ": true, "やめて": true, "やめてください": true,
	"中止": true, "中止して": true, "中止してください": true, "ストップ": true, "ストップして": true, "キャンセル": true, "キャンセルして": true,
	"もういい": true, "もういいです": true, "ちょっと待って": true, "待って": true,
}

// IsStopPhrase は s が「止めて」の類の文か（ライブ操作の Steer が、モデルに渡さず確実にタスクを中断するための決め打ち）。
// 前後の空白・句読点・感嘆符・全角半角・大文字小文字の違いは無視する。
func IsStopPhrase(s string) bool {
	return stopPhrases[normalizeStop(s)]
}

// MaybeStopPhrase は s が「止めて」の類の文か、その途中（先頭の一部。文字起こしは話しながら少しずつ伸びる）か。
// 話している途中の文字からタスクを始めるかの判定に使う（「ストップして」の途中の「ストップ」で始めない）。
// 「ストップウォッチ」のように、止めて系の文の先頭に合っても続きが別の文になったものは false（伸びた時点で判定し直す）。
func MaybeStopPhrase(s string) bool {
	n := normalizeStop(s)
	if n == "" {
		return false
	}
	for p := range stopPhrases {
		if strings.HasPrefix(p, n) {
			return true
		}
	}
	return false
}

// normalizeStop は止めて系の判定のための正規化（前後の空白・句読点・記号を除き、全角半角・大文字小文字・空白の幅を揃える）。
func normalizeStop(s string) string {
	n := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) && r != ' ' && r != '\u3000':
			return -1
		case r == '\u3000':
			return ' '
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			return -1
		}
		return unicode.ToLower(r)
	}, norm(s))
	return strings.TrimSpace(strings.Join(strings.Fields(n), " "))
}

// norm は全角の英数字（U+FF01〜U+FF5E）を半角にする。
func norm(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0xFF01 && r <= 0xFF5E {
			return r - 0xFEE0
		}
		return r
	}, s)
}
