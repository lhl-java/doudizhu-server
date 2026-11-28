package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/server"
)

func main() {
	httpAddr := flag.String("http", ":18082", "HTTP lobby/match/friend-room listen address")
	tcpAddr := flag.String("tcp", ":19200", "Native TCP battle listen address (PC/Android/iOS)")
	wsAddr := flag.String("ws", ":19201", "Binary WebSocket listen address (WebGL/WeChat Mini-Game)")
	publicTCP := flag.String("public-tcp", "", "Advertised TCP host:port returned by match API")
	publicWS := flag.String("public-ws", "", "Advertised WS/WSS URL returned by match API")
	platformURL := flag.String("platform-url", "", "Optional xuanming-server-base HTTP bridge URL")
	platformKey := flag.String("platform-key", "", "Optional X-Internal-Key for xuanming-server-base bridge")
	ticketSecret := flag.String("ticket-secret", "", "HMAC secret for table tickets (empty = dev mode)")
	startBeans := flag.Int64("start-beans", 10000, "Initial beans for in-memory dev bridge")
	flag.Parse()

	var bridge platform.Bridge
	if *platformURL != "" {
		log.Printf("[ddz-battle] using XuanmingHTTPBridge -> %s", *platformURL)
		bridge = platform.NewXuanmingHTTPBridge(*platformURL, *platformKey, *ticketSecret)
	} else {
		log.Printf("[ddz-battle] using MemoryBridge (startBeans=%d, ticketAuth=%v)", *startBeans, *ticketSecret != "")
		bridge = platform.NewMemoryBridge(*startBeans, *ticketSecret)
	}

	srv := server.New(server.Config{
		HTTPAddr:      *httpAddr,
		TCPAddr:       *tcpAddr,
		WSAddr:        *wsAddr,
		PublicTCPHost: *publicTCP,
		PublicWSURL:   *publicWS,
	}, bridge)
	if err := srv.Start(); err != nil {
		log.Fatalf("start ddz-battle failed: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	log.Println("[ddz-battle] shutting down...")
	_ = srv.Close()
}
