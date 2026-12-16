package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const testRealtimeKey = "sk-test-realtime-SECRET"

// rtServer は Realtime API の文字起こしの WebSocket を話すテスト用サーバー（このテストが通信してよい唯一の相手）。
type rtServer struct {
	srv    *httptest.Server
	header chan http.Header // 握手のヘッダー
	query  chan string      // 握手のクエリ
	conns  chan *websocket.Conn
	msgs   chan []byte // クライアントから届いたメッセージ
}

func newRTServer(t *testing.T) *rtServer {
	t.Helper()
	s := &rtServer{
		header: make(chan http.Header, 1),
		query:  make(chan string, 1),
		conns:  make(chan *websocket.Conn, 1),
		msgs:   make(chan []byte, 64),
	}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.header <- r.Header.Clone()
		s.query <- r.URL.RawQuery
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s.conns <- c
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			s.msgs <- b
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *rtServer) url() string { return s.srv.URL + "/v1/realtime" }

func (s *rtServer) conn(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case c := <-s.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no websocket connection")
		return nil
	}
}

func (s *rtServer) nextMsg(t *testing.T) map[string]any {
	t.Helper()
	select {
	case b := <-s.msgs:
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("bad client message: %v", err)
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no client message")
		return nil
	}
}

func keyFn(key string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return key, nil }
}

func openRT(t *testing.T, s *rtServer, cfg RealtimeConfig) (*RealtimeSession, *websocket.Conn) {
	t.Helper()
	cfg.BaseURL = s.url()
	sess, err := NewRealtime(keyFn(testRealtimeKey), cfg).Open(context.Background())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(sess.Close)
	return sess, s.conn(t)
}

func nextEvent(t *testing.T, sess *RealtimeSession) RealtimeEvent {
	t.Helper()
	select {
	case ev, ok := <-sess.Events():
		if !ok {
			t.Fatal("events channel closed")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return RealtimeEvent{}
	}
}

func sendJSON(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := c.Write(context.Background(), websocket.MessageText, b); err != nil {
		t.Fatalf("server write: %v", err)
	}
}

func TestRealtimeOpenSendsHeadersAndSessionUpdate(t *testing.T) {
	s := newRTServer(t)
	openRT(t, s, RealtimeConfig{})

	h := <-s.header
	if got := h.Get("Authorization"); got != "Bearer "+testRealtimeKey {
		t.Errorf("Authorization = %q", got)
	}
	if got := h.Get("OpenAI-Beta"); got != "realtime=v1" {
		t.Errorf("OpenAI-Beta = %q", got)
	}
	if q := <-s.query; q != "intent=transcription" {
		t.Errorf("query = %q", q)
	}
	m := s.nextMsg(t)
	if m["type"] != "transcription_session.update" {
		t.Fatalf("first message = %v", m)
	}
	sess := m["session"].(map[string]any)
	tr := sess["input_audio_transcription"].(map[string]any)
	if sess["input_audio_format"] != "pcm16" || tr["model"] != "gpt-4o-transcribe" || tr["language"] != "ja" {
		t.Errorf("session = %v", sess)
	}
	if td := sess["turn_detection"].(map[string]any); td["type"] != "server_vad" {
		t.Errorf("turn_detection = %v", td)
	}
}

func TestRealtimeAppendFramesBase64(t *testing.T) {
	s := newRTServer(t)
	sess, _ := openRT(t, s, RealtimeConfig{})
	s.nextMsg(t) // session update

	pcm := []byte{0, 1, 2, 3, 0xff, 0xfe}
	if err := sess.Append(pcm); err != nil {
		t.Fatalf("Append: %v", err)
	}
	m := s.nextMsg(t)
	got, err := base64.StdEncoding.DecodeString(m["audio"].(string))
	if m["type"] != "input_audio_buffer.append" || err != nil || string(got) != string(pcm) {
		t.Errorf("message = %v (decoded %v, err %v)", m, got, err)
	}
	if err := sess.Append(nil); err != nil {
		t.Errorf("empty Append: %v", err)
	}
}

func TestRealtimeAppendRejectsOversize(t *testing.T) {
	s := newRTServer(t)
	sess, _ := openRT(t, s, RealtimeConfig{})
	if err := sess.Append(make([]byte, MaxRealtimeAppendBytes+1)); !errors.Is(err, ErrRealtimeAudioTooLarge) {
		t.Errorf("oversize Append = %v", err)
	}
}

func TestRealtimeConcurrentAppendsAreSerialized(t *testing.T) {
	s := newRTServer(t)
	sess, _ := openRT(t, s, RealtimeConfig{})
	s.nextMsg(t)

	const n = 20
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := sess.Append([]byte{1, 2, 3, 4}); err != nil {
				t.Errorf("Append: %v", err)
			}
		}()
	}
	wg.Wait()
	for i := range n {
		if m := s.nextMsg(t); m["type"] != "input_audio_buffer.append" {
			t.Fatalf("message %d = %v", i, m)
		}
	}
}

func TestRealtimeEventsAreParsed(t *testing.T) {
	s := newRTServer(t)
	sess, c := openRT(t, s, RealtimeConfig{})

	for _, m := range []map[string]any{
		{"type": "transcription_session.updated"}, // 使わない種類は捨てる
		{"type": "input_audio_buffer.speech_started", "item_id": "i1"},
		{"type": "conversation.item.input_audio_transcription.delta", "item_id": "i1", "delta": "こんに"},
		{"type": "conversation.item.input_audio_transcription.completed", "item_id": "i1", "transcript": "こんにちは"},
		{"type": "input_audio_buffer.speech_stopped", "item_id": "i1"},
		{"type": "error", "error": map[string]any{"type": "invalid_request_error", "code": "bad key!" + testRealtimeKey, "message": "秘密の文字起こし"}},
	} {
		sendJSON(t, c, m)
	}
	want := []RealtimeEvent{
		{Type: RealtimeSpeechStarted, ItemID: "i1"},
		{Type: RealtimeDelta, ItemID: "i1", Text: "こんに"},
		{Type: RealtimeCompleted, ItemID: "i1", Text: "こんにちは"},
		{Type: RealtimeSpeechStopped, ItemID: "i1"},
	}
	for _, w := range want {
		if got := nextEvent(t, sess); got != w {
			t.Errorf("event = %+v, want %+v", got, w)
		}
	}
	ev := nextEvent(t, sess)
	if ev.Type != RealtimeError || strings.ContainsAny(ev.Code, " !") || ev.Text != "" {
		t.Errorf("error event = %+v", ev)
	}
}

func TestRealtimeErrorEventWithoutCodeFallsBackToType(t *testing.T) {
	cases := []struct {
		name string
		err  map[string]any
		want string
	}{
		{"type", map[string]any{"type": "server_error"}, "server_error"},
		{"null code", map[string]any{"type": "x", "code": nil}, "x"},
		{"nothing", map[string]any{}, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(map[string]any{"type": "error", "error": tc.err})
			ev, ok := parseRealtimeEvent(b)
			if !ok || ev.Type != RealtimeError || ev.Code != tc.want {
				t.Errorf("event = %+v, ok=%v", ev, ok)
			}
		})
	}
	if _, ok := parseRealtimeEvent([]byte("not json")); ok {
		t.Error("garbage must be ignored")
	}
}

func TestRealtimeCloseStopsLoopAndRejectsAppend(t *testing.T) {
	s := newRTServer(t)
	sess, _ := openRT(t, s, RealtimeConfig{})

	sess.Close()
	select {
	case <-sess.Done():
	default:
		t.Fatal("Close must wait for the read loop")
	}
	if _, ok := <-sess.Events(); ok {
		t.Error("events must be closed after Close without a Closed event")
	}
	if err := sess.Append([]byte{1, 2}); !errors.Is(err, ErrRealtimeClosed) {
		t.Errorf("Append after Close = %v", err)
	}
	sess.Close() // 二重に呼んでよい
}

func TestRealtimeServerCloseEmitsClosed(t *testing.T) {
	s := newRTServer(t)
	sess, c := openRT(t, s, RealtimeConfig{})

	_ = c.Close(websocket.StatusGoingAway, "bye")
	if ev := nextEvent(t, sess); ev.Type != RealtimeClosed {
		t.Fatalf("event = %+v", ev)
	}
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("loop did not stop")
	}
	if err := sess.Append([]byte{1, 2}); !errors.Is(err, ErrRealtimeClosed) {
		t.Errorf("Append after server close = %v", err)
	}
}

func TestRealtimeContextCancelStopsLoop(t *testing.T) {
	s := newRTServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	sess, err := NewRealtime(keyFn(testRealtimeKey), RealtimeConfig{BaseURL: s.url()}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.conn(t)
	cancel()
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("loop did not stop on ctx cancel")
	}
	sess.Close()
}

func TestRealtimeOpenErrorsDoNotLeakKey(t *testing.T) {
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key provided: ` + testRealtimeKey + `"}}`))
	}))
	defer unauthorized.Close()
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"type":"x","message":"denied for ` + testRealtimeKey + `"}}`))
	}))
	defer forbidden.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close() // 接続できない相手

	cases := []struct {
		name         string
		base         string
		key          func(context.Context) (string, error)
		unauthorized bool
	}{
		{"401", unauthorized.URL, keyFn(testRealtimeKey), true},
		{"403", forbidden.URL, keyFn(testRealtimeKey), false},
		{"unreachable", closedURL, keyFn(testRealtimeKey), false},
		{"key error", unauthorized.URL, func(context.Context) (string, error) { return "", errors.New("credential store locked") }, false},
		{"empty key", unauthorized.URL, keyFn(""), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := NewRealtime(tc.key, RealtimeConfig{BaseURL: tc.base + "/v1/realtime", DialTimeout: 2 * time.Second}).Open(context.Background())
			if err == nil {
				sess.Close()
				t.Fatal("Open succeeded")
			}
			if strings.Contains(err.Error(), testRealtimeKey) {
				t.Errorf("error leaks the key: %v", err)
			}
			if got := errors.Is(err, ErrUnauthorized); got != tc.unauthorized {
				t.Errorf("errors.Is(ErrUnauthorized) = %v, want %v (%v)", got, tc.unauthorized, err)
			}
		})
	}
}

func TestRealtimeCustomModelAndLanguage(t *testing.T) {
	s := newRTServer(t)
	openRT(t, s, RealtimeConfig{Model: "gpt-4o-mini-transcribe", Language: "en"})
	tr := s.nextMsg(t)["session"].(map[string]any)["input_audio_transcription"].(map[string]any)
	if tr["model"] != "gpt-4o-mini-transcribe" || tr["language"] != "en" {
		t.Errorf("transcription = %v", tr)
	}
}

func TestRealtimeDialURL(t *testing.T) {
	cases := []struct {
		base, want string
		bad        bool
	}{
		{"", "wss://api.openai.com/v1/realtime?intent=transcription", false},
		{"https://example.test/v1/realtime", "wss://example.test/v1/realtime?intent=transcription", false},
		{"http://127.0.0.1:1234/x", "ws://127.0.0.1:1234/x?intent=transcription", false},
		{"wss://h/p?a=b", "wss://h/p?a=b&intent=transcription", false},
		{"ftp://h/p", "", true},
		{"://", "", true},
	}
	for _, tc := range cases {
		got := NewRealtime(keyFn("k"), RealtimeConfig{BaseURL: tc.base})
		if tc.bad {
			if got.urlErr == nil {
				t.Errorf("%q: want an error", tc.base)
			}
			continue
		}
		if got.urlErr != nil || got.dialURL != tc.want {
			t.Errorf("%q: url = %q (%v), want %q", tc.base, got.dialURL, got.urlErr, tc.want)
		}
	}
}
