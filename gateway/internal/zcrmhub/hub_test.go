// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package zcrmhub

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

// brain records what a subscriber received and checks the hub signed with the
// key that brain was given.
type brain struct {
	name   string
	secret string
	srv    *httptest.Server

	mu   sync.Mutex
	got  []map[string]any
	bad  int
	size int
}

func newBrain(t *testing.T, name, secret string) *brain {
	t.Helper()
	b := &brain{name: name, secret: secret}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		defer b.mu.Unlock()
		want := Sign(b.secret, r.Header.Get(headerTimestamp), r.Header.Get(headerNonce), body)
		if r.Header.Get(headerSignature) != want || r.Header.Get(VersionHeader) != Version {
			b.bad++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		b.got = append(b.got, m)
		b.size++
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *brain) received() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]map[string]any(nil), b.got...)
}

func (b *brain) badSignatures() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bad
}

// crm records the replies the hub forwards to ZaloCRM.
type crm struct {
	srv    *httptest.Server
	secret string
	status int

	mu      sync.Mutex
	replies [][]byte
	bad     int
}

func newCRM(t *testing.T, secret string) *crm {
	t.Helper()
	c := &crm{secret: secret, status: http.StatusCreated}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		want := Sign(c.secret, r.Header.Get(headerTimestamp), r.Header.Get(headerNonce), body)
		if r.Header.Get(headerSignature) != want || r.Header.Get(ContentTypeHeader()) != ContentType {
			c.bad++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c.replies = append(c.replies, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(c.status)
		_, _ = w.Write([]byte(`{"messageId":"m-out"}`))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *crm) got() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte(nil), c.replies...)
}

// ContentTypeHeader is spelled out here so the test reads like the wire.
func ContentTypeHeader() string { return "Content-Type" }

type fixture struct {
	hub    *Hub
	a      *brain
	b      *brain
	crm    *crm
	orgKey string
}

func newFixture(t *testing.T, responders map[string]string) *fixture {
	t.Helper()
	const (
		orgKey = "org-secret-0123456789abcdef0123456789abcdef"
		keyA   = "brain-a-secret-0123456789abcdef0123456789"
		keyB   = "brain-b-secret-0123456789abcdef0123456789"
	)
	f := &fixture{orgKey: orgKey, a: newBrain(t, "a", keyA), b: newBrain(t, "b", keyB), crm: newCRM(t, orgKey)}
	cfg := Config{
		CRMBaseURL:       f.crm.srv.URL,
		CRMSecret:        orgKey,
		DefaultResponder: "a",
		Responders:       responders,
		Subscribers: []Subscriber{
			{Name: "a", URL: f.a.srv.URL, Secret: keyA},
			{Name: "b", URL: f.b.srv.URL, Secret: keyB},
		},
	}
	hub, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	hub.now = func() time.Time { return fixedNow }
	f.hub = hub
	return f
}

// postEvent posts one event the way ZaloCRM does.
func (f *fixture) postEvent(t *testing.T, data map[string]any, eventID, messageID string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"eventId":   eventID,
		"event":     EventReceived,
		"timestamp": fixedNow.Format(time.RFC3339),
		"data":      data,
	})
	ts := strconv.FormatInt(fixedNow.UnixMilli(), 10)
	nonce := "nonce-" + eventID
	req := httptest.NewRequest(http.MethodPost, PathEvents, bytes.NewReader(body))
	req.Header.Set("Content-Type", ContentType)
	req.Header.Set(VersionHeader, Version)
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, nonce)
	req.Header.Set(headerSignature, Sign(f.orgKey, ts, nonce, body))
	w := httptest.NewRecorder()
	f.hub.HandleEvents(w, req)
	return w
}

func makeEvent(account, conv, msg string) map[string]any {
	return map[string]any{
		"accountId": account, "channel": "zalo", "messageId": msg, "conversationId": conv,
		"senderUid": "u1", "senderName": "Khách", "content": "chào", "contentType": "text",
		"threadType": "user", "agentLease": 3,
	}
}

func TestHubFanOutWakesResponderAndQuietsObservers(t *testing.T) {
	f := newFixture(t, nil)
	w := f.postEvent(t, makeEvent("acc-1", "conv-1", "m-1"), "ev-1", "m-1")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	a, b := f.a.received(), f.b.received()
	if len(a) != 1 || len(b) != 1 {
		t.Fatalf("a=%d b=%d deliveries", len(a), len(b))
	}
	if a[0]["event"] != EventReceived {
		t.Fatalf("responder event %v", a[0]["event"])
	}
	if b[0]["event"] != EventObserved {
		t.Fatalf("observer event %v, want %s", b[0]["event"], EventObserved)
	}
	if f.a.badSignatures()+f.b.badSignatures() != 0 {
		t.Fatalf("subscribers saw bad signatures a=%d b=%d", f.a.badSignatures(), f.b.badSignatures())
	}
	// The subscriber's own copy still carries the customer message.
	data, _ := b[0]["data"].(map[string]any)
	if data["messageId"] != "m-1" || data["conversationId"] != "conv-1" {
		t.Fatalf("observer data %v", data)
	}
}

func TestHubAnswersOncePerMessage(t *testing.T) {
	f := newFixture(t, nil)
	if w := f.postEvent(t, makeEvent("acc-1", "conv-1", "m-1"), "ev-1", "m-1"); w.Code != http.StatusAccepted {
		t.Fatalf("first %d", w.Code)
	}
	// ZaloCRM retries with a fresh eventId and nonce; the message is the same.
	w := f.postEvent(t, makeEvent("acc-1", "conv-1", "m-1"), "ev-2", "m-1")
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), "duplicate") {
		t.Fatalf("retry %d %s", w.Code, w.Body.String())
	}
	if got := len(f.a.received()); got != 1 {
		t.Fatalf("responder got %d deliveries, want 1", got)
	}
}

func TestHubRejectsUnknownKey(t *testing.T) {
	f := newFixture(t, nil)
	body := []byte(`{"eventId":"x","event":"message.received","data":{"accountId":"acc-1"}}`)
	ts := strconv.FormatInt(fixedNow.UnixMilli(), 10)
	req := httptest.NewRequest(http.MethodPost, PathEvents, bytes.NewReader(body))
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, "n")
	req.Header.Set(headerSignature, Sign("wrong-key", ts, "n", body))
	w := httptest.NewRecorder()
	f.hub.HandleEvents(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", w.Code)
	}
	if len(f.a.received()) != 0 {
		t.Fatal("a wrong signature still reached a brain")
	}
}

func TestHubRoutesByAccount(t *testing.T) {
	f := newFixture(t, map[string]string{"acc-b": "b"})
	if w := f.postEvent(t, makeEvent("acc-b", "conv-9", "m-9"), "ev-9", "m-9"); w.Code != http.StatusAccepted {
		t.Fatalf("status %d", w.Code)
	}
	if got := f.b.received(); len(got) != 1 || got[0]["event"] != EventReceived {
		t.Fatalf("b got %v", got)
	}
	if got := f.a.received(); len(got) != 1 || got[0]["event"] != EventObserved {
		t.Fatalf("a got %v", got)
	}
}

// postBrain signs a call with a brain's key and sends it to the hub proxy.
func (f *fixture) postBrain(t *testing.T, path, secret string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	ts := strconv.FormatInt(fixedNow.UnixMilli(), 10)
	nonce := "n-" + strconv.FormatInt(fixedNow.UnixNano(), 10)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", ContentType)
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, nonce)
	req.Header.Set(headerSignature, Sign(secret, ts, nonce, body))
	w := httptest.NewRecorder()
	f.hub.Handler().ServeHTTP(w, req)
	return w
}

func TestHubReplyIsResignedWithTheOrgKey(t *testing.T) {
	f := newFixture(t, nil)
	body := []byte(`{"conversationId":"conv-1","content":"dạ em chào anh","idempotencyKey":"goso:m-1","agentLease":3}`)
	w := f.postBrain(t, PathReply, "brain-b-secret-0123456789abcdef0123456789", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	got := f.crm.got()
	if len(got) != 1 {
		t.Fatalf("crm got %d replies", len(got))
	}
	if !bytes.Equal(got[0], body) {
		t.Fatalf("body changed on the way: %s", got[0])
	}
	if f.crm.bad != 0 {
		t.Fatalf("crm saw %d bad signatures", f.crm.bad)
	}
}

func TestHubReplyRejectsUnknownBrain(t *testing.T) {
	f := newFixture(t, nil)
	body := []byte(`{"conversationId":"conv-1","content":"x","idempotencyKey":"k"}`)
	if w := f.postBrain(t, PathReply, "not-a-brain-key", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", w.Code)
	}
	if len(f.crm.got()) != 0 {
		t.Fatal("unauthorised reply reached the CRM")
	}
}

func TestHubMediaPassesBytes(t *testing.T) {
	f := newFixture(t, nil)
	// The fake CRM answers media with bytes; point a second handler at it.
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	defer media.Close()
	cfg := f.hub.cfg
	cfg.CRMBaseURL = media.URL
	cfg.CRMSecret = f.orgKey
	hub, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hub.now = func() time.Time { return fixedNow }
	f.hub = hub

	body := []byte(`{"conversationId":"conv-1","messageId":"m-1"}`)
	w := f.postBrain(t, PathMedia, "brain-a-secret-0123456789abcdef0123456789", body)
	if w.Code != http.StatusOK || w.Body.Len() != 4 || w.Body.Bytes()[1] != 'P' {
		t.Fatalf("media passthrough status=%d len=%d", w.Code, w.Body.Len())
	}
}

func TestConfigValidation(t *testing.T) {
	base := Config{
		CRMBaseURL:  "https://crm.example",
		CRMSecret:   "s",
		Subscribers: []Subscriber{{Name: "a", URL: "http://a/events", Secret: "k"}},
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := map[string]func(*Config){
		"no crm url":        func(c *Config) { c.CRMBaseURL = "" },
		"no crm secret":     func(c *Config) { c.CRMSecret = "" },
		"no subscribers":    func(c *Config) { c.Subscribers = nil },
		"unknown default":   func(c *Config) { c.DefaultResponder = "zzz" },
		"unknown responder": func(c *Config) { c.Responders = map[string]string{"acc": "zzz"} },
		"subscriber no key": func(c *Config) { c.Subscribers[0].Secret = "" },
	}
	for name, mutate := range cases {
		c := base
		c.Subscribers = append([]Subscriber(nil), base.Subscribers...)
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}
