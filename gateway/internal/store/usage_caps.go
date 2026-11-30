// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// usageCapMu serialises check+reserve in one process. Two replicas still need
// the DB lease in T9.1; this closes the local overspend race.
var usageCapMu sync.Mutex

// UsageCapDecision is the answer to one pre-provider cap check.
type UsageCapDecision struct {
	Allowed             bool   `json:"allowed"`
	PolicyID            string `json:"policy_id,omitempty"`
	ReservationID       string `json:"reservation_id,omitempty"`
	Reason              string `json:"reason,omitempty"`
	EstimatedTokens     int    `json:"estimated_tokens"`
	EstimatedCostMicros int64  `json:"estimated_cost_micros"`
	UsedTokens          int64  `json:"used_tokens"`
	UsedCostMicros      int64  `json:"used_cost_micros"`
	RemainingTokens     int64  `json:"remaining_tokens"`
	RemainingCostMicros int64  `json:"remaining_cost_micros"`
}

// UsageCapEvent is one reserve/reconcile audit row.
type UsageCapEvent struct {
	ID                  string `json:"id"`
	TenantID            string `json:"-"`
	PolicyID            string `json:"policy_id,omitempty"`
	Decision            string `json:"decision"`
	Reason              string `json:"reason,omitempty"`
	EstimatedTokens     int    `json:"estimated_tokens"`
	EstimatedCostMicros int64  `json:"estimated_cost_micros"`
	ActualTokens        int    `json:"actual_tokens"`
	ActualCostMicros    int64  `json:"actual_cost_micros"`
	CreatedAt           string `json:"created_at"`
}

// UsageCapStore is the pre-provider reservation capability.
type UsageCapStore interface {
	CheckAndReserveUsage(ctx context.Context, tenant, agentID, provider, model string, estimatedTokens int, estimatedCostMicros int64, now time.Time) (*UsageCapDecision, error)
	ReconcileUsageReservation(ctx context.Context, tenant, reservationID string, actualTokens int, actualCostMicros int64, failed bool) error
	EstimateCostMicros(tenant, model string, inputTokens, outputTokens int) int64
	UsageCapUtilization(tenant string, now time.Time) []map[string]any
	ListUsageCapEvents(tenant string, limit int) []*UsageCapEvent
}

// UsageCaps returns the cap capability of st, or nil.
func UsageCaps(st StoreIface) UsageCapStore {
	if x, ok := st.(UsageCapStore); ok {
		return x
	}
	return nil
}

func capPeriodStart(window string, now time.Time) time.Time {
	now = now.UTC()
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "month", "monthly":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}
}

func policyMatches(p *UsageCapPolicy, agentID, provider, model string) bool {
	if p == nil || !p.Enabled {
		return false
	}
	if p.AgentID != "" && p.AgentID != agentID {
		return false
	}
	if p.ProviderType != "" && !strings.EqualFold(p.ProviderType, provider) {
		return false
	}
	if p.ProviderID != "" && !strings.EqualFold(p.ProviderID, provider) {
		return false
	}
	if p.ModelID != "" && !strings.EqualFold(p.ModelID, model) {
		return false
	}
	return true
}

// CheckAndReserveUsage checks every matching policy and reserves the estimate
// on the first one that has room. No policy means allowed with no reservation.
func (s *SQLiteStore) CheckAndReserveUsage(ctx context.Context, tenant, agentID, provider, model string, estimatedTokens int, estimatedCostMicros int64, now time.Time) (*UsageCapDecision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	usageCapMu.Lock()
	defer usageCapMu.Unlock()
	tenant = NormalizeTenant(tenant)
	policies := s.ListUsageCapPolicies(tenant)
	if len(policies) == 0 {
		return &UsageCapDecision{Allowed: true, EstimatedTokens: estimatedTokens, EstimatedCostMicros: estimatedCostMicros}, nil
	}
	for _, p := range policies {
		if !policyMatches(p, agentID, provider, model) {
			continue
		}
		start := formatTime(capPeriodStart(p.Window, now))
		usedTokens, usedCost := s.capUsed(tenant, agentID, provider, model, p, start)
		dec := &UsageCapDecision{
			PolicyID: p.ID, EstimatedTokens: estimatedTokens, EstimatedCostMicros: estimatedCostMicros,
			UsedTokens: usedTokens, UsedCostMicros: usedCost,
		}
		if p.MaxTokens > 0 {
			dec.RemainingTokens = p.MaxTokens - usedTokens
			if dec.RemainingTokens <= 0 || int64(estimatedTokens) > dec.RemainingTokens {
				dec.Allowed = false
				dec.Reason = fmt.Sprintf("token cap exceeded: used %d + estimated %d > limit %d", usedTokens, estimatedTokens, p.MaxTokens)
				s.insertCapEvent(tenant, p.ID, "deny", dec)
				return dec, nil
			}
		}
		if p.MaxCostMicros > 0 {
			dec.RemainingCostMicros = p.MaxCostMicros - usedCost
			if dec.RemainingCostMicros <= 0 || estimatedCostMicros > dec.RemainingCostMicros {
				dec.Allowed = false
				dec.Reason = fmt.Sprintf("cost cap exceeded: used %d + estimated %d > limit %d micros", usedCost, estimatedCostMicros, p.MaxCostMicros)
				s.insertCapEvent(tenant, p.ID, "deny", dec)
				return dec, nil
			}
		}
		ev := UsageCapEvent{
			ID: "uce_" + newID(), TenantID: tenant, PolicyID: p.ID, Decision: "reserve",
			EstimatedTokens: estimatedTokens, EstimatedCostMicros: estimatedCostMicros,
			CreatedAt: formatTime(now),
		}
		if _, err := s.db.Exec(`INSERT INTO usage_cap_events(id, tenant_id, policy_id, decision, reason, estimated_tokens, estimated_cost_micros, actual_tokens, actual_cost_micros, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.ID, ev.TenantID, ev.PolicyID, ev.Decision, ev.Reason, ev.EstimatedTokens, ev.EstimatedCostMicros, 0, 0, ev.CreatedAt); err != nil {
			return nil, err
		}
		dec.Allowed = true
		dec.ReservationID = ev.ID
		return dec, nil
	}
	return &UsageCapDecision{Allowed: true, EstimatedTokens: estimatedTokens, EstimatedCostMicros: estimatedCostMicros}, nil
}

func (s *SQLiteStore) capUsed(tenant, agentID, provider, model string, p *UsageCapPolicy, start string) (int64, int64) {
	q := `SELECT COALESCE(SUM(total_tokens),0), COALESCE(SUM(cost_usd),0) FROM usage_events WHERE tenant_id=? AND event_time>=?`
	args := []any{tenant, start}
	if p.AgentID != "" {
		q += ` AND agent_id=?`
		args = append(args, agentID)
	}
	if p.ProviderType != "" || p.ProviderID != "" {
		q += ` AND provider=?`
		args = append(args, provider)
	}
	if p.ModelID != "" {
		q += ` AND model=?`
		args = append(args, model)
	}
	var tokens int64
	var cost float64
	_ = s.db.QueryRow(q, args...).Scan(&tokens, &cost)
	var reservedTokens, reservedCost int64
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(estimated_tokens),0), COALESCE(SUM(estimated_cost_micros),0)
		FROM usage_cap_events WHERE tenant_id=? AND policy_id=? AND decision='reserve' AND created_at>=?`,
		tenant, p.ID, start).Scan(&reservedTokens, &reservedCost)
	return tokens + reservedTokens, int64(cost*1e6) + reservedCost
}

func (s *SQLiteStore) insertCapEvent(tenant, policyID, decision string, dec *UsageCapDecision) {
	ev := UsageCapEvent{
		ID: "uce_" + newID(), TenantID: tenant, PolicyID: policyID, Decision: decision,
		Reason: dec.Reason, EstimatedTokens: dec.EstimatedTokens, EstimatedCostMicros: dec.EstimatedCostMicros,
		CreatedAt: formatTime(time.Now()),
	}
	_, _ = s.db.Exec(`INSERT INTO usage_cap_events(id, tenant_id, policy_id, decision, reason, estimated_tokens, estimated_cost_micros, actual_tokens, actual_cost_micros, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.ID, ev.TenantID, ev.PolicyID, ev.Decision, ev.Reason, ev.EstimatedTokens, ev.EstimatedCostMicros, 0, 0, ev.CreatedAt)
}

// ReconcileUsageReservation closes a reservation with the actual outcome. A
// failed run releases the reservation without adding spend.
func (s *SQLiteStore) ReconcileUsageReservation(ctx context.Context, tenant, reservationID string, actualTokens int, actualCostMicros int64, failed bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	decision := "reconciled"
	if failed {
		decision = "released"
	}
	res, err := s.db.Exec(`UPDATE usage_cap_events SET decision=?, actual_tokens=?, actual_cost_micros=? WHERE id=? AND tenant_id=? AND decision='reserve'`,
		decision, actualTokens, actualCostMicros, reservationID, NormalizeTenant(tenant))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// EstimateCostMicros converts tokens to micro-USD using a tenant pricing
// override. Prices are USD per 1M tokens, so micros = tokens * price.
func (s *SQLiteStore) EstimateCostMicros(tenant, model string, inputTokens, outputTokens int) int64 {
	model = strings.TrimSpace(model)
	if model == "" {
		return 0
	}
	var inPrice, outPrice float64
	for _, p := range s.ListPricingOverrides(NormalizeTenant(tenant)) {
		if p == nil || !p.Enabled || !strings.EqualFold(p.ModelID, model) {
			continue
		}
		inPrice = parsePrice(p.InputPrice)
		outPrice = parsePrice(p.OutputPrice)
		break
	}
	return int64(float64(inputTokens)*inPrice + float64(outputTokens)*outPrice)
}

func parsePrice(v string) float64 {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "$"))
	v = strings.TrimSuffix(v, "/1M")
	v = strings.TrimSuffix(v, "/1m")
	f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return f
}

// ListUsageCapEvents returns the reserve/deny/reconcile audit trail.
func (s *SQLiteStore) ListUsageCapEvents(tenant string, limit int) []*UsageCapEvent {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, tenant_id, policy_id, decision, reason, estimated_tokens, estimated_cost_micros, actual_tokens, actual_cost_micros, created_at
		FROM usage_cap_events WHERE tenant_id=? ORDER BY created_at DESC LIMIT ?`, NormalizeTenant(tenant), limit)
	if err != nil {
		return []*UsageCapEvent{}
	}
	defer rows.Close()
	out := make([]*UsageCapEvent, 0)
	for rows.Next() {
		var e UsageCapEvent
		if err := rows.Scan(&e.ID, &e.TenantID, &e.PolicyID, &e.Decision, &e.Reason, &e.EstimatedTokens,
			&e.EstimatedCostMicros, &e.ActualTokens, &e.ActualCostMicros, &e.CreatedAt); err != nil {
			continue
		}
		out = append(out, &e)
	}
	return out
}
