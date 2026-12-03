// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-zcrm-hub runs the ZaloCRM fan-out described in SPEC 189.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/mqglobal/goso/gateway/internal/zcrmhub"
)

func main() {
	configPath := flag.String("config", os.Getenv("ZCRM_HUB_CONFIG"), "path to hub config (JSON)")
	addr := flag.String("listen", os.Getenv("ZCRM_HUB_LISTEN"), "listen address (overrides config)")
	flag.Parse()

	if *configPath == "" {
		log.Fatal("goso-zcrm-hub: --config (or ZCRM_HUB_CONFIG) is required")
	}
	f, err := os.Open(*configPath)
	if err != nil {
		log.Fatalf("goso-zcrm-hub: open config: %v", err)
	}
	defer f.Close()
	cfg, err := zcrmhub.Load(f)
	if err != nil {
		log.Fatalf("goso-zcrm-hub: config: %v", err)
	}
	if *addr != "" {
		cfg.Listen = *addr
	}
	if cfg.Listen == "" {
		cfg.Listen = ":18800"
	}
	hub, err := zcrmhub.New(cfg)
	if err != nil {
		log.Fatalf("goso-zcrm-hub: %v", err)
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           hub.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("goso-zcrm-hub: listening %s, %d subscriber(s), crm=%s", cfg.Listen, len(cfg.Subscribers), cfg.CRMBaseURL)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("goso-zcrm-hub: %v", err)
	}
}
