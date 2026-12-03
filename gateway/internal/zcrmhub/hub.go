// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package zcrmhub is the fan-out in front of ZaloCRM.
//
// ZaloCRM has one outbound event URL and one org bridge secret: whoever holds
// that URL is the only brain that can answer. The hub changes that shape without
// touching ZaloCRM:
//
//	ZaloCRM --signed(org key)--> hub --signed(sub key)--> brain A  (answers)
//	                                    \--> brain B            (observes)
//	brain A --signed(sub key)--> hub --signed(org key)--> ZaloCRM /reply
//
// One subscriber is the responder for a conversation; the others receive the
// same message as "message.observed", which every GoClaw/goso bridge already
// ignores. Brains keep speaking the contract they already implement: they sign
// with their own key and point crm_base_url at the hub.
package zcrmhub

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// ContentType is the wire type both ZaloCRM and the bridges already speak.
	ContentType = "application/vnd.goclaw-bridge+json"
	// VersionHeader carries the bridge contract version.
	VersionHeader = "x-goclaw-version"
	// Version is the contract this hub speaks (same as the deployed ZaloCRM).
	Version = "2"

	headerSignature = "X-Goclaw-Signature"
	headerTimestamp = "X-Goclaw-Timestamp"
	headerNonce     = "X-Goclaw-Nonce"

	// EventReceived wakes the responder; EventObserved is the same message for
	// every other subscriber, which the bridges acknowledge without answering.
	EventReceived = "message.received"
	EventObserved = "message.observed"

	// PathEvents is where ZaloCRM posts (GOCLAW_BRIDGE_URL).
	PathEvents = "/zcrm/events"
	// PathReply, PathMedia and PathContext mirror ZaloCRM's internal API so a
	// brain only has to point crm_base_url at the hub.
	PathReply   = "/api/internal/goclaw/reply"
	PathMedia   = "/api/internal/goclaw/media"
	PathContext = "/api/internal/goclaw/context"

	maxBody   = 1 << 20
	window    = 5 * time.Minute
	nonceTTL  = 10 * time.Minute
	seenTTL   = 24 * time.Hour
	callLimit = 5 * time.Second
)

// Subscriber is one brain plugged into the hub.
type Subscriber struct {
	Name string `json:"name"`
	// URL is where the hub posts events, e.g. http://goclaw:18790/zcrm/events
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

// Config is the hub's file (JSON) or the value returned by Load.
type Config struct {
	Listen string `json:"listen"`
	// CRMBaseURL is the real ZaloCRM the hub proxies replies to.
	CRMBaseURL string `json:"crm_base_url"`
	// CRMSecret is the org bridge secret ZaloCRM signs with.
	CRMSecret string `json:"crm_secret"`
	// DefaultResponder answers conversations that no rule names. Empty means the
	// first subscriber; empty with no subscribers is a configuration error.
	DefaultResponder string `json:"default_responder"`
	// Responders maps a ZaloCRM accountId (one Zalo nick) to a subscriber name,
	// so two nicks can be answered by two different brains.
	Responders  map[string]string `json:"responders"`
	Subscribers []Subscriber      `json:"subscribers"`
}

// Validate rejects a config that cannot work.
func (c Config) Validate() error {
	if strings.TrimSpace(c.CRMBaseURL) == "" {
		return fmt.Errorf("crm_base_url is required")
	}
	if _, err := url.Parse(c.CRMBaseURL); err != nil {
		return fmt.Errorf("crm_base_url must be an absolute URL")
	}
	if strings.TrimSpace(c.CRMSecret) == "" {
		return fmt.Errorf("crm_secret is required")
	}
	if len(c.Subscribers) == 0 {
		return fmt.Errorf("at least one subscriber is required")
	}
	names := map[string]bool{}
	for _, s := range c.Subscribers {
		if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.URL) == "" || strings.TrimSpace(s.Secret) == "" {
			return fmt.Errorf("subscriber needs name, url and secret")
		}
		if names[s.Name] {
			return fmt.Errorf("duplicate subscriber %q", s.Name)
		}
		names[s.Name] = true
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("subscriber %q url must be absolute", s.Name)
		}
	}
	if c.DefaultResponder != "" && !names[c.DefaultResponder] {
		return fmt.Errorf("default_responder %q is not a subscriber", c.DefaultResponder)
	}
	for account, name := range c.Responders {
		if !names[name] {
			return fmt.Errorf("responders[%s] names unknown subscriber %q", account, name)
		}
	}
	return nil
}

// Load reads and validates a JSON config file.
func Load(r io.Reader) (Config, error) {
	var c Config
	if err := json.NewDecoder(r).Decode(&c); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Hub is the fan-out server. The zero value is not usable; call New.
type Hub struct {
	cfg    Config
	client *http.Client

	now  func() time.Time
	post func(ctx context.Context, sub Subscriber, body []byte) int

	mu     sync.Mutex
	nonces map[string]time.Time
	seen   map[string]time.Time
	sticky map[string]string
}

// New builds a hub from a validated config.
func New(cfg Config) (*Hub, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	h := &Hub{
		cfg:    cfg,
		client: &http.Client{Timeout: callLimit},
		now:    time.Now,
		nonces: map[string]time.Time{},
		seen:   map[string]time.Time{},
		sticky: map[string]string{},
	}
	h.post = h.postSigned
	return h, nil
}

// Handler mounts every route the hub serves.
func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+PathEvents, h.HandleEvents)
	mux.HandleFunc("POST "+PathReply, h.proxy(PathReply))
	mux.HandleFunc("POST "+PathMedia, h.proxy(PathMedia))
	mux.HandleFunc("POST "+PathContext, h.proxy(PathContext))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "subscribers": len(h.cfg.Subscribers)})
	})
	return mux
}

// envelope is the event ZaloCRM posts.
type envelope struct {
	EventID   string          `json:"eventId"`
	Event     string          `json:"event"`
	Timestamp string          `json:"timestamp,omitempty"`
	Data      json.RawMessage `json:"data"`
}

type eventData struct {
	AccountID      string `json:"accountId"`
	MessageID      string `json:"messageId"`
	ConversationID string `json:"conversationId"`
}

// HandleEvents verifies ZaloCRM's call, picks the responder for the conversation
// and forwards the event to every subscriber.
func (h *Hub) HandleEvents(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "body too large"})
		return
	}
	now := h.now()
	nonce, ok := h.verify(r.Header, body, h.cfg.CRMSecret, now)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid bridge signature"})
		return
	}
	if v := strings.TrimSpace(r.Header.Get(VersionHeader)); v != "" && v != Version {
		writeJSON(w, http.StatusPreconditionFailed, map[string]any{"error": "bridge version incompatible", "expected": Version, "actual": v})
		return
	}
	var ev envelope
	if err := json.Unmarshal(body, &ev); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	var data eventData
	_ = json.Unmarshal(ev.Data, &data)

	if h.duplicate(nonce, data.MessageID, now) {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "duplicate": true})
		return
	}

	responder := h.responder(data)
	failed := 0
	for _, sub := range h.cfg.Subscribers {
		out := body
		if sub.Name != responder {
			out = observed(body, ev)
		}
		status := h.post(r.Context(), sub, out)
		if status < 200 || status >= 300 {
			failed++
			if sub.Name == responder {
				// Only the responder's failure matters: ZaloCRM must retry so the
				// customer still gets an answer. Observers are best effort.
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "responder unreachable", "responder": responder, "status": status})
				return
			}
			log.Printf("zcrmhub: observer %s did not take the event (%d)", sub.Name, status)
		}
	}
	if failed > 0 {
		log.Printf("zcrmhub: %d subscriber(s) failed for message %s", failed, data.MessageID)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "responder": responder, "subscribers": len(h.cfg.Subscribers)})
}

// observed turns the event into the quiet variant for non-responders.
func observed(body []byte, ev envelope) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	m["event"] = EventObserved
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// responder answers conversations that no rule names.
func (h *Hub) responder(d eventData) string {
	if name, ok := h.cfg.Responders[strings.TrimSpace(d.AccountID)]; ok && name != "" {
		return name
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if name, ok := h.sticky[strings.TrimSpace(d.ConversationID)]; ok && name != "" {
		return name
	}
	name := h.cfg.DefaultResponder
	if name == "" {
		name = h.cfg.Subscribers[0].Name
	}
	if conv := strings.TrimSpace(d.ConversationID); conv != "" {
		h.sticky[conv] = name
	}
	return name
}

// duplicate reports whether this call was already handled. ZaloCRM retries a
// delivery it could not confirm, and every attempt carries a fresh nonce and a
// fresh eventId, so the customer message id is the only stable key.
func (h *Hub) duplicate(nonce, messageID string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
	if nonce != "" {
		if exp, ok := h.nonces[nonce]; ok && now.Before(exp) {
			return true
		}
		h.nonces[nonce] = now.Add(nonceTTL)
	}
	if messageID = strings.TrimSpace(messageID); messageID != "" {
		if exp, ok := h.seen[messageID]; ok && now.Before(exp) {
			return true
		}
		h.seen[messageID] = now.Add(seenTTL)
	}
	return false
}

func (h *Hub) pruneLocked(now time.Time) {
	if len(h.nonces) > 4096 {
		for k, exp := range h.nonces {
			if now.After(exp) {
				delete(h.nonces, k)
			}
		}
	}
	if len(h.seen) > 4096 {
		for k, exp := range h.seen {
			if now.After(exp) {
				delete(h.seen, k)
			}
		}
	}
}

// proxy authenticates a brain with its own key and forwards the call to
// ZaloCRM signed with the org key. The body travels unchanged.
func (h *Hub) proxy(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil || len(body) > maxBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "body too large"})
			return
		}
		now := h.now()
		if _, ok := h.verifyAnySubscriber(r.Header, body, now); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid bridge signature"})
			return
		}
		target := strings.TrimRight(h.cfg.CRMBaseURL, "/") + path
		status, respBody, err := h.forward(r.Context(), target, h.cfg.CRMSecret, body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "crm unreachable"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(respBody)
	}
}

// forward sends one signed call to ZaloCRM and returns its answer.
func (h *Hub) forward(ctx context.Context, target, secret string, body []byte) (int, []byte, error) {
	ts, nonce, sig := h.signBody(secret, body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", ContentType)
	req.Header.Set(VersionHeader, Version)
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, nonce)
	req.Header.Set(headerSignature, sig)
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, out, nil
}

// postSigned delivers one event to one subscriber, signed with that
// subscriber's own key.
func (h *Hub) postSigned(ctx context.Context, sub Subscriber, body []byte) int {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	status, _, err := h.forward(ctx, sub.URL, sub.Secret, body)
	if err != nil {
		return 0
	}
	return status
}

func (h *Hub) signBody(secret string, body []byte) (ts, nonce, sig string) {
	ts = fmt.Sprintf("%d", h.now().UnixMilli())
	nonce = randomNonce()
	return ts, nonce, Sign(secret, ts, nonce, body)
}

// Sign is hex HMAC-SHA256 of "timestamp.nonce.body".
func Sign(secret, timestamp, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + nonce + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// verify checks one signed call. It returns the nonce so the caller can dedupe.
func (h *Hub) verify(header http.Header, body []byte, secret string, now time.Time) (string, bool) {
	ts := strings.TrimSpace(header.Get(headerTimestamp))
	nonce := strings.TrimSpace(header.Get(headerNonce))
	sig := strings.TrimSpace(header.Get(headerSignature))
	if ts == "" || nonce == "" || sig == "" {
		return "", false
	}
	var millis int64
	if _, err := fmt.Sscan(ts, &millis); err != nil || millis <= 0 {
		return "", false
	}
	if d := now.Sub(time.UnixMilli(millis)); d > window || d < -window {
		return "", false
	}
	want := Sign(secret, ts, nonce, body)
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return "", false
	}
	return nonce, true
}

// verifyAnySubscriber finds which brain signed the call.
func (h *Hub) verifyAnySubscriber(header http.Header, body []byte, now time.Time) (string, bool) {
	for _, sub := range h.cfg.Subscribers {
		if nonce, ok := h.verify(header, body, sub.Secret, now); ok {
			return nonce, true
		}
	}
	return "", false
}

func randomNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
