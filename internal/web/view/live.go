package view

// このファイルはライブ操作（#313。FR-LV01〜LV11）の表示モデル。ホスト GUI（/live）とリモートの Web UI（/live）で同じ部品を使う。
// 指示の文・最終回答は利用者・外部由来なので、描画する側（templ）が HTML エスケープする。

// NavLive はサイドバーの「ライブ操作」。
const NavLive Nav = "live"

// LiveModeOption は方式の選択肢（操作する・教えるだけ）。
type LiveModeOption struct {
	Value   string // act | guide
	Label   string
	Hint    string
	Checked bool
}

// LivePanel は実行中（または直近に終わった）ライブ操作の状態。#live-panel を 1 秒ごとに差し替える。
// Rev は内容の版で、同じなら GET /live/panel は 204 を返して差し替えない（押しかけたボタンを、変化のない更新で奪わない）。
type LivePanel struct {
	Has         bool // 見せるタスクがある（無ければ案内だけ）
	Active      bool // 実行中・承認待ち
	StatusCode  string
	StatusLabel string
	Tone        BadgeTone
	ModeLabel   string
	Steps       string   // 実行したステップ数
	Marks       int      // 画面に出している印の数
	Heard       []string // 届けた指示（届いた順）
	Result      string   // 完了したときの最終回答（モデルの申告）
	ErrorCode   string
	ErrorLabel  string
	Rev         string
}

// LiveControls は指示の入力欄と停止ボタン（#live-controls）。実行中でなければ「始める」の入力欄だけ、実行中なら「足す」入力欄と停止ボタン（状態駆動）。
// Rev は実行中のタスクの ID（実行中でなければ空）で、変わったときだけ GET /live/panel が OOB で差し替える。
type LiveControls struct {
	Active bool
	TaskID string
	Rev    string
}

// LiveVoiceCard は声のカード（ホスト GUI だけ。リモートには置かない）。
type LiveVoiceCard struct {
	Consent   bool   // 同意済み
	ConsentAt string // 同意した日時（表示用。無ければ空）
	Available bool   // 声の入力を始められる（マイクのボタンを出す）
	Reason    string // 使えない理由のコード（service.VoiceReason*。Available が false のとき）
	Message   string // 使えない理由の説明
	Link      string // 理由を解消する画面への案内（エージェント設定など。無ければ空）
	LinkLabel string
}

// LivePage はライブ操作のページ。Voice が nil なら声のカードは出さず、HostOnlyNote（リモート。声はホストの画面だけ）を出す。
type LivePage struct {
	Chrome       Chrome // ホスト GUI だけ
	Modes        []LiveModeOption
	Controls     LiveControls
	Panel        LivePanel
	Voice        *LiveVoiceCard
	HostOnlyNote string // リモートで声が使えない理由（data-voice-reason="host_only"）
}
