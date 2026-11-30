// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package runservice is the one execution seam for a unit of work. Every
// entrypoint (WebSocket, HTTP chat, OpenAI facade, channel, cron, heartbeat)
// calls Execute with a RunRequest, so the run registry is written once and
// the runtime is never bypassed.
package runservice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/billing"
	"github.com/mqglobal/goso/gateway/internal/eventbus"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/pipeline"
	"github.com/mqglobal/goso/gateway/internal/scheduler"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// RunRequest is the input shared by every entrypoint.
type RunRequest struct {
	TenantID   string
	AgentID    string
	SessionID  string
	SessionKey string
	Channel    string
	Message    string
	PromptMode string
	Summarize  bool
	Turn       agent.ChatTurn
	OnDelta    llm.StreamHandler
	OnTool     func(pipeline.ToolEvent)
}

// RunResult is the runtime result plus the registry id.
type RunResult struct {
	RunID string
	Chat  *agent.ChatResult
}

// Service ties an agent runtime to the run registry. Store and Runtime are
// required; a store without RunStore still executes, it just cannot persist.
type Service struct {
	Store     store.StoreIface
	Runtime   *agent.Runtime
	Scheduler *scheduler.Scheduler
	Events    *eventbus.Bus
}

// New returns a service for one gateway process.
func New(st store.StoreIface, rt *agent.Runtime) *Service {
	return &Service{Store: st, Runtime: rt}
}

var (
	defaultMu  sync.RWMutex
	defaultSvc *Service
)

// SetDefault publishes the process-wide service used by legacy handlers that
// do not take a service parameter yet. Tests can clear it with SetDefault(nil).
func SetDefault(s *Service) {
	defaultMu.Lock()
	defaultSvc = s
	defaultMu.Unlock()
}

// Default returns the process-wide service, or nil.
func Default() *Service {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultSvc
}

// NewID returns a run id that is unique enough for a single gateway process
// and readable in logs/traces.
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return "run-" + time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

// Execute creates a run id and executes it.
func (s *Service) Execute(ctx context.Context, req RunRequest) (*RunResult, error) {
	return s.ExecuteWithID(ctx, NewID(), req)
}

// WithScheduler attaches a lane scheduler. Execution then waits for a lane
// slot (or fails with ErrQueueFull) before touching the runtime.
func (s *Service) WithScheduler(sc *scheduler.Scheduler) *Service {
	if s != nil {
		s.Scheduler = sc
	}
	return s
}

// WithEvents publishes run lifecycle events on b.
func (s *Service) WithEvents(b *eventbus.Bus) *Service {
	if s != nil {
		s.Events = b
	}
	return s
}

// LaneForChannel maps an entrypoint channel to a scheduler lane.
func LaneForChannel(channel string) string {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "cron", "heartbeat":
		return scheduler.LaneCron
	case "subagent":
		return scheduler.LaneSubagent
	case "team":
		return scheduler.LaneTeam
	default:
		return scheduler.LaneMain
	}
}

// ExecuteWithID executes a run with an id already reserved by a queue. The
// caller must not reuse an id; the registry treats it as the identity.
func (s *Service) ExecuteWithID(ctx context.Context, runID string, req RunRequest) (*RunResult, error) {
	if s == nil || s.Runtime == nil {
		return nil, errors.New("runservice: runtime is not configured")
	}
	if s.Scheduler != nil {
		var res *RunResult
		var runErr error
		err := s.Scheduler.Do(ctx, LaneForChannel(req.Channel), runID, func(ctx context.Context) error {
			res, runErr = s.execute(ctx, runID, req)
			return runErr
		})
		if err != nil && res == nil {
			return nil, err
		}
		return res, runErr
	}
	return s.execute(ctx, runID, req)
}

func (s *Service) execute(ctx context.Context, runID string, req RunRequest) (*RunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(runID) == "" {
		runID = NewID()
	}
	var session *store.Session
	if s.Store != nil {
		session, _ = s.Store.GetSession(req.SessionID)
	}
	record := store.Run{
		ID: runID, TenantID: req.TenantID, AgentID: req.AgentID,
		SessionID: req.SessionID, SessionKey: req.SessionKey, Channel: req.Channel,
		Status: store.RunRunning, InputPreview: preview(req.Message), CreatedAt: stamp(time.Now()),
	}
	if record.TenantID == "" && session != nil {
		record.TenantID = session.TenantID
	}
	if record.AgentID == "" && session != nil {
		record.AgentID = session.AgentID
	}
	record.TenantID = store.NormalizeTenant(record.TenantID)
	record.StartedAt = stamp(time.Now())
	if rs := store.Runs(s.Store); rs != nil {
		if err := rs.InsertRun(record); err != nil {
			log.Printf("goso runservice: insert %s: %v", runID, err)
		}
	}

	if req.OnTool != nil {
		ctx = pipeline.WithToolEventSink(ctx, req.OnTool)
	}
	started := time.Now()
	caps := store.UsageCaps(s.Store)
	reservation := ""
	if caps != nil {
		ag, _ := s.Store.GetAgent(record.AgentID)
		providerName, modelName := "", ""
		if ag != nil {
			providerName, modelName = ag.LLMProvider, ag.Model
		}
		estTokens := billing.EstimateTokens(req.Message)
		estCost := caps.EstimateCostMicros(record.TenantID, modelName, estTokens, 0)
		dec, cerr := caps.CheckAndReserveUsage(ctx, record.TenantID, record.AgentID, providerName, modelName, estTokens, estCost, time.Now().UTC())
		if cerr != nil {
			log.Printf("goso runservice: cap check %s: %v", runID, cerr)
		} else if !dec.Allowed {
			record.Status = store.RunFailed
			record.Error = "usage cap: " + dec.Reason
			record.CompletedAt = stamp(time.Now())
			if rs := store.Runs(s.Store); rs != nil {
				_ = rs.UpdateRun(record)
			}
			s.persistTelemetry(record, nil, started, time.Now(), errors.New(record.Error))
			s.publishRun(record)
			return &RunResult{RunID: runID}, errors.New(record.Error)
		} else {
			reservation = dec.ReservationID
		}
	}
	chat, err := s.Runtime.ChatWithTurn(ctx, req.SessionID, req.Message, req.PromptMode, req.Summarize, req.Turn, req.OnDelta)
	finished := time.Now()
	record.CompletedAt = stamp(finished)
	record.DurationMS = int(finished.Sub(started).Milliseconds())
	if chat != nil {
		record.OutputPreview = preview(chat.Reply)
		record.Model = chat.Model
		record.Provider = chat.Provider
		record.InputTokens = chat.Usage.PromptTokens
		record.OutputTokens = chat.Usage.CompletionTokens
	}
	switch {
	case err == nil:
		record.Status = store.RunCompleted
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		record.Status = store.RunCancelled
		record.Error = "cancelled"
	default:
		record.Status = store.RunFailed
		record.Error = preview(err.Error())
	}
	if rs := store.Runs(s.Store); rs != nil {
		if uerr := rs.UpdateRun(record); uerr != nil {
			log.Printf("goso runservice: update %s: %v", runID, uerr)
		}
	}
	s.persistTelemetry(record, chat, started, finished, err)
	s.recordUsage(record, chat, started, finished)
	s.publishRun(record)
	if caps != nil && reservation != "" {
		actualTokens, actualCost := 0, int64(0)
		if chat != nil {
			actualTokens = chat.Usage.PromptTokens + chat.Usage.CompletionTokens
			actualCost = caps.EstimateCostMicros(record.TenantID, record.Model, chat.Usage.PromptTokens, chat.Usage.CompletionTokens)
		}
		if rerr := caps.ReconcileUsageReservation(ctx, record.TenantID, reservation, actualTokens, actualCost, err != nil); rerr != nil {
			log.Printf("goso runservice: reconcile reservation %s: %v", reservation, rerr)
		}
	}
	return &RunResult{RunID: runID, Chat: chat}, err
}

// publishRun puts the final run row on the bus. A closed/full bus must not
// change the chat outcome, so failures are only logged.
func (s *Service) publishRun(run store.Run) {
	if s == nil || s.Events == nil {
		return
	}
	topic := "run.failed"
	switch run.Status {
	case store.RunCompleted:
		topic = "run.completed"
	case store.RunCancelled:
		topic = "run.cancelled"
	}
	payload, _ := json.Marshal(run)
	if err := s.Events.Publish(context.Background(), eventbus.Event{Topic: topic, Payload: payload}); err != nil {
		log.Printf("goso runservice: publish %s %s: %v", topic, run.ID, err)
	}
}

func preview(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 280 {
		return s
	}
	return s[:280]
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
