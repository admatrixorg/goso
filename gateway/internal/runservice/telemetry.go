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

// persistTelemetry writes the trace, spans and run timeline for one run. It is
// best-effort: a telemetry failure is logged and never changes the turn result.
func (s *Service) persistTelemetry(run store.Run, chat *agent.ChatResult, started, finished time.Time, runErr error) {
	ts := store.Telemetry(s.Store)
	if ts == nil {
		return
	}
	traceID := ""
	var spans []observe.Span
	if chat != nil {
		spans = chat.Spans
	}
	for _, sp := range spans {
		if strings.TrimSpace(sp.TraceID) != "" {
			traceID = sp.TraceID
			break
		}
	}
	if traceID == "" {
		traceID = "tr_" + run.ID
	}
	status := run.Status
	errText := run.Error
	if status == "" {
		status = store.RunCompleted
	}
	if runErr != nil && errText == "" {
		errText = runErr.Error()
	}
	llmCalls, toolCalls := 0, 0
	for _, sp := range spans {
		switch {
		case strings.Contains(strings.ToLower(sp.Kind), "llm"):
			llmCalls++
		case strings.Contains(strings.ToLower(sp.Kind), "tool"):
			toolCalls++
		}
	}
	if chat != nil && len(chat.Trace) > 0 && toolCalls == 0 {
		toolCalls = len(chat.Trace)
	}
	trace := store.TraceRow{
		ID: traceID, TenantID: run.TenantID, AgentID: run.AgentID, SessionKey: run.SessionKey,
		RunID: run.ID, StartTime: storeStamp(started), EndTime: storeStamp(finished),
		DurationMS: int(finished.Sub(started).Milliseconds()), Name: "chat", Channel: run.Channel,
		InputPreview: run.InputPreview, OutputPreview: run.OutputPreview,
		TotalInputTokens: run.InputTokens, TotalOutputTokens: run.OutputTokens,
		SpanCount: len(spans), LLMCallCount: llmCalls, ToolCallCount: toolCalls,
		Status: status, Error: errText, CreatedAt: storeStamp(started),
	}
	if err := ts.InsertTrace(trace); err != nil {
		log.Printf("goso runservice: trace %s: %v", run.ID, err)
	}
	for _, sp := range spans {
		start := sp.Start
		if start.IsZero() {
			start = started
		}
		end := sp.End
		if end.IsZero() {
			end = finished
		}
		row := store.SpanRow{
			ID: sp.SpanID, TenantID: run.TenantID, TraceID: traceID, ParentSpanID: sp.ParentID,
			AgentID: run.AgentID, SpanType: sp.Kind, Name: sp.Name,
			StartTime: storeStamp(start), EndTime: storeStamp(end),
			DurationMS: int(sp.LatencyMS), Status: sp.Status, Error: sp.Error,
			InputTokens: sp.InputTokens, OutputTokens: sp.OutputTokens,
		}
		if strings.Contains(strings.ToLower(sp.Kind), "tool") {
			row.ToolName = firstAttr(sp.Attributes, "tool", "name")
			if row.ToolName == "" {
				row.ToolName = sp.Name
			}
		}
		if err := ts.InsertSpan(row); err != nil {
			log.Printf("goso runservice: span %s: %v", sp.SpanID, err)
		}
	}
	seq := 0
	detailOf := func(payload any) string {
		if payload == nil {
			return ""
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return ""
		}
		return string(b)
	}
	// addTimeline writes one row in the GoClaw shape: item_type is the
	// discriminator the parity harness counts, and the session/agent/channel
	// columns ride along so a timeline row can be read without a join (T04).
	addTimeline := func(row store.TimelineRow) {
		row.TenantID = run.TenantID
		row.RunID = run.ID
		row.Seq = seq
		row.SessionKey = run.SessionKey
		row.AgentID = run.AgentID
		row.Channel = run.Channel
		if row.ItemType == "" {
			row.ItemType = row.Kind
		}
		if row.TraceID == "" {
			row.TraceID = traceID
		}
		if row.CreatedAt == "" {
			row.CreatedAt = storeStamp(time.Now())
		}
		if err := ts.InsertRunTimeline(row); err != nil {
			log.Printf("goso runservice: timeline %s/%d: %v", run.ID, seq, err)
		}
		seq++
	}
	addTimeline(store.TimelineRow{
		Kind: "run.status", ItemType: "run.status", Status: store.RunRunning, Title: "run.status",
		Detail: detailOf(map[string]any{"status": store.RunRunning}),
	})
	if chat != nil {
		for _, tr := range chat.Trace {
			addTimeline(store.TimelineRow{
				Kind: "tool.call", ItemType: "tool.call", ToolName: tr.Tool, Status: "called",
				Title: tr.Tool, Preview: tr.Connector,
				Detail: detailOf(map[string]any{"name": tr.Tool, "connector": tr.Connector}),
			})
			addTimeline(store.TimelineRow{
				Kind: "tool.result", ItemType: "tool.result", ToolName: tr.Tool, Status: tr.Status,
				Title: tr.Tool, Preview: tr.Error,
				Detail: detailOf(map[string]any{
					"name": tr.Tool, "status": tr.Status, "latency_ms": tr.LatencyMS, "error": tr.Error,
				}),
			})
		}
	}
	final := map[string]any{"status": status, "duration_ms": run.DurationMS}
	if errText != "" {
		final["error"] = errText
	}
	addTimeline(store.TimelineRow{
		Kind: "run.status", ItemType: "run.status", Status: status, Title: "run.status",
		Preview: errText, Detail: detailOf(final),
	})
}

func storeStamp(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func firstAttr(attrs map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(attrs[k]); v != "" {
			return v
		}
	}
	return ""
}
