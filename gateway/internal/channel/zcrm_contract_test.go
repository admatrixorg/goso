// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/secrets"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// These tests pin the wire contract ZaloCRM speaks (BRIDGE_VERSION 2). The
// payloads mirror the one ZaloCRM builds in
// backend/src/modules/integrations/providers/goclaw-bridge/index.ts, so a change
// on either side that would silently mis-deliver a customer message fails here.

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jsonText builds the JSON string ZaloCRM puts in a message's content field.
func jsonText(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// crmEventData is one event's data block as ZaloCRM sends it.
func crmEventData(overrides map[string]any) map[string]any {
	data := map[string]any{
		"accountId":      "acc-a",
		"channel":        "zalo",
		"messageId":      "m-1",
		"conversationId": "conv-1",
		"senderUid":      "u1",
		"senderName":     "Khách",
		"content":        "chào shop",
		"contentType":    "text",
		"threadType":     "user",
		"agentLease":     7,
	}
	for k, v := range overrides {
		data[k] = v
	}
	return data
}

type contractCall struct {
	data    map[string]any
	key     string
	nonce   string
	version string
	at      time.Time
}

// postContract posts one signed bridge call exactly as ZaloCRM does.
func (fx *bridgeFixture) postContract(t *testing.T, c contractCall) *httptest.ResponseRecorder {
	t.Helper()
	if c.key == "" {
		c.key = keyA
	}
	if c.nonce == "" {
		c.nonce = "nonce-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	if c.version == "" {
		c.version = "2"
	}
	if c.at.IsZero() {
		c.at = fx.now
	}
	msgID, _ := c.data["messageId"].(string)
	ev := map[string]any{
		"eventId":   "zcrm:" + msgID + ":3f2b8c1e-0000-4000-8000-000000000000",
		"event":     "message.received",
		"timestamp": c.at.Format(time.RFC3339),
		"data":      c.data,
	}
	body, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(c.at.UnixMilli(), 10)
	req := httptest.NewRequest(http.MethodPost, ZCRMBridgePath, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", zcrmContentType)
	req.Header.Set(zcrmVersionHeader, c.version)
	req.Header.Set(zcrmTimestampHeader, ts)
	req.Header.Set(zcrmNonceHeader, c.nonce)
	req.Header.Set(zcrmSignatureHeader, ZCRMSign(c.key, ts, c.nonce, body))
	w := httptest.NewRecorder()
	fx.bridge.HandleUpdate(w, req)
	return w
}

func TestZCRMContractGolden(t *testing.T) {
	fx := newBridgeFixture(t)
	w := fx.postContract(t, contractCall{data: crmEventData(nil)})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("ack body %s", w.Body.String())
	}
	replies, bad := fx.crm.got()
	if bad != 0 || len(replies) != 1 {
		t.Fatalf("replies %v bad %d", replies, bad)
	}
	r := replies[0]
	if r["conversationId"] != "conv-1" {
		t.Fatalf("conversationId %v", r["conversationId"])
	}
	if r["idempotencyKey"] != "goso:m-1" {
		t.Fatalf("idempotencyKey %v", r["idempotencyKey"])
	}
	if r["agentLease"] != float64(7) {
		t.Fatalf("agentLease %v", r["agentLease"])
	}
	if c, _ := r["content"].(string); !strings.Contains(c, "chào shop") {
		t.Fatalf("content %q", r["content"])
	}
}

func TestZCRMContractRefusesAnotherVersion(t *testing.T) {
	fx := newBridgeFixture(t)
	w := fx.postContract(t, contractCall{data: crmEventData(nil), version: "3"})
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("status %d, want 412", w.Code)
	}
	if replies, _ := fx.crm.got(); len(replies) != 0 {
		t.Fatalf("replies %v, want none", replies)
	}
}

func TestZCRMContractRefusesStaleCall(t *testing.T) {
	fx := newBridgeFixture(t)
	w := fx.postContract(t, contractCall{data: crmEventData(nil), at: fx.now.Add(-6 * time.Minute)})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", w.Code)
	}
	if replies, _ := fx.crm.got(); len(replies) != 0 {
		t.Fatalf("replies %v, want none", replies)
	}
}

// ZaloCRM retries a delivery it could not confirm (BullMQ, five attempts). Each
// attempt carries a fresh nonce and a fresh eventId, so only the customer
// message itself can identify the duplicate.
func TestZCRMAnsweredOncePerMessage(t *testing.T) {
	fx := newBridgeFixture(t)
	first := fx.postContract(t, contractCall{data: crmEventData(nil), nonce: "n-1"})
	if first.Code != http.StatusAccepted {
		t.Fatalf("first %d %s", first.Code, first.Body.String())
	}
	second := fx.postContract(t, contractCall{data: crmEventData(nil), nonce: "n-2"})
	if second.Code != http.StatusAccepted {
		t.Fatalf("second %d %s", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), "duplicate") {
		t.Fatalf("second ack %s", second.Body.String())
	}
	if replies, _ := fx.crm.got(); len(replies) != 1 {
		t.Fatalf("replies %d, want one answer", len(replies))
	}
}

// ZaloCRM bridges other channels too (its SPEC 031). Those events carry the same
// signed envelope, so this bridge must leave them alone instead of answering a
// Telegram customer through a Zalo conversation.
func TestZCRMChannelOtherThanZaloIsIgnored(t *testing.T) {
	fx := newBridgeFixture(t)
	w := fx.postContract(t, contractCall{data: crmEventData(map[string]any{"channel": "telegram"})})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want a quiet ack", w.Code)
	}
	if replies, _ := fx.crm.got(); len(replies) != 0 {
		t.Fatalf("replies %v, want none", replies)
	}
	if got := len(fx.st.ListSessions()); got != 0 {
		t.Fatalf("sessions %d, want none", got)
	}
}

// A customer's picture lives in ZaloCRM's storage; the bridge must ask for that
// copy instead of downloading whatever the message content points at.
func TestZCRMMediaComesFromArchive(t *testing.T) {
	fx := newBridgeFixture(t)
	fx.crm.mediaPNG = tinyPNG(t)
	w := fx.postContract(t, contractCall{data: crmEventData(map[string]any{
		"contentType": "image",
		"messageId":   "m-img",
		"content":     jsonText(t, map[string]string{"caption": "anh mau"}),
	})})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	calls := fx.crm.gotMedia()
	if len(calls) != 1 {
		t.Fatalf("media calls %d, want one", len(calls))
	}
	if calls[0]["conversationId"] != "conv-1" || calls[0]["messageId"] != "m-img" {
		t.Fatalf("media request %v", calls[0])
	}
	replies, _ := fx.crm.got()
	if len(replies) != 1 {
		t.Fatalf("replies %d", len(replies))
	}
	got, _ := replies[0]["content"].(string)
	if !strings.Contains(got, "<media:image") {
		t.Fatalf("answer %q does not carry the image", got)
	}
}

// When the archive is not ready ZaloCRM answers 404; the turn still runs on the
// link the message carried, so the customer is never left without an answer.
func TestZCRMMediaFallsBackToContentURL(t *testing.T) {
	fx := newBridgeFixture(t)
	fx.crm.mediaPNG = tinyPNG(t)
	fx.crm.mediaStatus = http.StatusNotFound

	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(tinyPNG(t))
	}))
	defer media.Close()

	w := fx.postContract(t, contractCall{data: crmEventData(map[string]any{
		"contentType": "image",
		"messageId":   "m-img-2",
		"content":     jsonText(t, map[string]string{"href": media.URL}),
	})})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if calls := fx.crm.gotMedia(); len(calls) != 1 {
		t.Fatalf("archive calls %d, want one before the fallback", len(calls))
	}
	replies, _ := fx.crm.got()
	if len(replies) != 1 {
		t.Fatalf("replies %d", len(replies))
	}
	if got, _ := replies[0]["content"].(string); !strings.Contains(got, "<media:image") {
		t.Fatalf("answer %q does not carry the fallback image", got)
	}
}

// newSQLiteBridgeFixture is the same bridge on a real store, which is what a
// deployment runs. The in-memory store of newBridgeFixture cannot show what
// survives a restart.
func newSQLiteBridgeFixture(t *testing.T) *bridgeFixture {
	t.Helper()
	key, err := secrets.RandomKeyHex()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSO_MASTER_KEY", key)
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "goso.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	crm := newFakeCRM(t, keyA)
	agentA, _ := st.CreateAgent(store.Agent{AgentKey: "minh-an", DisplayName: "Minh An", TenantID: "tenant-a"})
	if err := st.PutChannelConfig(store.ChannelConfig{
		Name: bridgeA, Enabled: true, AgentID: agentA.ID,
		Settings: map[string]string{SettingAccountID: "acc-a", SettingCRMBaseURL: crm.srv.URL},
	}); err != nil {
		t.Fatal(err)
	}
	if err := secrets.Put(st, SecretName(bridgeA, KindBridge), []byte(keyA)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	build := func() *ZCRMBridge {
		b := &ZCRMBridge{Store: st, LLM: llm.Echo{}, HTTPClient: crm.srv.Client()}
		b.now = func() time.Time { return now }
		b.run = func(f func()) { f() }
		return b
	}
	return &bridgeFixture{st: st, bridge: build(), crm: crm, now: now, agentA: agentA, rebuild: build}
}

// A restart must not lose the two facts the bridge earned from the customer's
// message: that it was already answered, and which lease the conversation is on.
func TestZCRMStateSurvivesRestart(t *testing.T) {
	fx := newSQLiteBridgeFixture(t)
	data := crmEventData(nil)
	if w := fx.postContract(t, contractCall{data: data, nonce: "n-1"}); w.Code != http.StatusAccepted {
		t.Fatalf("first %d %s", w.Code, w.Body.String())
	}

	// The process restarts: a fresh bridge over the same store.
	fx.bridge = fx.rebuild()

	dup := fx.postContract(t, contractCall{data: data, nonce: "n-2"})
	if dup.Code != http.StatusAccepted || !strings.Contains(dup.Body.String(), "duplicate") {
		t.Fatalf("after restart %d %s", dup.Code, dup.Body.String())
	}
	if replies, _ := fx.crm.got(); len(replies) != 1 {
		t.Fatalf("replies %d, want one answer across the restart", len(replies))
	}

	// The agent can still write on its own: the lease came from the store.
	if err := fx.bridge.SendText(context.Background(), bridgeA, "conv-1", "chốt đơn nhé"); err != nil {
		t.Fatalf("send after restart: %v", err)
	}
	replies, _ := fx.crm.got()
	if len(replies) != 2 {
		t.Fatalf("replies %d, want the agent's follow-up", len(replies))
	}
	if got, _ := replies[1]["content"].(string); !strings.Contains(got, "chốt đơn") {
		t.Fatalf("follow-up %v", replies[1])
	}
	if replies[1]["agentLease"] != float64(7) {
		t.Fatalf("lease %v, want the stored one", replies[1]["agentLease"])
	}
}
