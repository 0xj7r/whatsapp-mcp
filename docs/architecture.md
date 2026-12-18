# Architecture

## Component map

```
┌────────────────────┐     stdio / MCP      ┌──────────────────────────┐
│  AI client         │ ◄──────────────────► │  whatsapp-mcp-server     │
│  (Claude, Cursor)  │                      │  (Python / FastMCP)      │
└────────────────────┘                      └────────────┬─────────────┘
                                                         │
                         read-only SQLite                │  X-API-Key
                         (messages.db)                   │  HTTP → 127.0.0.1:8080
                                                         ▼
                                            ┌──────────────────────────┐
                     WhatsApp Web           │  whatsapp-bridge (Go)    │
                     (whatsmeow) ◄─────────►│  event loop + REST API   │
                                            └────────────┬─────────────┘
                                                         │
                              optional async POST        │  X-Bridge-Token
                              (WEBHOOK_URL)              │  X-Bridge-Signature
                                                         ▼
                                            ┌──────────────────────────┐
                                            │  Downstream consumer     │
                                            │  (Phase 2 alerting, etc) │
                                            └──────────────────────────┘
```

### Responsibilities

| Component | Owns | Does not own |
|-----------|------|--------------|
| Go bridge | WhatsApp session, REST send/download, message/call persistence, outbound webhooks | LLM tool surface, prompt policy |
| Python MCP | Tool schemas, audit/rate-limit/path guards, SQLite reads | WhatsApp protocol |
| Downstream webhook consumer | Triage, alerting, voice/context mining (planned) | WhatsApp auth |

Security boundaries for the bridge REST API (localhost bind + `X-API-Key`) are documented in [`AGENTS.md`](../AGENTS.md).

## SQLite (`messages.db`)

- `chats` — JID, display name, last message time
- `messages` — per-chat message history + media metadata
- `calls` — call lifecycle rows:

| Column | Type | Notes |
|--------|------|-------|
| `call_id` | TEXT PK | WhatsApp call ID |
| `caller_jid` | TEXT | Caller JID |
| `caller_name` | TEXT | Resolved contact/chat name when known |
| `chat_jid` | TEXT | DM caller JID or group JID |
| `is_group` | BOOLEAN | Group vs 1:1 |
| `media_type` | TEXT | `audio` or `video` |
| `status` | TEXT | `in_progress`, `answered`, `rejected`, `missed`, `ended` |
| `started_at` | TIMESTAMP | Offer time |
| `ended_at` | TIMESTAMP | Terminate time (nullable) |

State machine: offer → `in_progress`; accept → `answered`; reject → `rejected`; terminate while `in_progress` → `missed`; terminate while `answered` → `ended`.

## Outbound webhook events

When `WEBHOOK_URL` is set, the bridge POSTs JSON asynchronously (HTTP client timeout bounds delivery so the whatsmeow event loop never blocks). Empty/unset `WEBHOOK_URL` is a safe no-op.

Headers:

- `Content-Type: application/json`
- `X-Bridge-Token: <WEBHOOK_TOKEN>` when `WEBHOOK_TOKEN` is set
- `X-Bridge-Signature: sha256=<hex>` when `WEBHOOK_SECRET` is set (HMAC-SHA256 over the raw body)

Common envelope fields on every event:

| Field | Type | Description |
|-------|------|-------------|
| `type` | string | Event name below |
| `occurred_at` | string | RFC3339 UTC timestamp |

### `message.received`

Pushed for stored incoming (and optionally self) text/media messages.

```json
{
  "type": "message.received",
  "occurred_at": "2026-03-31T12:00:00Z",
  "message_id": "3EB0ABCDEF",
  "chat_jid": "15551234567@s.whatsapp.net",
  "sender_jid": "15551234567",
  "is_from_me": false,
  "content": "hello",
  "media_type": ""
}
```

### `reaction.received`

Pushed when a reaction message is observed (`emoji` empty means removal).

```json
{
  "type": "reaction.received",
  "occurred_at": "2026-03-31T12:00:01Z",
  "message_id": "3EB0REACT01",
  "chat_jid": "15551234567@s.whatsapp.net",
  "sender_jid": "15551234567",
  "is_from_me": false,
  "emoji": "👍",
  "reacted_to_message_id": "3EB0ABCDEF",
  "removed": false
}
```

### `call.offer`

Pushed **immediately** when `events.CallOffer` / `events.CallOfferNotice` arrives (before accept/reject/terminate).

```json
{
  "type": "call.offer",
  "occurred_at": "2026-03-31T12:01:00Z",
  "call_id": "ABCDEF012345",
  "caller_jid": "15557654321@s.whatsapp.net",
  "caller_name": "Alex",
  "chat_jid": "15557654321@s.whatsapp.net",
  "is_group": false,
  "media_type": "audio",
  "status": "in_progress"
}
```

### `call.accept`

```json
{
  "type": "call.accept",
  "occurred_at": "2026-03-31T12:01:05Z",
  "call_id": "ABCDEF012345",
  "caller_jid": "15557654321@s.whatsapp.net",
  "caller_name": "Alex",
  "chat_jid": "15557654321@s.whatsapp.net",
  "is_group": false,
  "media_type": "audio",
  "status": "answered"
}
```

### `call.reject`

```json
{
  "type": "call.reject",
  "occurred_at": "2026-03-31T12:01:03Z",
  "call_id": "ABCDEF012345",
  "caller_jid": "15557654321@s.whatsapp.net",
  "caller_name": "Alex",
  "chat_jid": "15557654321@s.whatsapp.net",
  "is_group": false,
  "media_type": "audio",
  "status": "rejected"
}
```

### `call.terminate`

```json
{
  "type": "call.terminate",
  "occurred_at": "2026-03-31T12:02:00Z",
  "call_id": "ABCDEF012345",
  "caller_jid": "15557654321@s.whatsapp.net",
  "caller_name": "Alex",
  "chat_jid": "15557654321@s.whatsapp.net",
  "is_group": false,
  "media_type": "audio",
  "status": "ended",
  "reason": "timeout"
}
```

`status` on terminate is the post-transition value (`missed` or `ended`, or preserved `rejected`).

## Phase 2 consumers

**Urgent-alerting service.** Subscribes to `WEBHOOK_URL`, verifies `X-Bridge-Token` / `X-Bridge-Signature`, and treats `call.offer` as a page-worthy signal (ring / push / on-call) because it arrives at offer time rather than after the call ends. Follow-up `call.accept` / `call.reject` / `call.terminate` clear or annotate the alert. `message.received` / `reaction.received` feed quieter triage queues.

**WhatsApp voice / context-mining layer.** Uses the same event stream plus read-only MCP tools (`list_calls`, `list_messages`, `get_message_context`) to attach call metadata to contact timelines, mine prior chat context around a caller JID, and (later) process voice media — without auto-sending replies. All new triage paths remain read-only by default.
