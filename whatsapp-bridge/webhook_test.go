package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type capturedWebhook struct {
	Header http.Header
	Body   []byte
}

func startWebhookCapture(t *testing.T) (*httptest.Server, <-chan capturedWebhook) {
	t.Helper()
	ch := make(chan capturedWebhook, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ch <- capturedWebhook{Header: r.Header.Clone(), Body: append([]byte(nil), body...)}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func waitWebhook(t *testing.T, ch <-chan capturedWebhook) capturedWebhook {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for webhook")
		return capturedWebhook{}
	}
}

func TestDeliverWebhook_SetsTokenAndHMACSignature(t *testing.T) {
	srv, ch := startWebhookCapture(t)
	t.Setenv("WEBHOOK_URL", srv.URL)
	t.Setenv("WEBHOOK_TOKEN", "bridge-token-test")
	t.Setenv("WEBHOOK_SECRET", "super-secret")

	event := WebhookEvent{
		Type:       "message.received",
		OccurredAt: "2026-03-31T12:00:00Z",
		MessageID:  "msg-1",
		ChatJID:    "15551234567@s.whatsapp.net",
		SenderJID:  "15551234567",
		IsFromMe:   boolPtr(false),
		Content:    "hello",
	}
	deliverWebhook(srv.URL, event)

	got := waitWebhook(t, ch)
	if got.Header.Get("X-Bridge-Token") != "bridge-token-test" {
		t.Fatalf("X-Bridge-Token = %q", got.Header.Get("X-Bridge-Token"))
	}
	mac := hmac.New(sha256.New, []byte("super-secret"))
	_, _ = mac.Write(got.Body)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if got.Header.Get("X-Bridge-Signature") != wantSig {
		t.Fatalf("X-Bridge-Signature = %q, want %q", got.Header.Get("X-Bridge-Signature"), wantSig)
	}

	var payload map[string]any
	if err := json.Unmarshal(got.Body, &payload); err != nil {
		t.Fatalf("json: %v", err)
	}
	if payload["type"] != "message.received" {
		t.Fatalf("type = %v", payload["type"])
	}
	if payload["content"] != "hello" {
		t.Fatalf("content = %v", payload["content"])
	}
}

func TestDispatchWebhook_EmptyURLIsNoOp(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	// Empty WEBHOOK_URL is checked synchronously before any goroutine is started.
	t.Setenv("WEBHOOK_URL", "")
	t.Setenv("WEBHOOK_TOKEN", "should-not-send")
	DispatchWebhook(WebhookEvent{Type: "message.received", OccurredAt: time.Now().UTC().Format(time.RFC3339)})

	if hits.Load() != 0 {
		t.Fatalf("expected no webhook hits with empty WEBHOOK_URL, got %d", hits.Load())
	}
	_ = srv
}

func TestSignWebhookBody_EmptySecret(t *testing.T) {
	if got := SignWebhookBody("", []byte("x")); got != "" {
		t.Fatalf("expected empty signature, got %q", got)
	}
}
