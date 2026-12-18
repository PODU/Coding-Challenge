package main

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"ccws/ws"
)

// outFrame is one encoded frame waiting for the writer. last marks the close
// frame: after writing it the writer half-closes the socket and stops.
type outFrame struct {
	data []byte
	last bool
}

// Conn is one upgraded connection. Its reader runs on the goroutine that
// accepted it; a second goroutine owns all writes, fed through a bounded
// queue, so a slow client never blocks anyone but itself.
type Conn struct {
	id   uint64
	nc   net.Conn
	srv  *Server
	addr string

	out  chan outFrame
	quit chan struct{} // closed by abort
	done chan struct{} // closed when the writer exits

	abortOnce sync.Once
	closeSent atomic.Bool

	parser ws.Parser
	asm    ws.Assembler
}

func newConn(srv *Server, id uint64, nc net.Conn) *Conn {
	c := &Conn{
		id:   id,
		nc:   nc,
		srv:  srv,
		addr: nc.RemoteAddr().String(),
		out:  make(chan outFrame, srv.cfg.QueueSize),
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	c.parser.RequireMask = true
	c.parser.MaxPayload = uint64(srv.cfg.MaxMessage)
	c.asm.MaxMessage = srv.cfg.MaxMessage
	return c
}

// abort drops the TCP connection at once. It is safe to call many times and
// from any goroutine.
func (c *Conn) abort() {
	c.abortOnce.Do(func() {
		close(c.quit)
		c.nc.Close()
	})
}

func (c *Conn) writer() {
	defer close(c.done)
	var batch []byte
	for {
		var f outFrame
		select {
		case f = <-c.out:
		case <-c.quit:
			return
		}
		// Coalesce whatever else is queued into one write.
		batch = append(batch[:0], f.data...)
		for !f.last && len(c.out) > 0 && len(batch) < 64<<10 {
			f = <-c.out
			batch = append(batch, f.data...)
		}
		c.nc.SetWriteDeadline(time.Now().Add(c.srv.cfg.WriteTimeout))
		if _, err := c.nc.Write(batch); err != nil {
			c.srv.logf(c, "write failed: %v", err)
			c.abort()
			return
		}
		if f.last {
			if tc, ok := c.nc.(interface{ CloseWrite() error }); ok {
				tc.CloseWrite()
			}
			return
		}
		if cap(batch) > 1<<20 {
			batch = nil // don't pin a big echo buffer for the life of the connection
		}
	}
}

// enqueue hands a frame to the writer. With wait it blocks until there is
// room (backpressure for echo, pong and close); without, it fails when the
// queue is full (broadcast to a slow reader).
func (c *Conn) enqueue(f outFrame, wait bool) bool {
	if wait {
		select {
		case c.out <- f:
			return true
		case <-c.quit:
			return false
		case <-c.done:
			return false
		}
	}
	select {
	case c.out <- f:
		return true
	default:
		return false
	}
}

// Send queues a data message, waiting for queue space. Nothing is sent once
// a close frame has gone out.
func (c *Conn) Send(op ws.Opcode, payload []byte) bool {
	if c.closeSent.Load() {
		return false
	}
	return c.enqueue(outFrame{data: ws.EncodeFrame(op, payload)}, true)
}

// trySend queues an already encoded frame without waiting.
func (c *Conn) trySend(frame []byte) bool {
	if c.closeSent.Load() {
		return true // closing anyway; not a slow-consumer problem
	}
	return c.enqueue(outFrame{data: frame}, false)
}

// sendClose queues our close frame, once. It reports whether this call was
// the one that queued it.
func (c *Conn) sendClose(code uint16, reason string, wait bool) bool {
	if !c.closeSent.CompareAndSwap(false, true) {
		return false
	}
	f := outFrame{data: ws.EncodeFrame(ws.OpClose, ws.ClosePayload(code, reason)), last: true}
	if !c.enqueue(f, wait) {
		c.abort()
	}
	return true
}

// run is the read loop. It returns when the connection is finished; the
// caller then aborts it to release the socket and the writer.
func (c *Conn) run(initial []byte) {
	go c.writer()
	cfg := &c.srv.cfg
	c.parser.Feed(initial)
	buf := make([]byte, 32<<10)
	awaitingPong := false
	if cfg.PingInterval <= 0 {
		c.nc.SetReadDeadline(time.Time{})
	}
	for {
		for {
			f, err := c.parser.Next()
			if err != nil {
				c.fail(err)
				return
			}
			if f == nil {
				break
			}
			awaitingPong = false // any frame proves the peer is alive
			if c.handleFrame(f) {
				return
			}
		}

		if cfg.PingInterval > 0 {
			wait := cfg.PingInterval
			if awaitingPong {
				wait = cfg.PingTimeout
			}
			c.nc.SetReadDeadline(time.Now().Add(wait))
		}
		n, err := c.nc.Read(buf)
		if n > 0 {
			c.parser.Feed(buf[:n])
		}
		switch {
		case err == nil:
		case errors.Is(err, os.ErrDeadlineExceeded) && cfg.PingInterval > 0:
			if awaitingPong {
				c.srv.logf(c, "no pong within %v, closing", cfg.PingTimeout)
				c.sendClose(ws.CloseGoingAway, "ping timeout", false)
				c.finish(false)
				return
			}
			if c.closeSent.Load() {
				return // we already said goodbye and the peer never answered
			}
			c.enqueue(outFrame{data: ws.EncodeFrame(ws.OpPing, nil)}, false)
			awaitingPong = true
		case n > 0:
			// Process what arrived before the error; the next read repeats it.
		case errors.Is(err, io.EOF):
			if !c.closeSent.Load() {
				c.srv.logf(c, "disconnected without a close frame")
			}
			return
		default:
			if !c.closeSent.Load() {
				c.srv.logf(c, "read failed: %v", err)
			}
			return
		}
	}
}

// handleFrame acts on one frame and reports whether the connection is done.
func (c *Conn) handleFrame(f *ws.Frame) bool {
	switch f.Opcode {
	case ws.OpPing:
		c.enqueue(outFrame{data: ws.EncodeFrame(ws.OpPong, f.Payload)}, true)
	case ws.OpPong:
		// Answers our keepalive pings; unsolicited pongs are ignored.
	case ws.OpClose:
		code, reason, err := ws.ParseClosePayload(f.Payload)
		if err != nil {
			c.fail(err)
			return true
		}
		if c.sendClose(code, "", true) {
			c.srv.logf(c, "client closed: %s", describeClose(code, reason))
		} else {
			c.srv.logf(c, "close handshake complete: %s", describeClose(code, reason))
		}
		c.finish(false)
		return true
	default:
		m, err := c.asm.Push(f)
		if err != nil {
			c.fail(err)
			return true
		}
		if m != nil {
			c.srv.onMessage(c, m)
		}
	}
	return false
}

// fail closes the connection over a protocol violation.
func (c *Conn) fail(err error) {
	pe, ok := err.(*ws.ProtocolError)
	if !ok {
		pe = &ws.ProtocolError{Code: ws.CloseInternalError, Reason: err.Error()}
	}
	c.srv.logf(c, "protocol error, closing with %d: %s", pe.Code, pe.Reason)
	c.sendClose(pe.Code, pe.Reason, true)
	c.finish(true)
}

// finish waits for our close frame to be written. With drain it then reads
// and discards until the client closes its side (or a timeout), because
// closing a socket with unread input makes the OS send a reset, and a reset
// can destroy the close frame before the client reads it.
func (c *Conn) finish(drain bool) {
	timeout := c.srv.cfg.CloseTimeout
	select {
	case <-c.done:
	case <-time.After(timeout):
		return
	}
	if drain {
		c.nc.SetReadDeadline(time.Now().Add(timeout))
		io.CopyN(io.Discard, c.nc, 16<<20)
	}
}

func describeClose(code uint16, reason string) string {
	if code == ws.CloseNoStatus {
		return "no status code"
	}
	if reason == "" {
		return itoa(int(code))
	}
	return itoa(int(code)) + " " + reason
}
