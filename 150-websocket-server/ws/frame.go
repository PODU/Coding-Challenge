// Package ws holds the RFC 6455 protocol pieces: frame parsing and encoding,
// message reassembly, UTF-8 validation, close payloads and the opening
// handshake. None of it touches the network, so all of it is unit tested.
package ws

import (
	"encoding/binary"
	"fmt"
)

// Opcode is the 4-bit frame type.
type Opcode byte

const (
	OpContinuation Opcode = 0x0
	OpText         Opcode = 0x1
	OpBinary       Opcode = 0x2
	OpClose        Opcode = 0x8
	OpPing         Opcode = 0x9
	OpPong         Opcode = 0xA
)

// IsControl reports whether op is a control opcode (close, ping, pong or a
// reserved 0xB-0xF).
func (op Opcode) IsControl() bool { return op&0x8 != 0 }

func (op Opcode) known() bool {
	switch op {
	case OpContinuation, OpText, OpBinary, OpClose, OpPing, OpPong:
		return true
	}
	return false
}

func (op Opcode) String() string {
	switch op {
	case OpContinuation:
		return "continuation"
	case OpText:
		return "text"
	case OpBinary:
		return "binary"
	case OpClose:
		return "close"
	case OpPing:
		return "ping"
	case OpPong:
		return "pong"
	}
	return fmt.Sprintf("reserved(0x%X)", byte(op))
}

// MaxControlPayload is the largest payload a control frame may carry.
const MaxControlPayload = 125

// Frame is one decoded frame. Payload is already unmasked.
type Frame struct {
	Fin     bool
	Rsv     byte // RSV1..RSV3 as the low 3 bits
	Opcode  Opcode
	Masked  bool
	MaskKey [4]byte
	Length  uint64
	Payload []byte
}

// ParseHeader decodes a frame header from the start of b, leaving Payload
// nil. It returns the header, the number of bytes it used, and ok=false when b is too short to
// hold the whole header yet.
func ParseHeader(b []byte) (h Frame, n int, ok bool) {
	if len(b) < 2 {
		return h, 0, false
	}
	h.Fin = b[0]&0x80 != 0
	h.Rsv = (b[0] >> 4) & 0x7
	h.Opcode = Opcode(b[0] & 0x0F)
	h.Masked = b[1]&0x80 != 0
	n = 2
	switch l := b[1] & 0x7F; l {
	case 126:
		if len(b) < n+2 {
			return h, 0, false
		}
		h.Length = uint64(binary.BigEndian.Uint16(b[n:]))
		n += 2
	case 127:
		if len(b) < n+8 {
			return h, 0, false
		}
		h.Length = binary.BigEndian.Uint64(b[n:])
		n += 8
	default:
		h.Length = uint64(l)
	}
	if h.Masked {
		if len(b) < n+4 {
			return h, 0, false
		}
		copy(h.MaskKey[:], b[n:n+4])
		n += 4
	}
	return h, n, true
}

// Mask XORs p in place with key, starting at key offset 0. Masking and
// unmasking are the same operation.
func Mask(p []byte, key [4]byte) {
	for i := range p {
		p[i] ^= key[i&3]
	}
}

// ProtocolError is a reason to fail the connection. Code is the close status
// to send to the peer.
type ProtocolError struct {
	Code   uint16
	Reason string
}

func (e *ProtocolError) Error() string { return fmt.Sprintf("%d %s", e.Code, e.Reason) }

func protoErr(code uint16, format string, a ...any) *ProtocolError {
	return &ProtocolError{Code: code, Reason: fmt.Sprintf(format, a...)}
}

// Parser turns a byte stream into frames. Bytes can arrive in pieces of any
// size: Feed appends them and Next returns a frame once one is complete.
//
// Every header is checked as soon as it is complete, before its payload is
// read, so a client claiming a huge length is rejected without the server
// buffering anything.
type Parser struct {
	// MaxPayload rejects frames longer than this with 1009. Zero means no
	// limit beyond what fits in memory.
	MaxPayload uint64
	// RequireMask rejects unmasked frames with 1002 (true for a server).
	RequireMask bool

	buf     []byte // unconsumed input
	off     int    // start of unconsumed input in buf
	hdr     Frame  // current header, valid when haveHdr
	hdrLen  int
	haveHdr bool
}

// Feed queues more input.
func (p *Parser) Feed(b []byte) {
	if p.off > 0 && p.off == len(p.buf) {
		p.buf, p.off = p.buf[:0], 0
	} else if p.off > 4096 && p.off > len(p.buf)/2 {
		n := copy(p.buf, p.buf[p.off:])
		p.buf, p.off = p.buf[:n], 0
	}
	p.buf = append(p.buf, b...)
}

// Buffered is the number of input bytes not yet returned as frames.
func (p *Parser) Buffered() int { return len(p.buf) - p.off }

// Next returns the next complete frame, nil if more input is needed, or a
// *ProtocolError if the stream breaks the rules. The returned payload is a
// fresh slice the caller may keep.
func (p *Parser) Next() (*Frame, error) {
	data := p.buf[p.off:]
	if !p.haveHdr {
		h, n, ok := ParseHeader(data)
		if !ok {
			return nil, nil
		}
		if err := p.check(&h); err != nil {
			return nil, err
		}
		p.hdr, p.hdrLen, p.haveHdr = h, n, true
	}
	need := uint64(p.hdrLen) + p.hdr.Length
	if uint64(len(data)) < need {
		return nil, nil
	}
	f := p.hdr
	f.Payload = make([]byte, f.Length)
	copy(f.Payload, data[p.hdrLen:need])
	if f.Masked {
		Mask(f.Payload, f.MaskKey)
	}
	p.off += int(need)
	p.haveHdr = false
	return &f, nil
}

func (p *Parser) check(h *Frame) error {
	if h.Rsv != 0 {
		return protoErr(CloseProtocolError, "reserved bits set without an extension")
	}
	if !h.Opcode.known() {
		return protoErr(CloseProtocolError, "reserved opcode 0x%X", byte(h.Opcode))
	}
	if h.Opcode.IsControl() {
		if !h.Fin {
			return protoErr(CloseProtocolError, "fragmented control frame")
		}
		if h.Length > MaxControlPayload {
			return protoErr(CloseProtocolError, "control frame payload over 125 bytes")
		}
	}
	if h.Length>>63 != 0 {
		return protoErr(CloseProtocolError, "64-bit length has its top bit set")
	}
	if p.RequireMask && !h.Masked {
		return protoErr(CloseProtocolError, "client frame not masked")
	}
	if p.MaxPayload > 0 && h.Length > p.MaxPayload {
		return protoErr(CloseMessageTooBig, "frame of %d bytes exceeds limit of %d", h.Length, p.MaxPayload)
	}
	return nil
}

// AppendFrame appends an unmasked, unfragmented server frame to dst, choosing
// the shortest length encoding.
func AppendFrame(dst []byte, op Opcode, payload []byte) []byte {
	dst = append(dst, 0x80|byte(op))
	switch n := len(payload); {
	case n <= 125:
		dst = append(dst, byte(n))
	case n <= 0xFFFF:
		dst = append(dst, 126)
		dst = binary.BigEndian.AppendUint16(dst, uint16(n))
	default:
		dst = append(dst, 127)
		dst = binary.BigEndian.AppendUint64(dst, uint64(n))
	}
	return append(dst, payload...)
}

// EncodeFrame returns a complete server frame.
func EncodeFrame(op Opcode, payload []byte) []byte {
	return AppendFrame(make([]byte, 0, len(payload)+10), op, payload)
}
