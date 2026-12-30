package gotify

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// wsServerConn is the server side of a test WebSocket.
type wsServerConn struct {
	conn net.Conn
	rw   *bufio.ReadWriter
	mu   sync.Mutex
}

func upgrade(t *testing.T, w http.ResponseWriter, r *http.Request) *wsServerConn {
	t.Helper()
	if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		t.Errorf("bad upgrade request %v", r.Header)
	}
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + wsAccept(r.Header.Get("Sec-WebSocket-Key")) + "\r\n\r\n")
	_ = rw.Flush()
	return &wsServerConn{conn: conn, rw: rw}
}

// frame writes an unmasked frame.
func (s *wsServerConn) frame(fin bool, op byte, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := op
	if fin {
		b |= 0x80
	}
	hdr := []byte{b}
	switch {
	case len(p) < 126:
		hdr = append(hdr, byte(len(p)))
	case len(p) <= 0xFFFF:
		hdr = append(hdr, 126, byte(len(p)>>8), byte(len(p)))
	default:
		hdr = append(hdr, 127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(len(p)))
	}
	_, _ = s.rw.Write(append(hdr, p...))
	_ = s.rw.Flush()
}

func (s *wsServerConn) send(m Message) {
	b, _ := json.Marshal(m)
	s.frame(true, opText, b)
}

// readFrame reads one masked client frame.
func (s *wsServerConn) readFrame() (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(s.rw, h[:]); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 == 0 {
		return 0, nil, errors.New("client frame not masked")
	}
	n := int(h[1] & 0x7F)
	if n == 126 {
		var b [2]byte
		_, _ = io.ReadFull(s.rw, b[:])
		n = int(binary.BigEndian.Uint16(b[:]))
	}
	var mask [4]byte
	if _, err := io.ReadFull(s.rw, mask[:]); err != nil {
		return 0, nil, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(s.rw, p); err != nil {
		return 0, nil, err
	}
	for i := range p {
		p[i] ^= mask[i%4]
	}
	return h[0] & 0x0F, p, nil
}

func recv(t *testing.T, s *Stream) Message {
	t.Helper()
	select {
	case m, ok := <-s.Messages():
		if !ok {
			t.Fatalf("stream closed: %v", s.Err())
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a message")
	}
	return Message{}
}

func TestStreamHeadersFramesPingAndCatchUp(t *testing.T) {
	var conns atomic.Int32
	pong := make(chan []byte, 1)
	var mu sync.Mutex
	stored := []Message{{ID: 10}} // newest first is computed below
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Gotify-Key") != "Ctok" || r.Header.Get("X-Proxy") != "p" {
			t.Errorf("headers %v", r.Header)
		}
		if r.URL.Path == "/stream" && r.URL.RawQuery != "" {
			t.Errorf("token in URL: %s", r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/message":
			mu.Lock()
			var out []Message
			for i := len(stored) - 1; i >= 0; i-- {
				out = append(out, stored[i])
			}
			mu.Unlock()
			if r.URL.Query().Get("limit") == "1" && len(out) > 1 {
				out = out[:1]
			}
			writeJSON(w, 200, PagedMessages{Paging: Paging{Size: len(out)}, Messages: out})
		case "/stream":
			n := conns.Add(1)
			ws := upgrade(t, w, r)
			go func() {
				defer ws.conn.Close()
				switch n {
				case 1:
					// fragmented text, a ping in the middle, a binary message to skip
					ws.frame(false, opText, []byte(`{"id":11,`))
					ws.frame(true, opPing, []byte("hi"))
					ws.frame(true, opCont, []byte(`"message":"a"}`))
					op, p, err := ws.readFrame()
					if err != nil || op != opPong {
						t.Errorf("want pong, got %d %v", op, err)
					}
					pong <- p
					ws.frame(true, opBinary, []byte{1, 2})
					ws.send(Message{ID: 10, Message: "old, skip"})
					mu.Lock()
					stored = append(stored, Message{ID: 11}, Message{ID: 12, Message: "missed"}, Message{ID: 13, Message: "missed2"})
					mu.Unlock()
					ws.frame(true, opClose, []byte{0x03, 0xE8})
					_, _, _ = ws.readFrame()
				case 2:
					ws.send(Message{ID: 13, Message: "dup"})
					ws.send(Message{ID: 14, Message: "live"})
					_, _, _ = ws.readFrame()
				}
			}()
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, Options{ClientToken: "Ctok", Header: http.Header{"X-Proxy": {"p"}}})
	if err != nil {
		t.Fatal(err)
	}
	var opens atomic.Int32
	s, err := c.Stream(context.Background(), StreamOptions{InitialDelay: 10 * time.Millisecond, OnOpen: func() { opens.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := recv(t, s); m.ID != 11 || m.Message != "a" {
		t.Errorf("first = %+v", m)
	}
	if p := <-pong; string(p) != "hi" {
		t.Errorf("pong payload %q", p)
	}
	want := []int64{12, 13, 14}
	for _, id := range want {
		if m := recv(t, s); m.ID != id {
			t.Errorf("got %d, want %d", m.ID, id)
		}
	}
	if opens.Load() != 2 {
		t.Errorf("opens = %d", opens.Load())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.Err() != nil {
		t.Errorf("Err after Close = %v", s.Err())
	}
	if _, ok := <-s.Messages(); ok {
		t.Error("channel should be closed")
	}
}

func TestStreamStopsOn401(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		if conns.Add(1) == 1 {
			ws := upgrade(t, w, r)
			ws.frame(true, opClose, []byte{0x03, 0xE8})
			time.Sleep(50 * time.Millisecond)
			ws.conn.Close()
			return
		}
		writeJSON(w, 401, ErrorBody{"Unauthorized", 401, "you need to provide a valid access token or user credentials to access this api"})
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{Username: "u", Password: "p"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: 10 * time.Millisecond, MaxDelay: 20 * time.Millisecond})
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not stop")
	}
	if !errors.Is(s.Err(), ErrUnauthorized) {
		t.Errorf("Err = %v", s.Err())
	}
}

func TestStreamMaxAttemptsAndNoReconnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	var retries atomic.Int32
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: time.Millisecond, MaxAttempts: 3, OnReconnect: func(int, time.Duration) { retries.Add(1) }})
	<-s.Done()
	if s.Err() == nil || retries.Load() != 3 {
		t.Errorf("err %v retries %d", s.Err(), retries.Load())
	}
	s2, _ := c.Stream(context.Background(), StreamOptions{NoReconnect: true})
	<-s2.Done()
	var ge *Error
	if !errors.As(s2.Err(), &ge) || ge.Status != 502 {
		t.Errorf("NoReconnect err = %v", s2.Err())
	}
}

func TestStreamContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		ws := upgrade(t, w, r)
		go func() {
			defer ws.conn.Close()
			for {
				if _, _, err := ws.readFrame(); err != nil {
					return
				}
			}
		}()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	ctx, cancel := context.WithCancel(context.Background())
	opened := make(chan struct{}, 1)
	s, _ := c.Stream(ctx, StreamOptions{OnOpen: func() { opened <- struct{}{} }})
	<-opened
	cancel()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the stream")
	}
	if s.Err() != nil {
		t.Errorf("Err = %v", s.Err())
	}
}

func TestStreamIdleTimeoutReconnects(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		n := conns.Add(1)
		ws := upgrade(t, w, r)
		go func() {
			defer ws.conn.Close()
			if n == 1 {
				// read pings but never answer: the client should give up on this socket
				for {
					if _, _, err := ws.readFrame(); err != nil {
						return
					}
				}
			}
			ws.send(Message{ID: 1, Message: "after idle"})
			_, _, _ = ws.readFrame()
		}()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{PingInterval: 30 * time.Millisecond, InitialDelay: 10 * time.Millisecond})
	defer s.Close()
	if m := recv(t, s); m.Message != "after idle" {
		t.Errorf("got %+v", m)
	}
}

func TestStreamDropsOldestWhenFull(t *testing.T) {
	s := &Stream{ch: make(chan Message, 2)}
	for i := int64(1); i <= 4; i++ {
		s.deliver(Message{ID: i})
	}
	s.deliver(Message{ID: 2}) // duplicate
	a, b := <-s.ch, <-s.ch
	if a.ID != 3 || b.ID != 4 {
		t.Errorf("got %d %d", a.ID, b.ID)
	}
}

func TestStreamRejectsMaskedServerFrame(t *testing.T) {
	r, w := net.Pipe()
	defer r.Close()
	go func() {
		_, _ = w.Write([]byte{0x81, 0x81, 0, 0, 0, 0, 'x'})
		w.Close()
	}()
	ws := newWSConn(r)
	if _, err := ws.readMessage(nil); err == nil {
		t.Error("masked server frame should fail")
	}
}

func TestWSAcceptRFCVector(t *testing.T) {
	// RFC 6455 section 1.3
	if got := wsAccept("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("wsAccept = %s", got)
	}
}

func TestWSRejectsLengthOverflow(t *testing.T) {
	r, w := net.Pipe()
	defer r.Close()
	go func() {
		// 10-byte first fragment, then a continuation claiming 2^64-6 bytes.
		_, _ = w.Write(append([]byte{0x01, 10}, make([]byte, 10)...))
		_, _ = w.Write([]byte{0x80, 127, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFA})
		w.Close()
	}()
	ws := newWSConn(r)
	if _, err := ws.readMessage(nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("want size error, got %v", err)
	}
}

func TestStreamRetriesFailedCatchUp(t *testing.T) {
	var conns, lists atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			n := lists.Add(1)
			switch {
			case n == 1:
				writeJSON(w, 200, PagedMessages{Messages: []Message{{ID: 5}}})
			case n == 2:
				w.WriteHeader(502) // first catch-up fails
			default:
				writeJSON(w, 200, PagedMessages{Messages: []Message{{ID: 7}, {ID: 6}, {ID: 5}}})
			}
			return
		}
		n := conns.Add(1)
		ws := upgrade(t, w, r)
		go func() {
			defer ws.conn.Close()
			if n == 1 {
				ws.frame(true, opClose, []byte{0x03, 0xE8})
			}
			_, _, _ = ws.readFrame()
		}()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: 10 * time.Millisecond, MaxDelay: 20 * time.Millisecond})
	defer s.Close()
	if m := recv(t, s); m.ID != 6 {
		t.Errorf("got %d, want 6", m.ID)
	}
	if m := recv(t, s); m.ID != 7 {
		t.Errorf("got %d, want 7", m.ID)
	}
}
