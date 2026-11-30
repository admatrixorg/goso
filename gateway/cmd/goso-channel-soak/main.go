// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-channel-soak is the T7.2 accelerated channel soak. It drives
// the durable queue for N channel configs and reports loss, dedupe, retries
// and latency. For the full 24h gate run with a long -messages value.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mqglobal/goso/gateway/internal/channel"
	"github.com/mqglobal/goso/gateway/internal/channelqueue"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type report struct {
	Channels    int     `json:"channels"`
	Enqueued    int     `json:"enqueued"`
	Duplicates  int     `json:"duplicates"`
	Done        int     `json:"done"`
	Dead        int     `json:"dead"`
	P95MS       float64 `json:"p95_ms"`
	ElapsedMS   int64   `json:"elapsed_ms"`
	RateLimited int     `json:"rate_limited"`
	Pass        bool    `json:"pass"`
}

func main() {
	channels := flag.Int("channels", 12, "channel configs to simulate")
	messages := flag.Int("messages", 50, "messages per channel")
	delay := flag.Duration("delay", 2*time.Millisecond, "simulated provider latency")
	out := flag.String("json", "", "write JSON report path")
	flag.Parse()
	if *channels <= 0 || *messages <= 0 {
		fmt.Fprintln(os.Stderr, "channels and messages must be positive")
		os.Exit(2)
	}
	dbPath := filepath.Join(os.TempDir(), fmt.Sprintf("goso-channel-soak-%d.db", time.Now().UnixNano()))
	defer os.Remove(dbPath)
	st, err := store.OpenSQLite(dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(2)
	}
	defer st.Close()
	q := store.ChannelQueue(st)
	if q == nil {
		fmt.Fprintln(os.Stderr, "channel queue missing")
		os.Exit(2)
	}
	total := *channels * *messages
	limiter := channel.NewRateLimiter(1000, 100)
	for i := 0; i < *channels; i++ {
		ch := fmt.Sprintf("chan-%02d", i)
		if err := q.EnsureChannelInstance(store.ChannelInstance{TenantID: "default", Channel: ch, Account: "bot"}); err != nil {
			fmt.Fprintln(os.Stderr, "instance:", err)
			os.Exit(2)
		}
		for j := 0; j < *messages; j++ {
			if _, err := channelqueue.Enqueue(st, store.ChannelMessage{
				TenantID: "default", Direction: store.ChannelDirectionInbound, Channel: ch,
				Dest: ch, AgentID: "agent", DedupeKey: fmt.Sprintf("%s:%d", ch, j),
				Body: fmt.Sprintf("message %d", j),
			}); err != nil {
				fmt.Fprintln(os.Stderr, "enqueue:", err)
				os.Exit(2)
			}
		}
	}
	// Duplicate enqueue must be rejected by the dedupe key.
	dups := 0
	for i := 0; i < *channels; i++ {
		ch := fmt.Sprintf("chan-%02d", i)
		ok, err := channelqueue.Enqueue(st, store.ChannelMessage{
			TenantID: "default", Direction: store.ChannelDirectionInbound, Channel: ch,
			Dest: ch, AgentID: "agent", DedupeKey: fmt.Sprintf("%s:%d", ch, 0), Body: "dup",
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "duplicate enqueue:", err)
			os.Exit(2)
		}
		if !ok {
			dups++
		}
	}

	var latencies []time.Duration
	rateLimited := 0
	handler := func(ctx context.Context, msg *store.ChannelMessage) error {
		start := time.Now()
		if !limiter.Allow(msg.TenantID, msg.Channel) {
			rateLimited++
			if err := limiter.Wait(ctx, msg.TenantID, msg.Channel); err != nil {
				return err
			}
		}
		select {
		case <-time.After(*delay):
		case <-ctx.Done():
			return ctx.Err()
		}
		latencies = append(latencies, time.Since(start))
		return nil
	}
	worker := channelqueue.New(st, handler, channelqueue.Config{Interval: time.Hour, Batch: 50, StaleAfter: time.Minute})
	start := time.Now()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if _, err := worker.ProcessOnce(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "process:", err)
			os.Exit(2)
		}
		doneN, _ := q.CountChannelMessages("default", "", store.ChannelDone)
		deadN, _ := q.CountChannelMessages("default", "", store.ChannelDead)
		if doneN+deadN >= total || time.Now().After(deadline) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	elapsed := time.Since(start)
	doneN, _ := q.CountChannelMessages("default", "", store.ChannelDone)
	deadN, _ := q.CountChannelMessages("default", "", store.ChannelDead)
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	rep := report{
		Channels: *channels, Enqueued: total, Duplicates: dups,
		Done: doneN, Dead: deadN, P95MS: percentileMS(latencies, 0.95),
		ElapsedMS: elapsed.Milliseconds(), RateLimited: rateLimited,
	}
	rep.Pass = rep.Done == total && rep.Dead == 0 && rep.Duplicates == *channels
	body, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(body))
	if *out != "" {
		_ = os.WriteFile(*out, append(body, '\n'), 0o644)
	}
	if !rep.Pass {
		os.Exit(1)
	}
}

func percentileMS(xs []time.Duration, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	i := int(float64(len(xs)-1) * p)
	if i < 0 {
		i = 0
	}
	if i >= len(xs) {
		i = len(xs) - 1
	}
	return float64(xs[i].Microseconds()) / 1000
}
