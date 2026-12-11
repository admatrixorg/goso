// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-loadtest is the T2.3 load gate. It runs N turns through the
// real RunService + scheduler + SQLite store with a fixed-latency provider and
// reports p50/p95/p99, errors, heap/RSS and database connections.
//
//	go run ./scripts/loadtest -runs 50 -lane-main 30 -delay 25ms
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/scheduler"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type delayProvider struct{ delay time.Duration }

func (p delayProvider) Name() string { return "loadtest" }
func (p delayProvider) Chat(ctx context.Context, _ []llm.Message) (string, error) {
	select {
	case <-time.After(p.delay):
		return "loadtest ok", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

type report struct {
	Runs        int     `json:"runs"`
	Success     int     `json:"success"`
	Errors      int     `json:"errors"`
	P50MS       float64 `json:"p50_ms"`
	P95MS       float64 `json:"p95_ms"`
	P99MS       float64 `json:"p99_ms"`
	MaxMS       float64 `json:"max_ms"`
	BaselineP95 float64 `json:"baseline_p95_ms"`
	HeapBefore  float64 `json:"heap_before_mb"`
	HeapAfter   float64 `json:"heap_after_mb"`
	SysAfter    float64 `json:"sys_after_mb"`
	DBOpen      int     `json:"db_open_connections"`
	DBMaxOpen   int     `json:"db_max_open_connections"`
	DBWaitCount int64   `json:"db_wait_count"`
	Pass        bool    `json:"pass"`
}

func main() {
	runs := flag.Int("runs", 50, "number of concurrent runs")
	laneMain := flag.Int("lane-main", 30, "main lane cap")
	delay := flag.Duration("delay", 25*time.Millisecond, "simulated provider latency")
	baseline := flag.Float64("baseline-p95-ms", 0, "optional GoClaw p95 baseline; 0 = report only")
	ramLimit := flag.Float64("ram-limit-mb", 400, "heap-after ceiling")
	out := flag.String("json", "", "write JSON report to this path")
	flag.Parse()
	if *runs <= 0 {
		fmt.Fprintln(os.Stderr, "runs must be positive")
		os.Exit(2)
	}

	dbPath := filepath.Join(os.TempDir(), fmt.Sprintf("goso-load-%d.db", time.Now().UnixNano()))
	defer os.Remove(dbPath)
	st, err := store.OpenSQLite(dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(2)
	}
	defer st.Close()
	ag, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "load", DisplayName: "Load"})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create agent:", err)
		os.Exit(2)
	}
	sessions := make([]*store.Session, 0, *runs)
	for i := 0; i < *runs; i++ {
		s, err := st.CreateSession(store.Session{TenantID: "default", AgentID: ag.ID, Label: fmt.Sprintf("load-%d", i)})
		if err != nil {
			fmt.Fprintln(os.Stderr, "create session:", err)
			os.Exit(2)
		}
		sessions = append(sessions, s)
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	rt := agent.New(st, nil, nil, nil, delayProvider{delay: *delay})
	sc := scheduler.New(scheduler.Config{
		Limits: map[string]int{
			scheduler.LaneMain: *laneMain, scheduler.LaneSubagent: 50,
			scheduler.LaneTeam: 100, scheduler.LaneCron: 30,
		},
		QueueCapacity: *runs * 2,
	})
	svc := runservice.New(st, rt).WithScheduler(sc)

	var (
		mu        sync.Mutex
		durations []time.Duration
		errs      []string
		wg        sync.WaitGroup
	)
	start := time.Now()
	for i := 0; i < *runs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			t0 := time.Now()
			_, err := svc.Execute(context.Background(), runservice.RunRequest{
				TenantID: "default", AgentID: ag.ID, SessionID: sessions[i].ID,
				Channel: "load", Message: fmt.Sprintf("job %d", i),
			})
			mu.Lock()
			durations = append(durations, time.Since(t0))
			if err != nil {
				errs = append(errs, err.Error())
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	var dbOpen, dbMaxOpen int
	var dbWait int64
	if db, ok := st.SQL(); ok {
		stats := db.Stats()
		dbOpen, dbMaxOpen, dbWait = stats.OpenConnections, stats.MaxOpenConnections, stats.WaitCount
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	rep := report{
		Runs: *runs, Success: *runs - len(errs), Errors: len(errs),
		P50MS: ms(percentile(durations, 0.50)), P95MS: ms(percentile(durations, 0.95)),
		P99MS: ms(percentile(durations, 0.99)), MaxMS: ms(durations[len(durations)-1]),
		BaselineP95: *baseline, HeapBefore: mb(before.HeapAlloc), HeapAfter: mb(after.HeapAlloc),
		SysAfter: mb(after.Sys), DBOpen: dbOpen, DBMaxOpen: dbMaxOpen, DBWaitCount: dbWait,
	}
	rep.Pass = rep.Errors == 0 && rep.HeapAfter < *ramLimit && (rep.BaselineP95 <= 0 || rep.P95MS <= rep.BaselineP95)
	body, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(body))
	if *out != "" {
		if err := os.WriteFile(*out, append(body, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "write report:", err)
			os.Exit(2)
		}
	}
	fmt.Printf("elapsed=%s errors=%v\n", elapsed.Round(time.Millisecond), errs)
	if !rep.Pass {
		os.Exit(1)
	}
}

func percentile(xs []time.Duration, p float64) time.Duration {
	if len(xs) == 0 {
		return 0
	}
	idx := int(float64(len(xs)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(xs) {
		idx = len(xs) - 1
	}
	return xs[idx]
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
func mb(b uint64) float64        { return float64(b) / (1024 * 1024) }
