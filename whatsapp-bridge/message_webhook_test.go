package main

import (
	"encoding/json"
	"testing"
	"time"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

func buildDocumentMessage(filename string) *waProto.Message {
	return &waProto.Message{
		DocumentMessage: &waProto.DocumentMessage{
			FileName: proto.String(filename),
			URL:      proto.String("https://mmg.whatsapp.net/v/t62.7118-24/doc.enc"),
			Mimetype: proto.String("application/octet-stream"),
		},
	}
}

func buildTextMessageEvent(chat, sender types.JID, isFromMe bool, id, text string) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:     chat,
				Sender:   sender,
				IsFromMe: isFromMe,
			},
			ID:        id,
			Timestamp: time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC),
		},
		Message: &waProto.Message{
			Conversation: proto.String(text),
		},
	}
}

func buildReactionMessageEvent(chat, sender types.JID, isFromMe bool, id, targetID, emoji string) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:     chat,
				Sender:   sender,
				IsFromMe: isFromMe,
			},
			ID:        id,
			Timestamp: time.Date(2026, 3, 31, 12, 0, 1, 0, time.UTC),
		},
		Message: &waProto.Message{
			ReactionMessage: &waProto.ReactionMessage{
				Key: &waProto.MessageKey{
					ID: proto.String(targetID),
				},
				Text: proto.String(emoji),
			},
		},
	}
}

func TestHandleMessage_DispatchesMessageWebhook(t *testing.T) {
	store := newTestMessageStore(t)
	srv, ch := startWebhookCapture(t)
	t.Setenv("WEBHOOK_URL", srv.URL)

	chat := types.NewJID("15551234567", types.DefaultUserServer)
	_ = store.StoreChat(chat.String(), "Test Contact", time.Now().UTC())
	msg := buildTextMessageEvent(chat, chat, false, "MSG1", "hello webhook")
	logger := waLog.Stdout("test", "ERROR", false)

	// Pre-seeded chat name avoids needing a live whatsmeow client for GetChatName.
	handleMessage(nil, store, msg, logger)

	got := waitWebhook(t, ch)
	var payload map[string]any
	if err := json.Unmarshal(got.Body, &payload); err != nil {
		t.Fatalf("json: %v", err)
	}
	if payload["type"] != "message.received" {
		t.Fatalf("type = %v", payload["type"])
	}
	if payload["message_id"] != "MSG1" {
		t.Fatalf("message_id = %v", payload["message_id"])
	}
	if payload["content"] != "hello webhook" {
		t.Fatalf("content = %v", payload["content"])
	}
}

func TestHandleMessage_DispatchesReactionWebhook(t *testing.T) {
	store := newTestMessageStore(t)
	srv, ch := startWebhookCapture(t)
	t.Setenv("WEBHOOK_URL", srv.URL)

	chat := types.NewJID("15551234567", types.DefaultUserServer)
	_ = store.StoreChat(chat.String(), "Test Contact", time.Now().UTC())
	msg := buildReactionMessageEvent(chat, chat, false, "REACT1", "MSG1", "👍")
	logger := waLog.Stdout("test", "ERROR", false)
	handleMessage(nil, store, msg, logger)

	got := waitWebhook(t, ch)
	var payload map[string]any
	if err := json.Unmarshal(got.Body, &payload); err != nil {
		t.Fatalf("json: %v", err)
	}
	if payload["type"] != "reaction.received" {
		t.Fatalf("type = %v", payload["type"])
	}
	if payload["emoji"] != "👍" {
		t.Fatalf("emoji = %v", payload["emoji"])
	}
	if payload["reacted_to_message_id"] != "MSG1" {
		t.Fatalf("reacted_to = %v", payload["reacted_to_message_id"])
	}
	if payload["removed"] != false {
		t.Fatalf("removed = %v", payload["removed"])
	}
}
