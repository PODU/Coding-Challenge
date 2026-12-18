// Command ccws is a WebSocket server (RFC 6455) built on the standard
// library's TCP sockets, SHA-1 and base64. By default it echoes every message
// back; with --chat it relays each message to all other clients.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	cfg := DefaultConfig()
	port := flag.Int("port", 9001, "TCP port to listen on")
	host := flag.String("host", "", "address to bind (default all interfaces)")
	flag.BoolVar(&cfg.Chat, "chat", false, "broadcast messages to all other clients instead of echoing")
	flag.IntVar(&cfg.MaxMessage, "max-message", cfg.MaxMessage, "largest frame or message in bytes; bigger ones close with 1009")
	flag.DurationVar(&cfg.PingInterval, "ping-interval", cfg.PingInterval, "ping clients idle for this long (0 disables keepalive)")
	flag.DurationVar(&cfg.PingTimeout, "ping-timeout", cfg.PingTimeout, "close clients that don't answer a ping within this time")
	flag.IntVar(&cfg.QueueSize, "queue", cfg.QueueSize, "outbound frames buffered per client before a chat client counts as too slow")
	flag.BoolVar(&cfg.Verbose, "v", false, "log request headers and every message")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: ccws [flags]\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if cfg.MaxMessage <= 0 {
		log.Fatal("--max-message must be positive")
	}
	if cfg.PingInterval > 0 && cfg.PingTimeout <= 0 {
		log.Fatal("--ping-timeout must be positive when keepalive is on")
	}
	log.SetFlags(log.Ltime | log.Lmicroseconds)

	addr := net.JoinHostPort(*host, fmt.Sprint(*port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	mode := "echo"
	if cfg.Chat {
		mode = "chat"
	}
	keepalive := "off"
	if cfg.PingInterval > 0 {
		keepalive = fmt.Sprintf("ping after %v idle, %v timeout", cfg.PingInterval, cfg.PingTimeout)
	}
	log.Printf("listening on ws://%s/ (%s mode, max message %d bytes, keepalive %s)", ln.Addr(), mode, cfg.MaxMessage, keepalive)
	if cfg.Chat {
		log.Printf("chat page at http://localhost:%d/chat", *port)
	}

	srv := NewServer(cfg)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("shutting down: sending 1001 to %d clients", srv.Clients())
		srv.Shutdown(3 * time.Second)
		os.Exit(0)
	}()
	if err := srv.Serve(ln); err != nil {
		log.Fatal(err)
	}
	select {} // Shutdown is running; it exits the process
}
