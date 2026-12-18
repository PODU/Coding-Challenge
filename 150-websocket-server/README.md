# WebSocket server — Coding Challenge #150

`ccws`, a WebSocket server (RFC 6455) in Go. It handles the opening handshake,
frame decoding and encoding, fragmentation, UTF-8 validation, ping/pong, the
closing handshake, size limits and keepalive. It runs as an echo server, or
with `--chat` it relays each message to every other client. It uses the
standard library's TCP sockets, SHA-1 and base64. There's no WebSocket
library.

Source: https://codingchallenges.substack.com/p/coding-challenge-150-websocket-server

## Build & test

```sh
go build -o ccws .        # ccws.exe on Windows
go vet ./...
go test ./...
```

Requires Go 1.24+. Standard library only, no third-party dependencies.

## Usage

```
ccws [flags]

  -port int               TCP port to listen on (default 9001)
  -host string            address to bind (default all interfaces)
  -chat                   broadcast messages to all other clients instead of echoing
  -max-message int        largest frame or message in bytes; bigger ones close
                          with 1009 (default 1048576)
  -ping-interval duration ping clients idle for this long, 0 disables keepalive
                          (default 30s)
  -ping-timeout duration  close clients that don't answer a ping within this
                          time (default 10s)
  -queue int              outbound frames buffered per client before a chat
                          client counts as too slow (default 256)
  -v                      log request headers and every message
```

Go's flag package accepts `--chat` as well as `-chat`. Ctrl+C sends close
code 1001 (going away) to every client, waits up to 3 s for their replies,
then exits.

In chat mode, open `http://localhost:9001/chat` in a few browser tabs. The
same page also works opened straight from `chat.html`, or with
`?ws=ws://host:port/` to point it elsewhere. Browser tabs and `websocat`
clients can talk to each other.

### The challenge's steps

```sh
curl -i http://localhost:9001/                                   # 400            (steps 1-2)
curl -i -H "Connection: Upgrade" -H "Upgrade: websocket" \
     -H "Sec-WebSocket-Version: 8" -H "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" \
     http://localhost:9001/                                      # 426 + Sec-WebSocket-Version: 13
curl -i -N -H "Connection: Upgrade" -H "Upgrade: websocket" \
     -H "Sec-WebSocket-Version: 13" -H "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" \
     http://localhost:9001/                                      # 101, s3pPLMBiTxaQ9kYGzzhZRbK+xOo=  (step 3)
websocat ws://localhost:9001/                                    # echo           (step 6)
ccws --chat                                                      # broadcast      (step 13)
ccws --max-message 1024                                          # 2000 bytes -> close 1009 (step 14)
ccws --ping-interval 2s --ping-timeout 1s                        # silent client closed after ~3 s
```

## How it works

- `ws/` is the protocol, with no networking, so all of it is unit tested.
  - `Parser` takes bytes in pieces of any size (`Feed`) and returns whole,
    unmasked frames (`Next`). It checks each header as soon as the header is
    complete, before any payload arrives: RSV bits, reserved opcodes,
    fragmented or oversized control frames, unmasked client frames, and the
    size limit. A header claiming a 4 GB payload is refused with 1009 at
    once, and nothing is allocated for it.
  - `Assembler` joins fragments into messages. It rejects a continuation
    with nothing in progress, or a new message that starts mid-message
    (1002). It enforces the size limit on the joined message (1009).
  - `UTF8Validator` checks text as each fragment arrives, so a multi-byte
    character split across fragments is accepted. Overlong forms, surrogates
    and code points above U+10FFFF are rejected with 1007, in the frame where
    they appear rather than at the end of the message.
  - `ParseClosePayload` rejects a 1-byte payload and codes outside 1000–1003,
    1007–1011 and 3000–4999 (1002), and reasons that aren't UTF-8 (1007).
  - `CheckUpgrade` answers 400 for a bad handshake and 426 for a version
    other than 13. Header values are matched case-insensitively, and
    `Connection` may hold more than one token (Firefox sends
    `keep-alive, Upgrade`).
- `server.go` reads the HTTP request with `net/http`'s parser, capped at
  16 KiB, and writes responses by hand. Any frame bytes that came in the same
  packet as the request are passed on to the frame parser.
- `conn.go`: each connection has a reader goroutine and a writer goroutine
  with a bounded queue between them.
  - Echoes, pongs and close frames wait for queue space, so a client that
    won't read slows only itself. A write stuck for 10 s drops it.
  - Chat broadcasts encode the frame once and never wait. If a client's
    queue is full, it's too slow, so it is dropped rather than allowed to
    stall the broadcast or buffer without limit.
  - Keepalive uses read deadlines. After `ping-interval` with no data the
    server sends a ping. If nothing arrives within `ping-timeout`, it closes
    with 1001. Any frame counts as a sign of life, not only a pong.
  - Closing: when the client starts the close, the server echoes its status
    code (an empty close gets an empty reply) and drops the TCP connection.
    When the server closes over an error, it sends the close frame,
    half-closes the socket, and reads until the client hangs up (at most
    2 s). Closing a socket with unread input makes the OS send a reset,
    which can destroy the close frame before the client reads it.

## Verification

- `go test ./ws`: the RFC §5.7 vectors (masked `Hello`, 16- and 64-bit
  lengths). The parser gives the same frames whether fed all at once or one
  byte at a time. Also covered: every rejection rule, the encoder's three
  length forms, `Hello` → `81 05 48 65 6c 6c 6f`, the accept key, kosme and
  the bad-UTF-8 cases, close payloads and handshake status codes.
- `go test .` runs a real server on a loopback port and drives it with raw
  hand-built frames. It covers:
  - every curl case from steps 1–3
  - echo at 0, 125, 126, 65535, 65536 and 70000 bytes
  - ping → `8a 05 48 65 6c 6c 6f`, and unsolicited pongs ignored
  - fragments with a ping in between (pong first, then `Hello`), and a UTF-8
    character split across fragments
  - the close frame and disconnect for each error: 1002, 1007 and 1009
  - the 4 GB length claim, closed in well under a second
  - keepalive: a silent client gets a ping, then 1001; a client that
    answers stays connected
  - chat: messages go to the others only, and a client that never reads is
    dropped while a reading client still gets every message
  - 100 connections, 50 dropped without a close frame, the other 50 still
    echo and the connection count returns to 50
  - shutdown sends 1001
- Checked by hand against Node 22's built-in `WebSocket` client:
  - text echo of 5, 200, 70,000 and 1,048,576 bytes, and a 100,000-byte
    binary round trip
  - a 1,048,577-byte message gets close 1009
  - a client close gives `wasClean: true`
  - three chat clients each see only the others' messages
  - with `--ping-interval 2s --ping-timeout 1s`, Node clients stay connected,
    while a raw connection that never answers is pinged and closed 3.0 s
    after the upgrade
- Autobahn: `autobahn/config/fuzzingclient.json` is the challenge's config.
  Run the challenge's `docker run` command from the `autobahn/` directory
  while `ccws` is running in echo mode.
