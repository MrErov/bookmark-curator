# Dependency Map

> Phase 0 — 2026-12-03. Greenfield: all edges are documentation/tooling edges,
> not import edges. No source code exists.

## Contexts

| Context | Depends on | Depended on by | Coupling |
|---------|-----------|----------------|----------|
| `product-docs` | — (references planned architecture) | none | low |
| `poseidon-workflow` | — | `operator-tooling`, `product-docs` (process references) | low |
| `operator-tooling` | `poseidon-workflow`, root `config.yaml` | none | medium |

Notes:
- `poseidon-workflow` (`.meta-skills/`) and `templates/` are a pair: the phase
  instructions name the templates they consume. Treating them as one context
  avoids a forced split with no code boundary.
- `operator-tooling` is a **runtime** dependency on an external checkout
  (`..\poseidon-agent`), so it is more coupled than the docs contexts.

## External services

- **Poseidon Agent** (local Python venv, `..\poseidon-agent\.venv`) — executes
  workflow phases — configured in `scripts/poseidon.ps1` via `POSEIDON_HOME`.
- **OpenCode CLI** — executor for every phase — configured in `config.yaml`
  (`executor: opencode` for architect and tester).
- **Herdr (`hc`)** — optional alternative executor — mentioned in
  `docs/HANDOFF.md` §15.4; not configured in `config.yaml`.

## Data stores

- None. No database, cache, or persisted state in the repo.
- `.poseidon/` holds local workflow logs and is git-ignored.
- Planned (not present): `%APPDATA%\bookmark-curator\bridge.json`,
  `native\com.bookmarkcurator.host.json`, Windows registry native-host key.

## Planned edges (not yet materialized)

From `docs/HANDOFF.md` §4: MCP client → `bmk mcp` → loopback WebSocket →
`bmk host` → Native Messaging → Chrome extension → `chrome.bookmarks`.
These are design intent, not observed dependencies; Phase 1a must treat them as
a proposal until the bridge context exists.
