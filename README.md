# Bookmark Curator

**Organizes Chrome bookmarks** — Native messaging host + MV3 extension + MCP bridge for listing, getting, and searching bookmarks.

## What it does

- **Lists** children of a folder by path or Chrome `folderId`
- **Gets** a bookmark or folder by path or Chrome `id`
- **Searches** bookmarks and folders by title/URL with `limit` and `parentPath` enrichment
- **No CRUD** — read-only; organizer plans (US-007+) and export/import (US-006) are separate
- **No deletion** — doubtful items go to a pending folder; redundant items are marked, not removed

## Architecture

```
┌─────────────┐     Native Messaging      ┌──────────────────┐
│  bmk host   │ ◀────────────────────────▶ │ Chrome Extension │
│  (Go)       │   stdin/stdout JSON        │  (MV3, TypeScript)│
└──────┬──────┘                             └────────┬─────────┘
       │                                           │
       │ WebSocket (loopback, ephemeral port)      │
       ▼                                           ▼
┌──────────────────┐                    chrome.bookmarks API
│  bmk mcp         │
│  (MCP server,    │
│   stdio JSON)    │
└──────────────────┘
```

- **US-001/002/003**: Native messaging host, extension handshake, WS bridge + `bridge.json`
- **US-004**: Canonical tree snapshot (`tree.get`) with SHA-256 `snapshotId`
- **US-005** ✅: `list` / `get` / `search` with per-request tree freshness, path syntax, error codes
- **US-006+**: Planned (export/import, organizer, CRUD)

## Quick start

### Prerequisites
- Go 1.27+
- Node.js 20+ (for extension build)
- Chrome/Chromium with Developer mode enabled

### Build

```bash
# Host binary
go build -o bin/bmk.exe ./cmd/bmk

# Extension (MV3)
cd apps/extension && npm install && npm run build
# Output: apps/extension/dist/
```

### Install

```bash
# 1. Register native messaging host (writes manifest to HKCU)
./bin/bmk.exe register --extension-id <32-char-id-from-chrome://extensions>

# 2. Load extension in Chrome
#    chrome://extensions → Developer mode → "Cargar descomprimida" → apps/extension/dist

# 3. Run MCP bridge
./bin/bmk.exe mcp
```

### Test (WSL/Linux)

```bash
# Unit + integration tests
go test ./internal/host -v -run 'TestT[1-9]'

# Extension tests
cd apps/extension && npm test

# Real E2E (requires Chrome + extension loaded)
BMK_E2E=1 go test -v ./scripts/e2e
```

## MCP Protocol (WS → host)

```json
// List children
{"id":"1","type":"request","method":"list","params":{"path":"/Bookmarks Bar/Development"}}
{"id":"1","type":"request","method":"list","params":{"folderId":"123"}}

// Get node
{"id":"1","type":"request","method":"get","params":{"path":"/Bookmarks Bar/Development/Example"}}
{"id":"1","type":"request","method":"get","params":{"id":"456"}}

// Search
{"id":"1","type":"request","method":"search","params":{"query":"github","limit":10}}
```

**Response envelope**:
```json
{"id":"1","type":"response","result":{...}}
{"id":"1","type":"response","error":{"code":"E_NOT_FOUND|E_INVALID|E_NO_BRIDGE|E_CHROME","message":"...","data":{}}}
```

**Key behaviors**:
- `path` syntax: `/` root, segments split by `/`, escape literal `/` as `\/`, literal `\` as `\\`
- `limit` default 50, clamped 1..200, fractions truncated, non-number → 50
- `parentPath` uses same escaping; `""` for root-level; `null` when tree unavailable or parent has empty title
- Per-request US-004 tree fetch (no caching); direct `folderId`/`id` bypass tree
- Error codes: `E_NOT_FOUND`, `E_INVALID`, `E_NO_BRIDGE`, `E_CHROME` — all include `data:{}`

## Safety rules

- **Never deletes bookmarks** — only organizes/marks
- Every bulk operation requires snapshot + reviewable plan
- Verify after apply: counts, unique URLs, IDs/GUIDs, vanished nodes
- Path addressing is canonical for users; Chrome IDs are internal
- Never edits Chrome's on-disk `Bookmarks` / `AccountBookmarks` files

## Documentation

- `docs/HANDOFF.md` — product, architecture, safety rules, decisions
- `docs/BACKLOG.md` — epics and user story order
- `specs/US-005.spec.md` — v0.10.0 audited spec (list/get/search)
- `specs/US-005.drift.2.md` — Phase 4 drift certification
- `.meta-skills/` — Poseidon/Keel workflow instructions

## License

MIT (or your choice — add LICENSE file)