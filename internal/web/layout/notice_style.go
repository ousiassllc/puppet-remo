package layout

import (
	"crypto/sha256"
	"encoding/base64"
)

// NoticeStyle は RemoteNotice の <style> の中身（固定の CSS）。
//
// 未登録デバイスには /static/* が 403 で、app.css も Web フォントも配信できない。そこで待機ページだけが、最小のスタイルをインラインで持つ
// （docs/architecture/frontend.md §8.4「承認済みの逸脱」・§7.1）。CSP は 'unsafe-inline' ではなく、この文字列の SHA-256 ハッシュ
// （NoticeStyleHash）を style-src に足して通す。1 バイトでも変えるとハッシュが変わるので、CSS はここ 1 か所にだけ書く。
//
// 値は app.css のトークンと同じ 16 進: --ink・--mute・--page（ページの地。ライト #f5f5f4（--bone）・ダーク #0e0e0e。--surface はカード用でここでは使わない）。余白は 4px 基準（--s-*）。
// ダークの地は app.css の .page-glow（光・フェード・粒の 5 枚。C9）のうち、光 2 枚と上下のフェード 2 枚を body::before 1 枚で出す（粒は省く。承認済みの逸脱。docs §8.4 C9）。
// 光は blur(64px) の円の代わりに、同じ位置・大きさの radial-gradient に opacity を畳み込んだ色（右上 .45 × .18、左下 .4 × .10）で描く。
// 粒の SVG は xmlns に外部 URL（http://www.w3.org/…）を持つ data: URI になり、待機ページは外部を参照しない（pages_test.go が "http://" を禁じる）ので持たない。
// スクロールバー（ガイド「スクロールバー」。B1・B2）は app.css の @layer base と同じ形（8px・thumb --mute・矢印なし・forced-colors では OS 標準）。
// ページ全体（:root）のスクロールにだけ掛ける。ビューアの画面を除く :not(remo-screen-viewer) は、このページに無いので要らない。
// フォントはシステムフォント（Web フォントは使わない）。見出し（役割クラス .pg-t。h1 の要素セレクタには置かない。T6）は xl 24px SemiBold、本文は base 16px Regular。
const NoticeStyle = `
:root { --ink: #050505; --mute: #6b6b6e; --page: #f5f5f4; }
@media (prefers-color-scheme: dark) {
  :root { --ink: #ffffff; --mute: #8b8b8e; --page: #0e0e0e; }
  body::before { content: ""; position: fixed; inset: 0; pointer-events: none; background: radial-gradient(circle 60vh at calc(125vw - 60vh) 27vh, rgba(245, 245, 244, 0.081), transparent 60%), radial-gradient(circle 50vh at calc(50vh - 25vw) 83vh, rgba(245, 245, 244, 0.04), transparent 65%), linear-gradient(to bottom, rgba(14, 14, 14, 0.85), transparent 40px), linear-gradient(to top, rgba(14, 14, 14, 0.9), transparent 48px); }
}
body { margin: 0; padding: 16px; background: var(--page); color: var(--ink); font-family: system-ui, sans-serif; font-size: 16px; font-weight: 400; line-height: 1.8; }
main { position: relative; z-index: 1; max-width: 80rem; margin: 0 auto; }
.pg-t { margin: 0 0 8px; font-size: 24px; font-weight: 600; line-height: 1.5; }
p { margin: 0; }
p + p { margin-top: 16px; }
@media (min-width: 48rem) { body { padding: 24px; } }
@media (forced-colors: none) {
  :root { scrollbar-width: thin; scrollbar-color: var(--mute) transparent; }
  @supports selector(::-webkit-scrollbar) {
    :root { scrollbar-width: auto; scrollbar-color: auto; }
    ::-webkit-scrollbar { width: 8px; height: 8px; }
    ::-webkit-scrollbar-track, ::-webkit-scrollbar-corner { background: transparent; }
    ::-webkit-scrollbar-button { display: none; }
    ::-webkit-scrollbar-thumb { background: var(--mute); border-radius: 999px; }
    ::-webkit-scrollbar-thumb:hover { background: color-mix(in srgb, var(--ink) 35%, var(--mute)); }
    ::-webkit-scrollbar-thumb:active { background: color-mix(in srgb, var(--ink) 65%, var(--mute)); }
  }
}
`

// NoticeStyleHash は NoticeStyle の CSP のハッシュソース（'sha256-…'）。
func NoticeStyleHash() string {
	sum := sha256.Sum256([]byte(NoticeStyle))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
