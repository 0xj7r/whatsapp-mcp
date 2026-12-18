package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

const webhookClientTimeout = 10 * time.Second

// webhookHTTPClient POSTs outbound events. Timeout keeps a slow consumer from
// stalling the whatsmeow event loop (delivery is always async via DispatchWebhook).
// Redirects are refused so X-Bridge-Token / X-Bridge-Signature never follow a 3xx.
var webhookHTTPClient = &http.Client{
	Timeout: webhookClientTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// WebhookEvent is the JSON body POSTed to WEBHOOK_URL.
type WebhookEvent struct {
	Type               string `json:"type"`
	OccurredAt         string `json:"occurred_at"`
	MessageID          string `json:"message_id,omitempty"`
	ChatJID            string `json:"chat_jid,omitempty"`
	SenderJID          string `json:"sender_jid,omitempty"`
	IsFromMe           *bool  `json:"is_from_me,omitempty"`
	Content            string `json:"content,omitempty"`
	MediaType          string `json:"media_type,omitempty"`
	Emoji              string `json:"emoji,omitempty"`
	ReactedToMessageID string `json:"reacted_to_message_id,omitempty"`
	Removed            *bool  `json:"removed,omitempty"`
	CallID             string `json:"call_id,omitempty"`
	CallerJID          string `json:"caller_jid,omitempty"`
	CallerName         string `json:"caller_name,omitempty"`
	IsGroup            *bool  `json:"is_group,omitempty"`
	Status             string `json:"status,omitempty"`
	Reason             string `json:"reason,omitempty"`
}

func webhookURL() string {
	return os.Getenv("WEBHOOK_URL")
}

func webhookToken() string {
	return os.Getenv("WEBHOOK_TOKEN")
}

func webhookSecret() string {
	return os.Getenv("WEBHOOK_SECRET")
}

// SignWebhookBody returns the X-Bridge-Signature value for a body when secret is set.
func SignWebhookBody(secret string, body []byte) string {
	if secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// DispatchWebhook marshals and delivers an event asynchronously.
// No-ops when WEBHOOK_URL is unset/empty so the event loop never blocks on I/O.
func DispatchWebhook(event WebhookEvent) {
	url := webhookURL()
	if url == "" {
		return
	}
	go deliverWebhook(url, event)
}

// deliverWebhook performs the HTTP POST. Exported-to-package for synchronous tests.
func deliverWebhook(url string, event WebhookEvent) {
	body, err := json.Marshal(event)
	if err != nil {
		fmt.Printf("webhook: marshal failed: %v\n", err)
		return
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		fmt.Printf("webhook: build request failed: %v\n", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	if token := webhookToken(); token != "" {
		req.Header.Set("X-Bridge-Token", token)
	}
	if sig := SignWebhookBody(webhookSecret(), body); sig != "" {
		req.Header.Set("X-Bridge-Signature", sig)
	}

	resp, err := webhookHTTPClient.Do(req)
	if err != nil {
		fmt.Printf("webhook: delivery failed type=%s: %v\n", event.Type, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fmt.Printf("webhook: non-2xx status=%d type=%s\n", resp.StatusCode, event.Type)
	}
}

func boolPtr(v bool) *bool {
	return &v
}

func formatWebhookTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	return t.UTC().Format(time.RFC3339)
}
