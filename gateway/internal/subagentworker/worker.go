// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package subagentworker runs queued delegation tasks. A delegating agent
// writes a subagent_tasks row; one worker claims it, runs the child agent
// through RunService on the subagent lane and stores the reply (SPEC 190 T03).
package subagentworker

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/team"
)

// Config tunes the queue worker.
type Config struct {
	Interval time.Duration
	Timeout  time.Duration
	MaxDepth int
	Batch    int
}

// DefaultConfig polls every two seconds, runs one delegation for at most five
// minutes, and refuses depth 2 and above (same cap as the sync delegate).
func DefaultConfig() Config {
	return Config{Interval: 2 * time.Second, Timeout: 5 * time.Minute, MaxDepth: 2, Batch: 5}
}

// Runner is the execution seam: RunService in production, a fake in tests.
type Runner interface {
	Execute(ctx context.Context, req runservice.RunRequest) (*runservice.RunResult, error)
}

// Worker owns the claim loop.
type Worker struct {
	Store  store.StoreIface
	Runner Runner
	Cfg    Config
}

// New builds a worker. Nil store or runner makes it a no-op.
func New(st store.StoreIface, r Runner, cfg Config) *Worker {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultConfig().Interval
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultConfig().Timeout
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = DefaultConfig().MaxDepth
	}
	if cfg.Batch <= 0 {
		cfg.Batch = DefaultConfig().Batch
	}
	return &Worker{Store: st, Runner: r, Cfg: cfg}
}

// Start polls until ctx ends.
func (w *Worker) Start(ctx context.Context) {
	if w == nil || w.Store == nil || w.Runner == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(w.Cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := w.ProcessOnce(ctx); err != nil {
				log.Printf("goso subagent: process: %v", err)
			} else if n > 0 {
				log.Printf("goso subagent: ran %d task(s)", n)
			}
		}
	}
}

// ProcessOnce claims up to Batch tasks and runs them.
func (w *Worker) ProcessOnce(ctx context.Context) (int, error) {
	tasks := store.SubagentTasks(w.Store)
	if tasks == nil {
		return 0, nil
	}
	done := 0
	for i := 0; i < w.Cfg.Batch; i++ {
		task, err := tasks.ClaimSubagentTask("")
		if err != nil {
			return done, err
		}
		if task == nil {
			break
		}
		w.run(ctx, tasks, task)
		done++
	}
	return done, nil
}

func (w *Worker) run(ctx context.Context, tasks store.SubagentTaskStore, task *store.SubagentTask) {
	if task.Depth >= w.Cfg.MaxDepth {
		_ = tasks.FailSubagentTask(task.ID, "delegation depth exceeded")
		return
	}
	ag, err := w.Store.GetAgent(task.ChildAgentID)
	if err != nil || ag == nil {
		_ = tasks.FailSubagentTask(task.ID, "child agent not found")
		return
	}
	sess, err := w.Store.CreateSession(store.Session{
		AgentID: ag.ID, TenantID: task.TenantID, Label: "subagent:" + task.ID,
	})
	if err != nil {
		_ = tasks.FailSubagentTask(task.ID, "create session: "+err.Error())
		return
	}
	_ = tasks.SetSubagentTaskSession(task.ID, sess.ID)
	cctx, cancel := context.WithTimeout(ctx, w.Cfg.Timeout)
	defer cancel()
	cctx = team.WithDepth(cctx, task.Depth+1)
	res, err := w.Runner.Execute(cctx, runservice.RunRequest{
		TenantID: task.TenantID, AgentID: ag.ID, SessionID: sess.ID,
		SessionKey: "subagent:" + task.ID, Channel: "subagent", Message: task.Prompt,
	})
	if err != nil {
		_ = tasks.FailSubagentTask(task.ID, err.Error())
		return
	}
	reply := ""
	if res != nil && res.Chat != nil {
		reply = res.Chat.Reply
	}
	_ = tasks.CompleteSubagentTask(task.ID, truncate(reply, 4000))
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.ToValidUTF8(s[:max], "") + "…"
}
