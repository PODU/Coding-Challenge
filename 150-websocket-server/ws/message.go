package ws

import (
	"encoding/binary"
)

// Close status codes (RFC 6455 §7.4.1).
const (
	CloseNormal          uint16 = 1000
	CloseGoingAway       uint16 = 1001
	CloseProtocolError   uint16 = 1002
	CloseUnsupportedData uint16 = 1003
	CloseNoStatus        uint16 = 1005 // never sent on the wire
	CloseAbnormal        uint16 = 1006 // never sent on the wire
	CloseInvalidPayload  uint16 = 1007
	ClosePolicyViolation uint16 = 1008
	CloseMessageTooBig   uint16 = 1009
	CloseMandatoryExt    uint16 = 1010
	CloseInternalError   uint16 = 1011
)

// ValidCloseCode reports whether code may appear in a close frame.
func ValidCloseCode(code uint16) bool {
	switch {
	case code >= 1000 && code <= 1003:
		return true
	case code >= 1007 && code <= 1011:
		return true
	case code >= 3000 && code <= 4999:
		return true
	}
	return false
}

// ParseClosePayload decodes a received close payload. An empty payload gives
// CloseNoStatus. A malformed one gives a *ProtocolError: 1002 for a 1-byte
// payload or a code that can't be sent, 1007 for a reason that isn't UTF-8.
func ParseClosePayload(p []byte) (code uint16, reason string, err error) {
	switch {
	case len(p) == 0:
		return CloseNoStatus, "", nil
	case len(p) == 1:
		return 0, "", protoErr(CloseProtocolError, "1-byte close payload")
	}
	code = binary.BigEndian.Uint16(p)
	if !ValidCloseCode(code) {
		return 0, "", protoErr(CloseProtocolError, "invalid close code %d", code)
	}
	if !ValidUTF8(p[2:]) {
		return 0, "", protoErr(CloseInvalidPayload, "close reason is not valid UTF-8")
	}
	return code, string(p[2:]), nil
}

// ClosePayload builds a close frame payload. CloseNoStatus gives an empty one.
func ClosePayload(code uint16, reason string) []byte {
	if code == CloseNoStatus {
		return nil
	}
	if len(reason) > MaxControlPayload-2 {
		reason = reason[:MaxControlPayload-2]
	}
	b := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(reason)), code)
	return append(b, reason...)
}

// Message is a complete, reassembled data message.
type Message struct {
	Opcode  Opcode // OpText or OpBinary
	Payload []byte
}

// Assembler joins data frames into messages. It enforces fragmentation
// order, the message size limit and, for text, UTF-8 validity. Text is
// validated as each fragment arrives, so bad bytes fail the connection at once
// rather than after the final fragment.
type Assembler struct {
	// MaxMessage rejects messages longer than this with 1009. Zero means no
	// limit.
	MaxMessage int

	active bool
	op     Opcode
	buf    []byte
	utf8   UTF8Validator
}

// InProgress reports whether a fragmented message has started but not ended.
func (a *Assembler) InProgress() bool { return a.active }

// Push adds a data frame (text, binary or continuation). It returns the
// message when f completes one.
func (a *Assembler) Push(f *Frame) (*Message, error) {
	switch f.Opcode {
	case OpContinuation:
		if !a.active {
			return nil, protoErr(CloseProtocolError, "continuation frame with no message in progress")
		}
	case OpText, OpBinary:
		if a.active {
			return nil, protoErr(CloseProtocolError, "new %s message while a fragmented message is in progress", f.Opcode)
		}
		a.active, a.op, a.buf = true, f.Opcode, nil
		a.utf8.Reset()
	default:
		return nil, protoErr(CloseProtocolError, "%s is not a data frame", f.Opcode)
	}
	if a.MaxMessage > 0 && len(a.buf)+len(f.Payload) > a.MaxMessage {
		a.reset()
		return nil, protoErr(CloseMessageTooBig, "message exceeds limit of %d bytes", a.MaxMessage)
	}
	if a.op == OpText && !a.utf8.Write(f.Payload) {
		a.reset()
		return nil, protoErr(CloseInvalidPayload, "text message is not valid UTF-8")
	}
	if a.buf == nil && f.Fin {
		a.buf = f.Payload // single-frame message: no copy
	} else {
		a.buf = append(a.buf, f.Payload...)
	}
	if !f.Fin {
		return nil, nil
	}
	if a.op == OpText && !a.utf8.Complete() {
		a.reset()
		return nil, protoErr(CloseInvalidPayload, "text message ends inside a UTF-8 sequence")
	}
	m := &Message{Opcode: a.op, Payload: a.buf}
	if m.Payload == nil {
		m.Payload = []byte{}
	}
	a.reset()
	return m, nil
}

func (a *Assembler) reset() {
	a.active, a.buf = false, nil
	a.utf8.Reset()
}
