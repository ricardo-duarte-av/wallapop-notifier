// Command wallapop-notifier is a long-lived daemon that watches Wallapop
// searches and posts new listings and price changes into a Matrix room.
// Searches are managed at runtime with !wallapop commands in that room.
//
// Go 1.25 changed the crypto/tls default to tlssha1=0, which drops the SHA-1
// signature algorithms from the ClientHello. That shifts the TLS fingerprint
// enough that OLX's CloudFront WAF answered every request with HTTP 403 (see
// olx-notifier). Wallapop's API is also behind CloudFront, so the pre-1.25
// default is kept here too.
//
//go:debug tlssha1=1
package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/ricardo-duarte-av/wallapop-notifier/internal/config"
	"github.com/ricardo-duarte-av/wallapop-notifier/internal/matrix"
	"github.com/ricardo-duarte-av/wallapop-notifier/internal/poller"
	"github.com/ricardo-duarte-av/wallapop-notifier/internal/store"
	"github.com/ricardo-duarte-av/wallapop-notifier/internal/wallapop"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()

	// One client for the poller and the bot's category lookups, so every
	// Wallapop request shares a single pacer.
	wp := wallapop.NewClient(cfg.Wallapop.Options())

	bot, err := matrix.New(cfg, st, wp)
	if err != nil {
		log.Fatalf("matrix: %v", err)
	}

	p := poller.New(st, wp, bot,
		time.Duration(cfg.Poll.IntervalSeconds)*time.Second, cfg.Poll.Jitter(), cfg.Poll.MaxPages)
	bot.SetSeeder(p)

	// Cancel everything on SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go p.Run(ctx)

	o := wp.Options()
	log.Printf("wallapop-notifier started (site=%s, centre=%.4f,%.4f radius=%dkm, interval=%ds ±%.0f%%, db=%s)",
		o.Site, o.Latitude, o.Longitude, o.DistanceKM, cfg.Poll.IntervalSeconds, cfg.Poll.Jitter()*100, cfg.DBPath)
	if err := bot.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("matrix sync: %v", err)
	}
	log.Println("shutting down")
}
