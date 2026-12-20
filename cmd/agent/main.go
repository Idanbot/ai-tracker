package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/Idanbot/ai-tracker/internal/agent"
)

func main() {
	hubURL := flag.String("hub", "", "override hub base URL (e.g. https://ai-tracker.example.ts.net)")
	hostID := flag.String("host", "", "override host identifier")
	once := flag.Bool("once", false, "scan and flush once, then exit")
	flag.Parse()

	cfg := agent.DefaultConfig()
	if *hubURL != "" {
		cfg.HubURL = *hubURL
	}
	if *hostID != "" {
		cfg.HostID = *hostID
	}

	q, err := agent.OpenQueue(cfg.StateDBPath)
	if err != nil {
		log.Fatalf("open agent queue: %v", err)
	}
	defer q.Close()

	d := agent.NewDaemon(cfg, q)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *once {
		flushed, err := d.ScanAndFlush(ctx)
		if err != nil {
			log.Fatalf("scan/flush: %v", err)
		}
		log.Printf("ai-tracker-agent flushed %d batch(es)", flushed)
		return
	}

	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()
	log.Printf("ai-tracker-agent started (host=%s, hub=%s)", cfg.HostID, cfg.HubURL)
	_, _ = d.ScanAndFlush(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if flushed, err := d.ScanAndFlush(ctx); err != nil {
				log.Printf("flush deferred (offline?): %v", err)
			} else if flushed > 0 {
				log.Printf("flushed %d batch(es)", flushed)
			}
		}
	}
}
