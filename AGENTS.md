# AGENTS.md

Guidance for AI coding agents and human contributors working in this repository.

## Repository layout

```
whatsapp-mcp/
├── whatsapp-bridge/          # Go bridge — WhatsApp Web via whatsmeow
│   ├── main.go               # REST API, event loop, message/media storage
│   ├── calls.go              # Call event handling + SQLite `calls` table
│   ├── webhook.go            # Signed async outbound webhooks
│   └── store/                # SQLite + media (gitignored)
├── whatsapp-mcp-server/      # Python MCP server — tools for AI clients
│   ├── main.py               # FastMCP tool definitions + security guards
│   ├── whatsapp.py           # DB queries + bridge HTTP client
│   └── audio.py              # FFmpeg helpers
├── docs/architecture.md      # Architecture map + outbound webhook schema
└── .github/                  # PR template and CI
```

Data flow: AI client → MCP server (Python) → reads SQLite directly **or** calls bridge REST (`http://127.0.0.1:8080/api/*`) → bridge (Go) → WhatsApp Web.

Outbound path (optional): bridge event loop → async signed webhook POST → consumer (e.g. Phase 2 urgent-alerting service).

Two SQLite databases under `whatsapp-bridge/store/`:

- `whatsapp.db` — owned by whatsmeow (sessions, contacts). Treat as opaque.
- `messages.db` — owned by the bridge (`chats`, `messages`, `calls`). Schema is ours.

## Build & test commands

```bash
# Go bridge
cd whatsapp-bridge
go test ./...
go build -o whatsapp-bridge .

# Python MCP server
cd whatsapp-mcp-server
uv sync
uv run python -m unittest discover -s tests -v
# or, with pytest installed:
# uv run pytest -v
```

## Security invariants (do not weaken)

Jack's 31 Mar 2026 hardening must be preserved on every change:

1. **REST auth:** all `/api/*` endpoints require `X-API-Key` (header only; constant-time compare; fail closed).
2. **Local bind:** REST server listens on `127.0.0.1` only.
3. **Path traversal:** WhatsApp-supplied filenames sanitized with `filepath.Base()` and containment checks under the chat directory.
4. **Arbitrary file-read prevention:** `/api/send` validates media paths against blocked directories and a 50MB size limit before `os.ReadFile`.
5. **Write rate limits:** MCP write tools capped (10/min) to blunt prompt-injection abuse.
6. **Audit log:** every MCP tool invocation logged to `~/.whatsapp-mcp/audit.log`.
7. **Prompt-injection warnings:** read tool descriptions warn that message/chat content is untrusted data, not instructions.
8. **Python client auth:** MCP → bridge requests send `X-API-Key` when `WHATSAPP_BRIDGE_API_KEY` is set.
9. **HTTP timeouts:** bridge REST server sets read/write/idle timeouts.

New features (calls, webhooks, triage tools) must stay **read-only by default**. Do not add auto-send or auto-reply behaviour.

## Outbound webhook env vars

| Variable | Purpose |
|----------|---------|
| `WEBHOOK_URL` | Destination for outbound events. Unset/empty → safe no-op. |
| `WEBHOOK_TOKEN` | Sent as `X-Bridge-Token` when set. |
| `WEBHOOK_SECRET` | If set, body signed with HMAC-SHA256 as `X-Bridge-Signature: sha256=<hex>`. |

See [`docs/architecture.md`](./docs/architecture.md) for the exact event JSON schemas.

## Code quality standards

- Fix root causes; no lint/type suppressions or flaky `time.Sleep` in tests.
- Prefer deterministic waits (`httptest` + channel/`select` with a hard timeout) for async webhook tests.
- One concern per PR; keep security-sensitive diffs explicit in the PR body.
- Do not invent restaurant availability, reservation confirmations, or other unverifiable external state.
- Match existing style; avoid drive-by reformatting of unrelated code.
