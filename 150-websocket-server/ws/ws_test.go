package ws

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// maskedFrame builds a client frame with a fixed key.
func maskedFrame(b0 byte, payload []byte) []byte {
	key := [4]byte{0x37, 0xfa, 0x21, 0x3d}
	out := []byte{b0}
	switch n := len(payload); {
	case n <= 125:
		out = append(out, 0x80|byte(n))
	case n <= 0xFFFF:
		out = append(out, 0x80|126, byte(n>>8), byte(n))
	default:
		out = append(out, 0x80|127, 0, 0, 0, 0, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	out = append(out, key[:]...)
	p := append([]byte(nil), payload...)
	Mask(p, key)
	return append(out, p...)
}

func codeOf(err error) uint16 {
	var pe *ProtocolError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return 0
}

// Step 3
func TestAcceptKey(t *testing.T) {
	if got := AcceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("got %s", got)
	}
}

// Step 4
func TestParseHeader(t *testing.T) {
	tests := []struct {
		in     string
		fin    bool
		op     Opcode
		masked bool
		length uint64
		hdrLen int
	}{
		{"81 85 37 fa 21 3d 7f 9f 4d 51 58", true, OpText, true, 5, 6},
		{"82 7e 01 00", true, OpBinary, false, 256, 4},
		{"82 7f 00 00 00 00 00 01 00 00", true, OpBinary, false, 65536, 10},
		{"01 03", false, OpText, false, 3, 2},
	}
	for _, tt := range tests {
		h, n, ok := ParseHeader(unhex(t, tt.in))
		if !ok || h.Fin != tt.fin || h.Opcode != tt.op || h.Masked != tt.masked || h.Length != tt.length || n != tt.hdrLen {
			t.Errorf("%s: got %+v n=%d ok=%v", tt.in, h, n, ok)
		}
	}
	// Every strict prefix of a header is incomplete.
	full := unhex(t, "82 ff 00 00 00 00 00 01 00 00 01 02 03 04")
	for i := 0; i < len(full); i++ {
		if _, _, ok := ParseHeader(full[:i]); ok {
			t.Errorf("prefix of %d bytes parsed", i)
		}
	}
	if h, _, _ := ParseHeader(unhex(t, "c1 80")); h.Rsv != 4 {
		t.Errorf("RSV1 decoded as %d", h.Rsv)
	}
}

// Step 5
func TestUnmaskHello(t *testing.T) {
	p := unhex(t, "7f 9f 4d 51 58")
	Mask(p, [4]byte{0x37, 0xfa, 0x21, 0x3d})
	if string(p) != "Hello" {
		t.Fatalf("got %q", p)
	}
}

func parseAll(t *testing.T, p *Parser) []*Frame {
	t.Helper()
	var out []*Frame
	for {
		f, err := p.Next()
		if err != nil {
			t.Fatal(err)
		}
		if f == nil {
			return out
		}
		out = append(out, f)
	}
}

func TestParserSplitInput(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 70000)
	mid := bytes.Repeat([]byte("y"), 300)
	stream := append(unhex(t, "81 85 37 fa 21 3d 7f 9f 4d 51 58"), maskedFrame(0x82, big)...)
	stream = append(stream, maskedFrame(0x89, nil)...)
	stream = append(stream, maskedFrame(0x82, mid)...)
	want := [][]byte{[]byte("Hello"), big, {}, mid}

	check := func(name string, frames []*Frame) {
		if len(frames) != len(want) {
			t.Fatalf("%s: %d frames", name, len(frames))
		}
		for i, f := range frames {
			if !bytes.Equal(f.Payload, want[i]) {
				t.Errorf("%s: frame %d payload differs (%d bytes)", name, i, len(f.Payload))
			}
		}
	}

	var all Parser
	all.RequireMask = true
	all.Feed(stream)
	check("all at once", parseAll(t, &all))

	var one Parser
	one.RequireMask = true
	var frames []*Frame
	for i := range stream {
		one.Feed(stream[i : i+1])
		frames = append(frames, parseAll(t, &one)...)
	}
	check("byte at a time", frames)
	if one.Buffered() != 0 {
		t.Errorf("%d bytes left over", one.Buffered())
	}
}

func TestParserRejects(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		code uint16
	}{
		{"unmasked", unhex(t, "81 05 48 65 6c 6c 6f"), 1002},
		{"RSV1", unhex(t, "c1 80 00 00 00 00"), 1002},
		{"RSV3", unhex(t, "91 80 00 00 00 00"), 1002},
		{"opcode 3", unhex(t, "83 80 00 00 00 00"), 1002},
		{"opcode 7", unhex(t, "87 80 00 00 00 00"), 1002},
		{"opcode B", unhex(t, "8b 80 00 00 00 00"), 1002},
		{"opcode F", unhex(t, "8f 80 00 00 00 00"), 1002},
		{"fragmented ping", unhex(t, "09 80 00 00 00 00"), 1002},
		{"fragmented close", unhex(t, "08 80 00 00 00 00"), 1002},
		{"ping 126 bytes", maskedFrame(0x89, make([]byte, 126)), 1002},
		{"64-bit top bit", unhex(t, "82 ff 80 00 00 00 00 00 00 00 00 00 00 00"), 1002},
		{"too big", maskedFrame(0x82, make([]byte, 2000)), 1009},
		// A header claiming several GB is refused with no payload sent.
		{"huge claim", unhex(t, "82 ff 00 00 00 01 00 00 00 00 01 02 03 04"), 1009},
	}
	for _, tt := range tests {
		p := Parser{RequireMask: true, MaxPayload: 1024}
		p.Feed(tt.in)
		_, err := p.Next()
		if got := codeOf(err); got != tt.code {
			t.Errorf("%s: got %d (%v), want %d", tt.name, got, err, tt.code)
		}
	}
}

// Step 6
func TestEncodeFrame(t *testing.T) {
	if got := EncodeFrame(OpText, []byte("Hello")); !bytes.Equal(got, unhex(t, "81 05 48 65 6c 6c 6f")) {
		t.Errorf("Hello: % x", got)
	}
	for _, n := range []int{0, 125, 126, 65535, 65536, 70000} {
		f := EncodeFrame(OpBinary, make([]byte, n))
		var p Parser
		p.Feed(f)
		got, err := p.Next()
		if err != nil || got == nil || got.Masked || int(got.Length) != n || got.Opcode != OpBinary || !got.Fin {
			t.Errorf("n=%d: %+v %v", n, got, err)
		}
		wantHdr := 2
		if n > 65535 {
			wantHdr = 10
		} else if n > 125 {
			wantHdr = 4
		}
		if len(f) != wantHdr+n {
			t.Errorf("n=%d: header is %d bytes, want %d", n, len(f)-n, wantHdr)
		}
	}
	if got := EncodeFrame(OpPong, []byte("Hello")); !bytes.Equal(got, unhex(t, "8a 05 48 65 6c 6c 6f")) {
		t.Errorf("pong: % x", got)
	}
}

// Steps 8, 9 and 11
func TestAssembler(t *testing.T) {
	frame := func(fin bool, op Opcode, p string) *Frame {
		return &Frame{Fin: fin, Opcode: op, Payload: unhexOrText(p)}
	}
	type step struct {
		f    *Frame
		want string // message expected after this frame, "" for none
		code uint16 // error expected
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"single", []step{{frame(true, OpText, "Hello"), "Hello", 0}}},
		{"fragmented", []step{{frame(false, OpText, "Hel"), "", 0}, {frame(true, OpContinuation, "lo"), "Hello", 0}}},
		{"three parts", []step{{frame(false, OpBinary, "a"), "", 0}, {frame(false, OpContinuation, ""), "", 0}, {frame(true, OpContinuation, "b"), "ab", 0}}},
		{"kosme", []step{{frame(true, OpText, "hex:cebae1bdb9cf83cebcceb5"), "hex:cebae1bdb9cf83cebcceb5", 0}}},
		{"bad utf8", []step{{frame(true, OpText, "hex:ceba ff"), "", 1007}}},
		{"bad utf8 in first fragment", []step{{frame(false, OpText, "hex:ff"), "", 1007}}},
		{"split char", []step{{frame(false, OpText, "hex:ce"), "", 0}, {frame(true, OpContinuation, "hex:ba"), "κ", 0}}},
		{"truncated char", []step{{frame(false, OpText, "hex:ce"), "", 0}, {frame(true, OpContinuation, ""), "", 1007}}},
		{"binary not validated", []step{{frame(true, OpBinary, "hex:ff fe"), "hex:fffe", 0}}},
		{"orphan continuation", []step{{frame(true, OpContinuation, "x"), "", 1002}}},
		{"interleaved message", []step{{frame(false, OpText, "a"), "", 0}, {frame(true, OpText, "b"), "", 1002}}},
		{"too big", []step{{frame(false, OpBinary, strings.Repeat("a", 600)), "", 0}, {frame(true, OpContinuation, strings.Repeat("a", 600)), "", 1009}}},
	}
	for _, tt := range tests {
		a := Assembler{MaxMessage: 1024}
		for i, s := range tt.steps {
			m, err := a.Push(s.f)
			if got := codeOf(err); got != s.code {
				t.Errorf("%s step %d: error %v, want code %d", tt.name, i, err, s.code)
				break
			}
			switch {
			case s.want == "" && m != nil:
				t.Errorf("%s step %d: unexpected message %q", tt.name, i, m.Payload)
			case s.want != "" && (m == nil || !bytes.Equal(m.Payload, unhexOrText(s.want))):
				t.Errorf("%s step %d: got %v, want %q", tt.name, i, m, s.want)
			}
		}
	}
}

func unhexOrText(s string) []byte {
	if h, ok := strings.CutPrefix(s, "hex:"); ok {
		b, err := hex.DecodeString(strings.ReplaceAll(h, " ", ""))
		if err != nil {
			panic(err)
		}
		return b
	}
	return []byte(s)
}

func TestUTF8(t *testing.T) {
	valid := []string{"", "abc", "κόσμε", "hex:f4 8f bf bf", "hex:ef bf bf", "hex:f0 90 80 80", "hex:ed 9f bf"}
	invalid := []string{
		"hex:ff", "hex:c0 80", "hex:c1 bf", // overlong 2-byte
		"hex:e0 80 80", "hex:e0 9f bf", // overlong 3-byte
		"hex:ed a0 80", "hex:ed bf bf", // surrogates
		"hex:f0 80 80 80", "hex:f4 90 80 80", "hex:f5 80 80 80", // overlong 4-byte, > U+10FFFF
		"hex:80", "hex:ce", "hex:ce 41",
	}
	for _, s := range valid {
		b := unhexOrText(s)
		if !ValidUTF8(b) {
			t.Errorf("%s rejected", s)
		}
		// Byte by byte must agree.
		var v UTF8Validator
		for i := range b {
			if !v.Write(b[i : i+1]) {
				t.Errorf("%s rejected at byte %d", s, i)
			}
		}
		if !v.Complete() {
			t.Errorf("%s incomplete", s)
		}
	}
	for _, s := range invalid {
		if ValidUTF8(unhexOrText(s)) {
			t.Errorf("%s accepted", s)
		}
	}
}

// Steps 10 and 11
func TestClosePayload(t *testing.T) {
	tests := []struct {
		in      string
		code    uint16
		errCode uint16
	}{
		{"", CloseNoStatus, 0},
		{"03e8", 1000, 0},
		{"03e8 48 69", 1000, 0},
		{"0bb8", 3000, 0},
		{"1387", 4999, 0},
		{"03", 0, 1002},
		{"03ed", 0, 1002}, // 1005
		{"03ee", 0, 1002}, // 1006
		{"03ec", 0, 1002}, // 1004
		{"03f7", 0, 1002}, // 1015
		{"0063", 0, 1002}, // 99
		{"1388", 0, 1002}, // 5000
		{"03e8 ff", 0, 1007},
	}
	for _, tt := range tests {
		code, _, err := ParseClosePayload(unhex(t, tt.in))
		if codeOf(err) != tt.errCode || (err == nil && code != tt.code) {
			t.Errorf("%q: code %d err %v", tt.in, code, err)
		}
	}
	if got := ClosePayload(1007, ""); !bytes.Equal(got, unhex(t, "03ef")) {
		t.Errorf("1007 payload % x", got)
	}
	if got := ClosePayload(CloseNoStatus, "x"); len(got) != 0 {
		t.Errorf("no-status payload % x", got)
	}
}

// Step 2
func TestCheckUpgrade(t *testing.T) {
	base := func() *http.Request {
		r, _ := http.NewRequest("GET", "http://localhost:9001/", nil)
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Sec-WebSocket-Version", "13")
		r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		return r
	}
	if key, err := CheckUpgrade(base()); err != nil || key != "dGhlIHNhbXBsZSBub25jZQ==" {
		t.Fatalf("valid request: %q %v", key, err)
	}
	r := base()
	r.Header.Set("Upgrade", "WebSocket")
	r.Header.Set("Connection", "keep-alive, Upgrade")
	if _, err := CheckUpgrade(r); err != nil {
		t.Errorf("Firefox-style headers rejected: %v", err)
	}

	status := func(mod func(*http.Request)) int {
		r := base()
		mod(r)
		_, err := CheckUpgrade(r)
		if err == nil {
			return 101
		}
		return err.(*HandshakeError).Status
	}
	cases := map[string]struct {
		mod  func(*http.Request)
		want int
	}{
		"POST":        {func(r *http.Request) { r.Method = "POST" }, 400},
		"no Upgrade":  {func(r *http.Request) { r.Header.Del("Upgrade") }, 400},
		"Upgrade h2c": {func(r *http.Request) { r.Header.Set("Upgrade", "h2c") }, 400},
		"no Conn":     {func(r *http.Request) { r.Header.Del("Connection") }, 400},
		"no key":      {func(r *http.Request) { r.Header.Del("Sec-WebSocket-Key") }, 400},
		"short key":   {func(r *http.Request) { r.Header.Set("Sec-WebSocket-Key", "YWJj") }, 400},
		"no version":  {func(r *http.Request) { r.Header.Del("Sec-WebSocket-Version") }, 400},
		"version 8":   {func(r *http.Request) { r.Header.Set("Sec-WebSocket-Version", "8") }, 426},
	}
	for name, c := range cases {
		if got := status(c.mod); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}
