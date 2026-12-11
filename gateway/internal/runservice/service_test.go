// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package runservice

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/eventbus"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/scheduler"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type failProvider struct{ err error }

func (p failProvider) Name() string { return "fail" }
func (p failProvider) Chat(context.Context, []llm.Message) (string, error) {
	return "", p.err
}

func testStore(t *testing.T) (*store.SQLiteStore, *store.Agent, *store.Session) {
	t.Helper()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	a, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "desk", DisplayName: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(store.Session{TenantID: "default", AgentID: a.ID, Label: "runservice-test"})
	if err != nil {
		t.Fatal(err)
	}
	return st, a, sess
}

func TestExecuteWritesCompletedRun(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	svc := New(st, rt)

	res, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Channel: "http", Message: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.RunID == "" || res.Chat == nil {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Chat.Reply, "hello") {
		t.Fatalf("reply = %q", res.Chat.Reply)
	}
	got, err := store.Runs(st).GetRun("default", res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.RunCompleted || got.Channel != "http" || got.OutputPreview == "" {
		t.Fatalf("run = %+v", got)
	}
	ts := store.Telemetry(st)
	if ts == nil {
		t.Fatal("telemetry store missing")
	}
	if traces, total := ts.ListTraces("default", "", "", 10, 0); total != 1 || len(traces) != 1 {
		t.Fatalf("traces = %d/%d", len(traces), total)
	}
	if timeline := ts.ListRunTimeline("default", res.RunID, 10); len(timeline) < 2 {
		t.Fatalf("timeline = %+v", timeline)
	}
}

func TestExecuteUsesSchedulerLane(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	sc := scheduler.New(scheduler.Config{Limits: map[string]int{scheduler.LaneMain: 2, scheduler.LaneCron: 1}, QueueCapacity: 10})
	svc := New(st, rt).WithScheduler(sc)
	if _, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Channel: "ws", Message: "hi",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Channel: "cron", Message: "tick",
	}); err != nil {
		t.Fatal(err)
	}
	snap := sc.Snapshot()
	if snap.Lanes[scheduler.LaneMain].Completed != 1 || snap.Lanes[scheduler.LaneCron].Completed != 1 {
		t.Fatalf("scheduler snapshot = %+v", snap)
	}
	if LaneForChannel("heartbeat") != scheduler.LaneCron || LaneForChannel("http") != scheduler.LaneMain {
		t.Fatal("lane mapping wrong")
	}
}

func TestExecuteWithIDKeepsRunID(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	svc := New(st, rt)
	res, err := svc.ExecuteWithID(context.Background(), "run-fixed", RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Message: "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.RunID != "run-fixed" {
		t.Fatalf("run id = %q", res.RunID)
	}
	if _, err := store.Runs(st).GetRun("default", "run-fixed"); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteWritesUsageAttribution(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	svc := New(st, rt)
	res, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Channel: "http", Message: "tính usage",
	})
	if err != nil {
		t.Fatal(err)
	}
	us := store.Usage(st)
	if us == nil {
		t.Fatal("usage store missing")
	}
	events, err := us.ListUsageEventsByRun("default", res.RunID)
	if err != nil || len(events) == 0 {
		t.Fatalf("run events = %d, %v", len(events), err)
	}
	found := events[0]
	for _, e := range events {
		if e.EventType == "llm.call" {
			found = e
			break
		}
	}
	if found.SessionID != sess.ID || found.Channel != "http" || found.Model == "" || found.BucketHour == "" {
		t.Fatalf("attribution = %+v", found)
	}
	if !strings.HasSuffix(found.BucketHour, ":00:00Z") {
		t.Fatalf("bucket_hour = %q", found.BucketHour)
	}
}

func TestExecutePublishesRunCompleted(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	bus := eventbus.New(eventbus.Config{Workers: 1, Queue: 10, Retries: 0, DedupWindow: time.Minute})
	var got atomic.Int32
	bus.Subscribe("run.completed", func(context.Context, eventbus.Event) error {
		got.Add(1)
		return nil
	})
	bus.Start(context.Background())
	svc := New(st, rt).WithEvents(bus)
	if _, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Message: "event",
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := bus.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if got.Load() != 1 {
		t.Fatalf("run.completed handler calls = %d", got.Load())
	}
}

func TestExecuteEnforcesUsageCap(t *testing.T) {
	st, a, sess := testStore(t)
	caps := store.UsageCaps(st)
	if caps == nil {
		t.Fatal("cap store missing")
	}
	if _, err := st.PutUsageCapPolicy(store.UsageCapPolicy{
		TenantID: "default", Window: "day", MaxTokens: 1, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Usage(st).InsertUsageEvent(store.UsageEvent{
		TenantID: "default", EventType: "llm.call", AgentID: a.ID, TotalTokens: 10,
		InputTokens: 10, EventTime: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	svc := New(st, rt)
	res, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Message: "blocked",
	})
	if err == nil || !strings.Contains(err.Error(), "usage cap") {
		t.Fatalf("err = %v", err)
	}
	if res == nil || res.RunID == "" {
		t.Fatalf("result = %+v", res)
	}
	got, gerr := store.Runs(st).GetRun("default", res.RunID)
	if gerr != nil || got.Status != store.RunFailed || !strings.Contains(got.Error, "usage cap") {
		t.Fatalf("run = %+v, %v", got, gerr)
	}
	events := caps.ListUsageCapEvents("default", 10)
	found := false
	for _, ev := range events {
		if ev.Decision == "deny" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no deny event: %+v", events)
	}
}

func TestExecuteReleasesReservationOnFailure(t *testing.T) {
	st, a, sess := testStore(t)
	caps := store.UsageCaps(st)
	if _, err := st.PutUsageCapPolicy(store.UsageCapPolicy{
		TenantID: "default", Window: "day", MaxTokens: 1000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, failProvider{err: errors.New("upstream down")})
	svc := New(st, rt)
	if _, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Message: "fail",
	}); err == nil {
		t.Fatal("expected failure")
	}
	events := caps.ListUsageCapEvents("default", 10)
	sawReleased := false
	for _, ev := range events {
		if ev.Decision == "released" {
			sawReleased = true
		}
	}
	if !sawReleased {
		t.Fatalf("events = %+v", events)
	}
}

func TestEstimateCostMicros(t *testing.T) {
	st, _, _ := testStore(t)
	if _, err := st.PutPricingOverride(store.PricingOverride{
		TenantID: "default", ProviderType: "openai", ModelID: "m", InputPrice: "2", OutputPrice: "3", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	got := store.UsageCaps(st).EstimateCostMicros("default", "m", 1000, 500)
	if got != 3500 {
		t.Fatalf("cost = %d, want 3500", got)
	}
}

func TestExecuteRecordsFailure(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, failProvider{err: errors.New("upstream down")})
	svc := New(st, rt)
	res, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Message: "hi",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if res == nil || res.RunID == "" {
		t.Fatalf("result = %+v", res)
	}
	got, gerr := store.Runs(st).GetRun("default", res.RunID)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if got.Status != store.RunFailed || got.Error == "" {
		t.Fatalf("run = %+v", got)
	}
}
