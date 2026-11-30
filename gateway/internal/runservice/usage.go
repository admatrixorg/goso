// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package runservice

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/observe"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// recordUsage writes one usage event per LLM span (or one aggregate event when
// the runtime produced no spans) plus one per tool call. Every event carries
// tenant/run/session/channel/model so usage can be queried by run.
func (s *Service) recordUsage(run store.Run, chat *agent.ChatResult, started, finished time.Time) {
	us := store.Usage(s.Store)
	if us == nil {
		return
	}
	bucket := started.UTC().Truncate(time.Hour).Format(time.RFC3339)
	base := store.UsageEvent{
		TenantID: run.TenantID, EventTime: storeStamp(started), BucketHour: bucket,
		EventType: "llm.call", ResourceType: "llm", ResourceName: run.Model,
		ResourceID: run.ID, Source: "runservice", AgentID: run.AgentID, RunID: run.ID,
		SessionID: run.SessionID, SessionKey: run.SessionKey, Channel: run.Channel,
		Provider: run.Provider, Model: run.Model, Status: usageStatus(run.Status),
		DurationMS: run.DurationMS, CallCount: 1, CreatedAt: storeStamp(finished),
		Metadata: usageMeta(run),
	}
	var spans []observe.Span
	if chat != nil {
		spans = chat.Spans
	}
	wrote := 0
	for _, sp := range spans {
		if !strings.Contains(strings.ToLower(sp.Kind), "llm") {
			continue
		}
		ev := base
		ev.ID = "ue_" + run.ID + "_" + sp.SpanID
		ev.ResourceID = sp.SpanID
		ev.TraceID = sp.TraceID
		ev.SpanID = sp.SpanID
		ev.Provider = firstAttr(sp.Attributes, "provider")
		ev.Model = firstNonEmptyStr(firstAttr(sp.Attributes, "model"), run.Model)
		ev.InputTokens = sp.InputTokens
		ev.OutputTokens = sp.OutputTokens
		ev.TotalTokens = sp.InputTokens + sp.OutputTokens
		ev.DurationMS = int(sp.LatencyMS)
		ev.Status = usageStatus(firstNonEmptyStr(sp.Status, run.Status))
		if err := us.InsertUsageEvent(ev); err != nil {
			log.Printf("goso runservice: usage event %s: %v", ev.ID, err)
			continue
		}
		wrote++
	}
	if wrote == 0 {
		ev := base
		if chat != nil {
			ev.InputTokens = chat.Usage.PromptTokens
			ev.OutputTokens = chat.Usage.CompletionTokens
			ev.TotalTokens = chat.Usage.PromptTokens + chat.Usage.CompletionTokens
			ev.Model = firstNonEmptyStr(chat.Model, run.Model)
			ev.Provider = firstNonEmptyStr(chat.Provider, run.Provider)
		}
		if err := us.InsertUsageEvent(ev); err != nil {
			log.Printf("goso runservice: usage event %s: %v", run.ID, err)
		}
	}
	if chat == nil {
		return
	}
	for _, tr := range chat.Trace {
		if strings.TrimSpace(tr.Tool) == "" {
			continue
		}
		ev := base
		ev.ID = "ue_" + run.ID + "_tool_" + sanitizeID(tr.Tool)
		ev.EventType = "tool.call"
		ev.ResourceType = "tool"
		ev.ResourceName = tr.Tool
		ev.ResourceID = tr.Tool
		ev.DurationMS = int(tr.LatencyMS)
		ev.Status = usageStatus(tr.Status)
		ev.InputTokens, ev.OutputTokens, ev.TotalTokens = 0, 0, 0
		ev.ErrorCount = 0
		if tr.Error != "" || strings.EqualFold(tr.Status, "error") {
			ev.ErrorCount = 1
		}
		if err := us.InsertUsageEvent(ev); err != nil {
			log.Printf("goso runservice: usage tool event %s: %v", ev.ID, err)
		}
	}
}

func usageStatus(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "completed", "ok", "success", "running":
		return "ok"
	default:
		return s
	}
}

func usageMeta(run store.Run) string {
	b, _ := json.Marshal(map[string]any{
		"run_id": run.ID, "session_id": run.SessionID, "channel": run.Channel,
	})
	return string(b)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}
