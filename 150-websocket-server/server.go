package main

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ccws/ws"
)

//go:embed chat.html
var chatPage []byte

// Config holds the server's tunables.
type Config struct {
	Chat             bool          // broadcast to other clients instead of echoing
	MaxMessage       int           // largest frame or message, in bytes
	PingInterval     time.Duration // ping a client idle this long; 0 disables keepalive
	PingTimeout      time.Duration // close if no frame arrives this long after a ping
	HandshakeTimeout time.Duration
	WriteTimeout     time.Duration // a single write stuck this long drops the client
	CloseTimeout     time.Duration // how long to wait for the close handshake
	QueueSize        int           // outbound frames buffered per client
	MaxHeaderBytes   int
	Verbose          bool
	Logger           *log.Logger
}

// DefaultConfig is what the command line starts from.
func DefaultConfig() Config {
	return Config{
		MaxMessage:       1 << 20,
		PingInterval:     30 * time.Second,
		PingTimeout:      10 * time.Second,
		HandshakeTimeout: 10 * time.Second,
		WriteTimeout:     10 * time.Second,
		CloseTimeout:     2 * time.Second,
		QueueSize:        256,
		MaxHeaderBytes:   16 << 10,
	}
}

// Server accepts TCP connections, performs the opening handshake and then
// echoes or broadcasts messages.
type Server struct {
	cfg Config

	mu       sync.Mutex
	ln       net.Listener
	conns    map[*Conn]struct{}
	shutdown bool

	nextID atomic.Uint64
	wg     sync.WaitGroup
}

func NewServer(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 1
	}
	return &Server{cfg: cfg, conns: make(map[*Conn]struct{})}
}

// Serve accepts connections on ln until Shutdown is called.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		ln.Close()
		return net.ErrClosed
	}
	s.ln = ln
	s.mu.Unlock()
	for {
		nc, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			down := s.shutdown
			s.mu.Unlock()
			if down {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return err
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(nc, s.nextID.Add(1))
		}()
	}
}

// Shutdown stops accepting, sends 1001 (going away) to every client and waits
// up to timeout for them to finish the close handshake before dropping them.
func (s *Server) Shutdown(timeout time.Duration) {
	s.mu.Lock()
	s.shutdown = true
	if s.ln != nil {
		s.ln.Close()
	}
	conns := s.snapshot(nil)
	s.mu.Unlock()

	for _, c := range conns {
		c.sendClose(ws.CloseGoingAway, "server shutting down", false)
	}
	finished := make(chan struct{})
	go func() { s.wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(timeout):
		s.mu.Lock()
		conns = s.snapshot(nil)
		s.mu.Unlock()
		for _, c := range conns {
			c.abort()
		}
		<-finished
	}
}

// Clients returns the number of upgraded connections.
func (s *Server) Clients() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// snapshot lists the connections other than except. Callers hold s.mu.
func (s *Server) snapshot(except *Conn) []*Conn {
	list := make([]*Conn, 0, len(s.conns))
	for c := range s.conns {
		if c != except {
			list = append(list, c)
		}
	}
	return list
}

func (s *Server) logf(c *Conn, format string, a ...any) {
	prefix := ""
	if c != nil {
		prefix = "[" + strconv.FormatUint(c.id, 10) + " " + c.addr + "] "
	}
	s.cfg.Logger.Printf(prefix+format, a...)
}

func (s *Server) onMessage(c *Conn, m *ws.Message) {
	if s.cfg.Verbose {
		s.logf(c, "received %s message, %d bytes", m.Opcode, len(m.Payload))
	}
	if !s.cfg.Chat {
		c.Send(m.Opcode, m.Payload)
		return
	}
	s.broadcast(c, m)
}

// broadcast sends m to every client except the sender. The frame is encoded
// once and shared. A client whose queue is full is too slow to keep up, and
// is dropped rather than allowed to stall everyone else or grow without bound.
func (s *Server) broadcast(from *Conn, m *ws.Message) {
	frame := ws.EncodeFrame(m.Opcode, m.Payload)
	s.mu.Lock()
	targets := s.snapshot(from)
	s.mu.Unlock()
	for _, c := range targets {
		if !c.trySend(frame) {
			s.logf(c, "outbound queue full, dropping slow client")
			c.abort()
		}
	}
}

// handshakeReader caps how many bytes the HTTP request may take.
type handshakeReader struct {
	r io.Reader
	n int
}

var errHeaderTooLarge = errors.New("request header too large")

func (h *handshakeReader) Read(p []byte) (int, error) {
	if h.n <= 0 {
		return 0, errHeaderTooLarge
	}
	if len(p) > h.n {
		p = p[:h.n]
	}
	n, err := h.r.Read(p)
	h.n -= n
	return n, err
}

func (s *Server) handle(nc net.Conn, id uint64) {
	addr := nc.RemoteAddr().String()
	tag := func(format string, a ...any) {
		s.cfg.Logger.Printf("[%d %s] "+format, append([]any{id, addr}, a...)...)
	}
	nc.SetDeadline(time.Now().Add(s.cfg.HandshakeTimeout))
	br := bufio.NewReader(&handshakeReader{r: nc, n: s.cfg.MaxHeaderBytes})
	req, err := http.ReadRequest(br)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			tag("bad HTTP request: %v", err)
			writeHTTPError(nc, http.StatusBadRequest, "malformed request", nil)
		}
		nc.Close()
		return
	}
	tag("%s %s %s", req.Method, req.RequestURI, req.Proto)
	if s.cfg.Verbose {
		for _, line := range formatHeaders(req.Header) {
			tag("  %s", line)
		}
	}

	if !ws.IsUpgrade(req) && req.Method == http.MethodGet && (req.URL.Path == "/chat" || req.URL.Path == "/chat.html") {
		fmt.Fprintf(nc, "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(chatPage))
		nc.Write(chatPage)
		nc.Close()
		return
	}

	key, err := ws.CheckUpgrade(req)
	if err != nil {
		he := err.(*ws.HandshakeError)
		tag("handshake refused (%d): %s", he.Status, he.Reason)
		var extra []string
		if he.Status == http.StatusUpgradeRequired {
			extra = []string{"Sec-WebSocket-Version: 13", "Upgrade: websocket", "Connection: Upgrade"}
		}
		writeHTTPError(nc, he.Status, he.Reason, extra)
		nc.Close()
		return
	}

	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + ws.AcceptKey(key) + "\r\n\r\n"
	if _, err := io.WriteString(nc, resp); err != nil {
		tag("handshake write failed: %v", err)
		nc.Close()
		return
	}
	nc.SetDeadline(time.Time{})

	// The client may already have sent frames behind the request.
	initial, _ := br.Peek(br.Buffered())
	initial = append([]byte(nil), initial...)

	c := newConn(s, id, nc)
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		c.closeSent.Store(true)
		io.WriteString(nc, string(ws.EncodeFrame(ws.OpClose, ws.ClosePayload(ws.CloseGoingAway, "server shutting down"))))
		nc.Close()
		return
	}
	s.conns[c] = struct{}{}
	n := len(s.conns)
	s.mu.Unlock()
	tag("upgraded to WebSocket (%d connected)", n)

	c.run(initial)
	c.abort()
	<-c.done

	s.mu.Lock()
	delete(s.conns, c)
	n = len(s.conns)
	s.mu.Unlock()
	tag("connection closed (%d connected)", n)
}

func writeHTTPError(w io.Writer, status int, msg string, extra []string) {
	body := http.StatusText(status) + ": " + msg + "\n"
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\r\n", status, http.StatusText(status))
	for _, h := range extra {
		b.WriteString(h + "\r\n")
	}
	fmt.Fprintf(&b, "Content-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	io.WriteString(w, b.String())
}

func formatHeaders(h http.Header) []string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	var lines []string
	for _, k := range names {
		for _, v := range h[k] {
			lines = append(lines, k+": "+v)
		}
	}
	return lines
}

func itoa(n int) string { return strconv.Itoa(n) }
