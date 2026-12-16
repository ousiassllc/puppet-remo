package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// このファイルは OpenAI Realtime API の文字起こしセッション（WebSocket）のクライアント（ライブ操作の声の入力。FR-LV09）。
// 音声（16bit PCM・24kHz・モノラル・リトルエンディアン）を送り、話しながら増える文字（delta）と確定した発話（completed）を受け取る。
// API キー・音声・文字起こしの本文は、エラー・ログのどこにも出さない（件数とコードだけ。NFR-S14）。

// 既定値。
const (
	// DefaultRealtimeURL は Realtime API の WebSocket のベース URL。
	DefaultRealtimeURL = "wss://api.openai.com/v1/realtime"
	// DefaultRealtimeModel は文字起こしのモデル。
	DefaultRealtimeModel = "gpt-4o-transcribe"
	// DefaultRealtimeLanguage は文字起こしの言語（ISO-639-1）。
	DefaultRealtimeLanguage = "ja"
	// DefaultRealtimeDialTimeout は接続（WebSocket の握手）の上限。
	DefaultRealtimeDialTimeout = 15 * time.Second

	// MaxRealtimeAppendBytes は Append 1 回の音声の上限。
	MaxRealtimeAppendBytes = 1 << 20

	realtimeWriteTimeout = 10 * time.Second
	realtimeCloseGrace   = 2 * time.Second
	realtimeReadLimit    = 1 << 20
	realtimeEventBuffer  = 64
	maxRealtimeCodeRunes = 64
)

// ErrRealtimeClosed は閉じた（または接続が切れた）セッションへの Append。
var ErrRealtimeClosed = errors.New("openai: realtime session closed")

// ErrRealtimeAudioTooLarge は Append 1 回の音声が MaxRealtimeAppendBytes を超えた。
var ErrRealtimeAudioTooLarge = errors.New("openai: realtime audio chunk too large")

// RealtimeConfig は NewRealtime の設定。ゼロ値は本番の既定。
type RealtimeConfig struct {
	// BaseURL は Realtime API の URL（既定 DefaultRealtimeURL）。テスト用に http(s) の URL も受け付け、ws(s) に読み替える。
	BaseURL string
	// HTTPClient は握手に使うクライアント（テスト用の差し替え口）。nil なら http.DefaultClient 相当。Authorization を伏せる safeTransport で包む。
	HTTPClient *http.Client
	// Model は文字起こしのモデル（既定 DefaultRealtimeModel）、Language は言語（既定 DefaultRealtimeLanguage）。
	Model    string
	Language string
	// DialTimeout は接続の上限（既定 DefaultRealtimeDialTimeout）。
	DialTimeout time.Duration
}

// Realtime は Realtime API の文字起こしの窓口。
type Realtime struct {
	key func(ctx context.Context) (string, error)
	cfg RealtimeConfig
	// dialURL は Open が接続する ws(s) の URL（NewRealtime が作る。BaseURL が不正なら空で、Open が失敗する）。
	dialURL string
	urlErr  error
}

// NewRealtime は Realtime を作る。key は Open のたびに呼ばれる（キーを保持しない。実体は SecretStore の puppet-remo/openai）。
// 組み立てるだけで、通信も goroutine も起動しない。
func NewRealtime(key func(ctx context.Context) (string, error), cfg RealtimeConfig) *Realtime {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultRealtimeURL
	}
	if cfg.Model == "" {
		cfg.Model = DefaultRealtimeModel
	}
	if cfg.Language == "" {
		cfg.Language = DefaultRealtimeLanguage
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = DefaultRealtimeDialTimeout
	}
	r := &Realtime{key: key, cfg: cfg}
	r.dialURL, r.urlErr = realtimeDialURL(cfg.BaseURL)
	return r
}

// realtimeDialURL は base を WebSocket の URL にし、intent=transcription を付ける。
func realtimeDialURL(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", errors.New("openai: invalid realtime base URL")
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", errors.New("openai: invalid realtime base URL")
	}
	q := u.Query()
	q.Set("intent", "transcription")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// RealtimeEventType は RealtimeEvent の種類。
type RealtimeEventType string

const (
	RealtimeSpeechStarted RealtimeEventType = "speech_started" // VAD が話し始めを検出した
	RealtimeSpeechStopped RealtimeEventType = "speech_stopped" // VAD が話し終わりを検出した
	RealtimeDelta         RealtimeEventType = "delta"          // 話している途中の文字（ItemID・Text。差分）
	RealtimeCompleted     RealtimeEventType = "completed"      // 確定した発話（ItemID・Text。全文）
	RealtimeError         RealtimeEventType = "error"          // サーバーからのエラー（Code）
	RealtimeClosed        RealtimeEventType = "closed"         // 接続が切れた（相手が閉じた・通信の失敗。Close を呼んだときは出ない）
)

// RealtimeEvent はセッションが受け取った通知 1 件。Delta・Completed は ItemID と Text、Error は Code を持つ。
// Code は英数字と . _ - だけの短い文字列に整えてあり、メッセージ本文・キーは含まない。
type RealtimeEvent struct {
	Type   RealtimeEventType
	ItemID string
	Text   string
	Code   string
}

// RealtimeSession は開いた文字起こしのセッション（WebSocket 1 本）。
type RealtimeSession struct {
	conn   *websocket.Conn
	cancel context.CancelFunc

	writeMu sync.Mutex // 書き込みの直列化

	events  chan RealtimeEvent
	closing chan struct{} // Close が呼ばれたら閉じる
	done    chan struct{} // 読み取りのループが終わったら閉じる

	closeOnce sync.Once
}

// Open は文字起こしのセッションを開く。接続し、transcription_session.update を送ってから返す。
// ctx はセッションの寿命（取り消すとセッションは閉じる）。HTTP 401（キー無効）は errors.Is(err, ErrUnauthorized)。
func (r *Realtime) Open(ctx context.Context) (*RealtimeSession, error) {
	if r.urlErr != nil {
		return nil, r.urlErr
	}
	key, err := r.key(ctx)
	if err != nil {
		return nil, fmt.Errorf("openai: read api key: %w", err)
	}
	if key == "" {
		return nil, errors.New("openai: api key is empty")
	}

	dialCtx, cancelDial := context.WithTimeout(ctx, r.cfg.DialTimeout)
	defer cancelDial()
	conn, res, err := websocket.Dial(dialCtx, r.dialURL, &websocket.DialOptions{
		HTTPClient: r.httpClient(),
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + key},
			"OpenAI-Beta":   []string{"realtime=v1"},
		},
	})
	if err != nil {
		if res != nil && res.StatusCode >= 400 {
			return nil, newAPIError(res, key)
		}
		return nil, newRequestError(err, key)
	}
	conn.SetReadLimit(realtimeReadLimit)

	sctx, cancel := context.WithCancel(ctx)
	s := &RealtimeSession{
		conn:    conn,
		cancel:  cancel,
		events:  make(chan RealtimeEvent, realtimeEventBuffer),
		closing: make(chan struct{}),
		done:    make(chan struct{}),
	}
	update := map[string]any{
		"type": "transcription_session.update",
		"session": map[string]any{
			"input_audio_format": "pcm16",
			"input_audio_transcription": map[string]any{
				"model":    r.cfg.Model,
				"language": r.cfg.Language,
			},
			"turn_detection": map[string]any{"type": "server_vad"},
		},
	}
	if err := s.write(sctx, update); err != nil {
		cancel()
		_ = conn.CloseNow()
		return nil, err
	}
	go s.readLoop(sctx)
	return s, nil
}

func (r *Realtime) httpClient() *http.Client {
	base := http.DefaultTransport
	hc := r.cfg.HTTPClient
	if hc != nil && hc.Transport != nil {
		base = hc.Transport
	}
	out := &http.Client{Transport: safeTransport{base: base}}
	if hc != nil {
		out.CheckRedirect = hc.CheckRedirect
		out.Jar = hc.Jar
	}
	return out
}

// Events は受け取った通知のチャネル。接続が終わると（相手が切ったときは Closed の通知のあと）閉じる。読まないと受信が止まるので、
// 必ず読むか、Close を呼ぶ。
func (s *RealtimeSession) Events() <-chan RealtimeEvent { return s.events }

// Done は受信のループが終わったら閉じるチャネル。
func (s *RealtimeSession) Done() <-chan struct{} { return s.done }

// Append は 16bit PCM・24kHz・モノラル・リトルエンディアンの音声を足す（1 回 MaxRealtimeAppendBytes まで）。
// 書き込みは直列化される。空はなにもしない。
func (s *RealtimeSession) Append(pcm16 []byte) error {
	if len(pcm16) == 0 {
		return nil
	}
	if len(pcm16) > MaxRealtimeAppendBytes {
		return ErrRealtimeAudioTooLarge
	}
	select {
	case <-s.closing:
		return ErrRealtimeClosed
	case <-s.done:
		return ErrRealtimeClosed
	default:
	}
	return s.write(context.Background(), struct {
		Type  string `json:"type"`
		Audio string `json:"audio"`
	}{"input_audio_buffer.append", base64.StdEncoding.EncodeToString(pcm16)})
}

// write は v を JSON の 1 メッセージとして送る。失敗の文言に送った内容は含めない。
func (s *RealtimeSession) write(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return errors.New("openai: encode realtime message")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, realtimeWriteTimeout)
	defer cancel()
	if err := s.conn.Write(wctx, websocket.MessageText, b); err != nil {
		return &redactedError{msg: "openai: realtime write failed", err: err}
	}
	return nil
}

// Close はセッションを閉じる（何度呼んでもよい）。受信のループが終わるまで待つ。
func (s *RealtimeSession) Close() {
	s.closeOnce.Do(func() {
		close(s.closing)
		closed := make(chan struct{})
		go func() {
			_ = s.conn.Close(websocket.StatusNormalClosure, "")
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(realtimeCloseGrace):
			_ = s.conn.CloseNow()
			<-closed
		}
		s.cancel()
	})
	<-s.done
}

// readLoop は接続が終わる（Close・ctx の取り消し・相手の切断）まで受信し、events へ流す。
func (s *RealtimeSession) readLoop(ctx context.Context) {
	defer close(s.done)
	defer close(s.events)
	defer s.cancel()
	for {
		_, data, err := s.conn.Read(ctx)
		if err != nil {
			select {
			case <-s.closing: // 自分で閉じた
			case <-ctx.Done(): // 呼び出し側が取り消した
			default:
				s.send(RealtimeEvent{Type: RealtimeClosed})
			}
			_ = s.conn.CloseNow()
			return
		}
		if ev, ok := parseRealtimeEvent(data); ok {
			s.send(ev)
		}
	}
}

// send は ev を events へ送る。Close が呼ばれたら（読み手がいなくてもよいので）捨てる。
func (s *RealtimeSession) send(ev RealtimeEvent) {
	select {
	case s.events <- ev:
	case <-s.closing:
	}
}

// parseRealtimeEvent はサーバーのメッセージを RealtimeEvent にする。使わない種類・壊れたメッセージは ok = false。
func parseRealtimeEvent(data []byte) (RealtimeEvent, bool) {
	var m struct {
		Type       string `json:"type"`
		ItemID     string `json:"item_id"`
		Delta      string `json:"delta"`
		Transcript string `json:"transcript"`
		Error      struct {
			Type string `json:"type"`
			Code any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &m) != nil {
		return RealtimeEvent{}, false
	}
	switch m.Type {
	case "input_audio_buffer.speech_started":
		return RealtimeEvent{Type: RealtimeSpeechStarted, ItemID: m.ItemID}, true
	case "input_audio_buffer.speech_stopped":
		return RealtimeEvent{Type: RealtimeSpeechStopped, ItemID: m.ItemID}, true
	case "conversation.item.input_audio_transcription.delta":
		return RealtimeEvent{Type: RealtimeDelta, ItemID: m.ItemID, Text: m.Delta}, true
	case "conversation.item.input_audio_transcription.completed":
		return RealtimeEvent{Type: RealtimeCompleted, ItemID: m.ItemID, Text: m.Transcript}, true
	case "error":
		code, _ := m.Error.Code.(string)
		if code == "" {
			code = m.Error.Type
		}
		if code = sanitizeRealtimeCode(code); code == "" {
			code = "unknown"
		}
		return RealtimeEvent{Type: RealtimeError, Code: code}, true
	}
	return RealtimeEvent{}, false
}

// sanitizeRealtimeCode はエラーコードを英数字と . _ - だけ・最大 maxRealtimeCodeRunes 文字に整える（本文・キーが紛れ込まないように）。
func sanitizeRealtimeCode(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= maxRealtimeCodeRunes {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	return b.String()
}
