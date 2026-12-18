package ws

import (
	"crypto/sha1"
	"encoding/base64"
	"net/http"
	"strings"
)

// GUID is appended to the client key before hashing (RFC 6455 §1.3).
const GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// AcceptKey computes Sec-WebSocket-Accept for a Sec-WebSocket-Key.
func AcceptKey(key string) string {
	h := sha1.Sum([]byte(key + GUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// HandshakeError says why an upgrade request was refused and which HTTP
// status to answer with.
type HandshakeError struct {
	Status int
	Reason string
}

func (e *HandshakeError) Error() string { return e.Reason }

// IsUpgrade reports whether r asks for a WebSocket upgrade at all, so a server
// can tell a browser fetching a page from a broken handshake.
func IsUpgrade(r *http.Request) bool {
	return r.Header.Get("Upgrade") != "" || r.Header.Get("Sec-Websocket-Key") != ""
}

// CheckUpgrade validates an opening handshake request and returns the
// client's key. Header names are matched case-insensitively by net/http;
// header values are matched case-insensitively here, and Connection may list
// other tokens besides Upgrade (Firefox sends "keep-alive, Upgrade").
func CheckUpgrade(r *http.Request) (key string, err error) {
	bad := func(reason string) (string, error) {
		return "", &HandshakeError{Status: http.StatusBadRequest, Reason: reason}
	}
	if r.Method != http.MethodGet {
		return bad("method must be GET")
	}
	if r.ProtoMajor != 1 || r.ProtoMinor < 1 {
		return bad("HTTP/1.1 or later required")
	}
	if !headerHasToken(r.Header, "Upgrade", "websocket") {
		return bad("missing or invalid Upgrade header")
	}
	if !headerHasToken(r.Header, "Connection", "upgrade") {
		return bad("missing or invalid Connection header")
	}
	key = strings.TrimSpace(r.Header.Get("Sec-Websocket-Key"))
	if key == "" {
		return bad("missing Sec-WebSocket-Key")
	}
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 16 {
		return bad("Sec-WebSocket-Key must be 16 bytes, base64-encoded")
	}
	switch v := strings.TrimSpace(r.Header.Get("Sec-Websocket-Version")); v {
	case "13":
	case "":
		return bad("missing Sec-WebSocket-Version")
	default:
		return "", &HandshakeError{Status: http.StatusUpgradeRequired, Reason: "unsupported version " + v}
	}
	return key, nil
}

func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}
