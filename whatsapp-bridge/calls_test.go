package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func newTestMessageStore(t *testing.T) *MessageStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "messages.db")
	store, err := NewMessageStoreAt(path)
	if err != nil {
		t.Fatalf("NewMessageStoreAt: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestCallPersistenceStateMachine(t *testing.T) {
	store := newTestMessageStore(t)
	started := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

	if err := store.StoreCallOffer("call-1", "1555@s.whatsapp.net", "Alex", "1555@s.whatsapp.net", "audio", false, started); err != nil {
		t.Fatalf("StoreCallOffer: %v", err)
	}
	rec, err := store.GetCall("call-1")
	if err != nil {
		t.Fatalf("GetCall: %v", err)
	}
	if rec.Status != callStatusInProgress {
		t.Fatalf("status = %q, want %q", rec.Status, callStatusInProgress)
	}
	if rec.CallerName != "Alex" || rec.MediaType != "audio" {
		t.Fatalf("unexpected record: %+v", rec)
	}

	// Duplicate offer must not clobber later state.
	if err := store.MarkCallAnswered("call-1"); err != nil {
		t.Fatalf("MarkCallAnswered: %v", err)
	}
	if err := store.StoreCallOffer("call-1", "1555@s.whatsapp.net", "Alex", "1555@s.whatsapp.net", "audio", false, started); err != nil {
		t.Fatalf("duplicate StoreCallOffer: %v", err)
	}
	rec, _ = store.GetCall("call-1")
	if rec.Status != callStatusAnswered {
		t.Fatalf("after duplicate offer status = %q, want answered", rec.Status)
	}

	ended := started.Add(90 * time.Second)
	if err := store.MarkCallTerminated("call-1", ended); err != nil {
		t.Fatalf("MarkCallTerminated: %v", err)
	}
	rec, _ = store.GetCall("call-1")
	if rec.Status != callStatusEnded {
		t.Fatalf("status = %q, want ended", rec.Status)
	}
	if rec.EndedAt == nil || !rec.EndedAt.Equal(ended) {
		t.Fatalf("ended_at = %v, want %v", rec.EndedAt, ended)
	}
}

func TestCallMissedAndRejected(t *testing.T) {
	store := newTestMessageStore(t)
	started := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

	if err := store.StoreCallOffer("missed", "1@s.whatsapp.net", "", "1@s.whatsapp.net", "video", false, started); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if err := store.MarkCallTerminated("missed", started.Add(time.Second)); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	rec, _ := store.GetCall("missed")
	if rec.Status != callStatusMissed {
		t.Fatalf("missed status = %q", rec.Status)
	}

	if err := store.StoreCallOffer("rej", "2@s.whatsapp.net", "", "2@s.whatsapp.net", "audio", false, started); err != nil {
		t.Fatalf("offer2: %v", err)
	}
	if err := store.MarkCallRejected("rej"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if err := store.MarkCallTerminated("rej", started.Add(time.Second)); err != nil {
		t.Fatalf("terminate rejected: %v", err)
	}
	rec, _ = store.GetCall("rej")
	if rec.Status != callStatusRejected {
		t.Fatalf("rejected status preserved = %q", rec.Status)
	}
}

func TestHandleCallOffer_ImmediateWebhook(t *testing.T) {
	store := newTestMessageStore(t)
	_ = store.StoreChat("15557654321@s.whatsapp.net", "Alex", time.Now().UTC())

	srv, ch := startWebhookCapture(t)
	t.Setenv("WEBHOOK_URL", srv.URL)
	t.Setenv("WEBHOOK_TOKEN", "tok")
	t.Setenv("WEBHOOK_SECRET", "")

	meta := types.BasicCallMeta{
		From:        types.NewJID("15557654321", types.DefaultUserServer),
		CallCreator: types.NewJID("15557654321", types.DefaultUserServer),
		CallID:      "CALLID123",
		Timestamp:   time.Date(2026, 3, 31, 12, 1, 0, 0, time.UTC),
	}
	logger := waLog.Stdout("test", "ERROR", false)
	handleCallOffer(store, meta, "audio", false, logger)

	got := waitWebhook(t, ch)
	var payload map[string]any
	if err := json.Unmarshal(got.Body, &payload); err != nil {
		t.Fatalf("json: %v", err)
	}
	if payload["type"] != "call.offer" {
		t.Fatalf("type = %v", payload["type"])
	}
	if payload["call_id"] != "CALLID123" {
		t.Fatalf("call_id = %v", payload["call_id"])
	}
	if payload["caller_name"] != "Alex" {
		t.Fatalf("caller_name = %v", payload["caller_name"])
	}
	if payload["status"] != callStatusInProgress {
		t.Fatalf("status = %v", payload["status"])
	}
	if got.Header.Get("X-Bridge-Token") != "tok" {
		t.Fatalf("token header = %q", got.Header.Get("X-Bridge-Token"))
	}

	rec, err := store.GetCall("CALLID123")
	if err != nil {
		t.Fatalf("stored call: %v", err)
	}
	if rec.Status != callStatusInProgress {
		t.Fatalf("db status = %q", rec.Status)
	}
}

func TestCallChatJIDPrefersCreator(t *testing.T) {
	meta := types.BasicCallMeta{
		From:        types.NewJID("device-accepting", types.DefaultUserServer),
		CallCreator: types.NewJID("1555", types.DefaultUserServer),
		CallID:      "x",
	}
	if got := callChatJID(meta); got != "1555@s.whatsapp.net" {
		t.Fatalf("callChatJID = %q", got)
	}
}
