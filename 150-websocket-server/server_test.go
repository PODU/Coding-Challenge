package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ccws/ws"
)

func startServer(t *testing.T, mod func(*Config)) (*Server, string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.PingInterval = 0
	cfg.CloseTimeout = 500 * time.Millisecond
	cfg.Logger = log.New(io.Discard, "", 0)
	if mod != nil {
		mod(&cfg)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(cfg)
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Shutdown(time.Second) })
	return srv, ln.Addr().String()
}

const upgradeReq = "GET / HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
	"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"

// client is a raw test client: it sends hand-built masked frames and decodes
// the server's frames with the same parser the server uses.
type client struct {
	t  *testing.T
	nc net.Conn
	p  ws.Parser
}

func dial(t *testing.T, addr string, extra ...[]byte) *client {
	t.Helper()
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	req := []byte(upgradeReq)
	for _, e := range extra {
		req = append(req, e...)
	}
	nc.Write(req)
	nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("handshake: %d %v", resp.StatusCode, resp.Header)
	}
	c := &client{t: t, nc: nc}
	rest, _ := br.Peek(br.Buffered())
	c.p.Feed(rest)
	return c
}

var testKey = [4]byte{0x37, 0xfa, 0x21, 0x3d}

func frame(b0 byte, payload []byte) []byte {
	out := []byte{b0}
	switch n := len(payload); {
	case n <= 125:
		out = append(out, 0x80|byte(n))
	case n <= 0xFFFF:
		out = append(out, 0x80|126)
		out = binary.BigEndian.AppendUint16(out, uint16(n))
	default:
		out = append(out, 0x80|127)
		out = binary.BigEndian.AppendUint64(out, uint64(n))
	}
	out = append(out, testKey[:]...)
	p := append([]byte(nil), payload...)
	ws.Mask(p, testKey)
	return append(out, p...)
}

func (c *client) send(b ...[]byte) {
	c.t.Helper()
	if _, err := c.nc.Write(bytes.Join(b, nil)); err != nil {
		c.t.Fatal(err)
	}
}

// read returns the next server frame, or nil at EOF.
func (c *client) read() *ws.Frame {
	c.t.Helper()
	f, err := c.tryRead(5 * time.Second)
	if err != nil {
		c.t.Fatal(err)
	}
	return f
}

// tryRead is read without failing the test, for use off the test goroutine.
func (c *client) tryRead(timeout time.Duration) (*ws.Frame, error) {
	buf := make([]byte, 64<<10)
	c.nc.SetReadDeadline(time.Now().Add(timeout))
	for {
		f, err := c.p.Next()
		if err != nil {
			return nil, err
		}
		if f != nil {
			if f.Masked {
				return nil, errors.New("server frame is masked")
			}
			return f, nil
		}
		n, err := c.nc.Read(buf)
		c.p.Feed(buf[:n])
		if err != nil && n == 0 {
			if errors.Is(err, io.EOF) || isReset(err) {
				return nil, nil
			}
			return nil, err
		}
	}
}

func isReset(err error) bool {
	s := err.Error()
	return strings.Contains(s, "reset") || strings.Contains(s, "forcibly closed") || strings.Contains(s, "aborted")
}

func (c *client) expect(op ws.Opcode, payload string) {
	c.t.Helper()
	f := c.read()
	if f == nil {
		c.t.Fatalf("connection closed, want %s %q", op, payload)
	}
	if f.Opcode != op || string(f.Payload) != payload {
		c.t.Fatalf("got %s % x, want %s % x", f.Opcode, f.Payload, op, []byte(payload))
	}
}

// expectClose wants a close frame with code, then the connection closing.
func (c *client) expectClose(code uint16) {
	c.t.Helper()
	want := string(ws.ClosePayload(code, ""))
	f := c.read()
	if f == nil || f.Opcode != ws.OpClose || len(f.Payload) < 2 || string(f.Payload[:2]) != want {
		c.t.Fatalf("got %+v, want close %d", f, code)
	}
	c.send(frame(0x88, f.Payload[:2]))
	if f := c.read(); f != nil {
		c.t.Fatalf("frame after close: %+v", f)
	}
}

func rawHTTP(t *testing.T, addr, req string) string {
	t.Helper()
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	nc.Write([]byte(req))
	nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, _ := io.ReadAll(nc)
	return string(b)
}

func TestHandshakeResponses(t *testing.T) {
	_, addr := startServer(t, nil)
	if r := rawHTTP(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); !strings.HasPrefix(r, "HTTP/1.1 400 ") {
		t.Errorf("plain GET: %q", r)
	}
	r := rawHTTP(t, addr, strings.Replace(upgradeReq, "Version: 13", "Version: 8", 1))
	if !strings.HasPrefix(r, "HTTP/1.1 426 ") || !strings.Contains(r, "Sec-WebSocket-Version: 13\r\n") {
		t.Errorf("version 8: %q", r)
	}
	if r := rawHTTP(t, addr, "garbage\r\n\r\n"); !strings.HasPrefix(r, "HTTP/1.1 400 ") {
		t.Errorf("garbage: %q", r)
	}
	if r := rawHTTP(t, addr, "GET /chat HTTP/1.1\r\nHost: x\r\n\r\n"); !strings.HasPrefix(r, "HTTP/1.1 200 ") || !strings.Contains(r, "new WebSocket(") {
		t.Errorf("chat page: %.80q", r)
	}
}

func TestEcho(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr)
	c.send(frame(0x81, []byte("Hello")))
	c.expect(ws.OpText, "Hello")
	for _, n := range []int{0, 125, 126, 200, 65535, 65536, 70000} {
		p := bytes.Repeat([]byte{'a'}, n)
		c.send(frame(0x82, p))
		c.expect(ws.OpBinary, string(p))
	}
	c.send(frame(0x88, []byte{0x03, 0xe8}))
	c.expect(ws.OpClose, "\x03\xe8")
	if f := c.read(); f != nil {
		t.Fatalf("frame after close: %+v", f)
	}
}

func TestFramesInHandshakePacket(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr, frame(0x81, []byte("early")))
	c.expect(ws.OpText, "early")
}

func TestPingPong(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr)
	c.send([]byte{0x89, 0x85, 0x37, 0xfa, 0x21, 0x3d, 0x7f, 0x9f, 0x4d, 0x51, 0x58})
	c.expect(ws.OpPong, "Hello")
	// An unsolicited pong gets no reply: the next frame is the echo.
	c.send(frame(0x8a, []byte("unasked")), frame(0x81, []byte("after")))
	c.expect(ws.OpText, "after")
}

func TestFragmentation(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr)
	c.send(frame(0x01, []byte("Hel")), frame(0x80, []byte("lo")))
	c.expect(ws.OpText, "Hello")
	c.send(frame(0x01, []byte("Hel")), frame(0x89, []byte("p")), frame(0x80, []byte("lo")))
	c.expect(ws.OpPong, "p")
	c.expect(ws.OpText, "Hello")
	c.send(frame(0x01, []byte{0xce}), frame(0x80, []byte{0xba}))
	c.expect(ws.OpText, "\xce\xba")
	kosme := []byte{0xce, 0xba, 0xe1, 0xbd, 0xb9, 0xcf, 0x83, 0xce, 0xbc, 0xce, 0xb5}
	c.send(frame(0x81, kosme))
	c.expect(ws.OpText, string(kosme))
}

func TestCloseCodes(t *testing.T) {
	_, addr := startServer(t, func(c *Config) { c.MaxMessage = 1024 })
	tests := []struct {
		name string
		in   []byte
		code uint16
	}{
		{"bad utf8", frame(0x81, []byte{0xce, 0xba, 0xff}), 1007},
		{"unmasked", []byte{0x81, 0x05, 'H', 'e', 'l', 'l', 'o'}, 1002},
		{"RSV1", []byte{0xc1, 0x80, 0, 0, 0, 0}, 1002},
		{"opcode 3", []byte{0x83, 0x80, 0, 0, 0, 0}, 1002},
		{"opcode B", []byte{0x8b, 0x80, 0, 0, 0, 0}, 1002},
		{"fragmented ping", frame(0x09, nil), 1002},
		{"big ping", frame(0x89, make([]byte, 126)), 1002},
		{"orphan continuation", frame(0x80, []byte("x")), 1002},
		{"interleaved", append(frame(0x01, []byte("a")), frame(0x81, []byte("b"))...), 1002},
		{"1-byte close", frame(0x88, []byte{3}), 1002},
		{"close 1005", frame(0x88, []byte{0x03, 0xed}), 1002},
		{"close 999", frame(0x88, []byte{0x03, 0xe7}), 1002},
		{"close bad reason", frame(0x88, []byte{0x03, 0xe8, 0xff}), 1007},
		{"too big", frame(0x82, make([]byte, 2000)), 1009},
		{"too big reassembled", append(frame(0x02, make([]byte, 600)), frame(0x80, make([]byte, 600))...), 1009},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := dial(t, addr)
			c.send(tt.in)
			c.expectClose(tt.code)
		})
	}
}

func TestCloseVariants(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr)
	c.send(frame(0x88, nil)) // no status: answered with an empty close
	c.expect(ws.OpClose, "")

	c = dial(t, addr)
	c.send(frame(0x88, append([]byte{0x0f, 0xa0}, "bye"...))) // 4000 with a reason
	c.expect(ws.OpClose, "\x0f\xa0")
}

func TestHugeLengthClaim(t *testing.T) {
	_, addr := startServer(t, nil)
	c := dial(t, addr)
	start := time.Now()
	// Claims 4 GB and sends none of it.
	c.send([]byte{0x82, 0xff, 0, 0, 0, 1, 0, 0, 0, 0, 1, 2, 3, 4})
	c.expectClose(1009)
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

func TestKeepalive(t *testing.T) {
	_, addr := startServer(t, func(c *Config) {
		c.PingInterval = 200 * time.Millisecond
		c.PingTimeout = 100 * time.Millisecond
	})
	// Silent client: pinged after 200ms, closed after 300ms.
	c := dial(t, addr)
	start := time.Now()
	c.expect(ws.OpPing, "")
	f := c.read()
	if f == nil || f.Opcode != ws.OpClose || binary.BigEndian.Uint16(f.Payload) != ws.CloseGoingAway {
		t.Fatalf("want 1001 close, got %+v", f)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 2*time.Second {
		t.Errorf("closed after %v", d)
	}

	// A client that answers pings stays connected.
	c = dial(t, addr)
	for i := 0; i < 4; i++ {
		f := c.read()
		if f == nil || f.Opcode != ws.OpPing {
			t.Fatalf("round %d: %+v", i, f)
		}
		c.send(frame(0x8a, f.Payload))
	}
	c.send(frame(0x81, []byte("still here")))
	c.expect(ws.OpText, "still here")
}

func TestChat(t *testing.T) {
	srv, addr := startServer(t, func(c *Config) { c.Chat = true })
	a, b, c := dial(t, addr), dial(t, addr), dial(t, addr)
	waitFor(t, func() bool { return srv.Clients() == 3 })
	a.send(frame(0x81, []byte("from a")))
	b.expect(ws.OpText, "from a")
	c.expect(ws.OpText, "from a")
	b.send(frame(0x81, []byte("from b")))
	a.expect(ws.OpText, "from b") // a's first frame is b's, so a never got its own
	c.expect(ws.OpText, "from b")
}

// A chat client that never reads must not stall the others: once the OS
// buffers and its queue fill, it is dropped, and everyone else gets every
// message.
func TestChatSlowConsumer(t *testing.T) {
	srv, addr := startServer(t, func(c *Config) { c.Chat = true; c.QueueSize = 64 })
	sender, fast := dial(t, addr), dial(t, addr)
	dial(t, addr) // never reads
	waitFor(t, func() bool { return srv.Clients() == 3 })

	var received atomic.Int64
	go func() {
		for {
			if f, err := fast.tryRead(10 * time.Second); f == nil || err != nil {
				return
			}
			received.Add(1)
		}
	}()
	msg := frame(0x82, bytes.Repeat([]byte("x"), 32<<10))
	sent := 0
	for srv.Clients() == 3 {
		if sent == 20000 { // 640 MB
			t.Fatal("slow client never dropped")
		}
		sender.send(msg)
		sent++
	}
	waitFor(t, func() bool { return received.Load() == int64(sent) })
	t.Logf("slow client dropped after %d messages", sent)
}

// Step 12: 100 connections, 50 dropped without a close frame, the rest still
// work and every dropped one is cleaned up.
func TestManyClientsAbruptDisconnect(t *testing.T) {
	srv, addr := startServer(t, nil)
	clients := make([]*client, 100)
	for i := range clients {
		clients[i] = dial(t, addr)
	}
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg := fmt.Sprintf("hello %d", i)
			c.send(frame(0x81, []byte(msg)))
			c.expect(ws.OpText, msg)
		}()
	}
	wg.Wait()
	for _, c := range clients[:50] {
		c.nc.Close()
	}
	waitFor(t, func() bool { return srv.Clients() == 50 })
	for i, c := range clients[50:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg := fmt.Sprintf("again %d", i)
			c.send(frame(0x81, []byte(msg)))
			c.expect(ws.OpText, msg)
		}()
	}
	wg.Wait()
}

func TestShutdownSendsGoingAway(t *testing.T) {
	srv, addr := startServer(t, nil)
	c := dial(t, addr)
	waitFor(t, func() bool { return srv.Clients() == 1 })
	go srv.Shutdown(2 * time.Second)
	c.expectClose(ws.CloseGoingAway)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
