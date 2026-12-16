package domain

import (
	"strings"
	"testing"
)

func TestIsStopPhrase(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"止めて", true},
		{"止めて！", true},
		{"  止めてください。 ", true},
		{"とめて", true},
		{"ストップ", true},
		{"ストップして", true},
		{"中止", true},
		{"キャンセル", true},
		{"やめて", true},
		{"もういい", true},
		{"stop", true},
		{"Stop!", true},
		{"ＳＴＯＰ", true},
		{"please   stop.", true},
		{"STOP IT", true},
		{"cancel", true},
		{"止めて\n", true},
		// 部分一致・別の依頼は止めない。
		{"ストップウォッチを開いて", false},
		{"止めないで", false},
		{"止めて、保存して", false},
		{"動画を止めて", false},
		{"stopwatch", false},
		{"don't stop", false},
		{"キャンセルボタンを押して", false},
		{"", false},
		{"   ", false},
		{"！！", false},
	}
	for _, tc := range cases {
		if got := IsStopPhrase(tc.in); got != tc.want {
			t.Errorf("IsStopPhrase(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMaybeStopPhrase(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"ストップ", true},
		{"ストッ", true},
		{"ストップして", true},
		{"ストップして。", true},
		{"cancel", true},
		{"stop pl", true},
		{"ＳＴＯ", true},
		{"やめてくださ", true},
		// 続きが別の文になったものは、始めてよい。
		{"ストップウォッチを開いて", false},
		{"メモ帳を開いて", false},
		{"stopwatch", false},
		{"止めて、保存して", false},
		{"", false},
		{"  ！ ", false},
	}
	for _, tc := range cases {
		if got := MaybeStopPhrase(tc.in); got != tc.want {
			t.Errorf("MaybeStopPhrase(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestLiveModeValid(t *testing.T) {
	for m, want := range map[LiveMode]bool{LiveModeAct: true, LiveModeGuide: true, "": false, "ACT": false, "observe": false} {
		if got := m.Valid(); got != want {
			t.Errorf("%q.Valid() = %v, want %v", m, got, want)
		}
	}
}

func TestAnnotateValidate(t *testing.T) {
	end := &Point{X: 1, Y: 2}
	circle := Mark{Kind: MarkCircle, At: Point{X: 1, Y: 1}}
	cases := []struct {
		name string
		a    Annotate
		ok   bool
	}{
		{"空は全部消す", Annotate{}, true},
		{"circle", Annotate{Marks: []Mark{circle}}, true},
		{"arrow", Annotate{Marks: []Mark{{Kind: MarkArrow, To: end}}}, true},
		{"text", Annotate{Marks: []Mark{{Kind: MarkText, Text: "ここ"}}}, true},
		{"text は 40 文字まで", Annotate{Marks: []Mark{{Kind: MarkText, Text: strings.Repeat("あ", MaxMarkTextRunes)}}}, true},
		{"text が 41 文字", Annotate{Marks: []Mark{{Kind: MarkText, Text: strings.Repeat("あ", MaxMarkTextRunes+1)}}}, false},
		{"arrow に終点なし", Annotate{Marks: []Mark{{Kind: MarkArrow}}}, false},
		{"circle に終点", Annotate{Marks: []Mark{{Kind: MarkCircle, To: end}}}, false},
		{"text に text なし", Annotate{Marks: []Mark{{Kind: MarkText}}}, false},
		{"未知の種類", Annotate{Marks: []Mark{{Kind: "star"}}}, false},
		{"8 個まで", Annotate{Marks: repeatMark(circle, MaxMarks)}, true},
		{"9 個", Annotate{Marks: repeatMark(circle, MaxMarks+1)}, false},
	}
	for _, tc := range cases {
		if err := tc.a.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}

func repeatMark(m Mark, n int) []Mark {
	out := make([]Mark, n)
	for i := range out {
		out[i] = m
	}
	return out
}
