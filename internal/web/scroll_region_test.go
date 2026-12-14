package web_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// B6（#299）: 横・縦にスクロールする枠（class に overflow-auto / overflow-x-auto）には、同じタグに atoms.ScrollRegion を付ける。
// 付け忘れると、枠に Tab で止まれず読み上げにも領域名が出ない（行にリンクのある表でも同じ）。
func TestScrollContainersCarryScrollRegion(t *testing.T) {
	scrolling := regexp.MustCompile(`class="(?:[^"]*[\s:])?overflow-(?:x-)?auto[\s"]`)
	found := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if !scrolling.MatchString(line) {
				continue
			}
			found++
			if !strings.Contains(line, "atoms.ScrollRegion(") {
				t.Errorf("%s:%d: overflow-auto / overflow-x-auto の枠に atoms.ScrollRegion が無い: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 正規表現が 1 件も当たらないと空振りのまま緑になる（現在 11 か所）。
	if found < 11 {
		t.Errorf("スクロールする枠が %d か所しか見つからない（11 か所以上のはず。正規表現を見直す）", found)
	}
}
