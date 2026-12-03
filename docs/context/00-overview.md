# Repository Overview

> Phase 0 (context-bootstrap 0.1.0) — mapped 2026-12-03.
> This is a **greenfield** repository: the map records the empty baseline plus the
> architecture declared in `docs/HANDOFF.md`, not code that exists.

## Stack

### Observed (present in the repo)
- Language(s): none. No `.go`, `.ts`, `.js`, `.py` source files.
- Frameworks: none. No `go.mod`, `package.json`, `wxt.config.*`, `vite.config.*`.
- Package manager: none configured.
- Automation: PowerShell (`scripts/poseidon.ps1`), Poseidon Agent workflow.

### Planned (declared in `docs/HANDOFF.md`, not yet scaffolded)
- Go single binary `bmk` with roles `mcp`, `host`, `register`, `unregister`, `doctor`.
- TypeScript + WXT Chrome MV3 extension.
- `api/bridge.schema.json` as the extension↔host contract.
- Local files under `%APPDATA%\bookmark-curator\`.
- Go toolchain 1.27.4 and Node 22.22.3 reported available on the machine; no
  repository-level version pin exists yet.

## Bounded contexts

| # | Context | Path | Purpose |
|---|---------|------|---------|
| 1 | `product-docs` | `docs/`, `README.md`, `LICENSE`, `NOTICE` | Product brief, closed decisions, backlog, licensing. |
| 2 | `poseidon-workflow` | `.meta-skills/`, `templates/` | Phase instructions and spec/report templates that drive the SDD workflow. |
| 3 | `operator-tooling` | `scripts/`, `config.yaml`, `.poseidon/` | Local wrapper that runs the Poseidon Agent against this repo. |

Planned contexts (no files yet, from the product brief — listed for Phase 1
orientation only): bridge/transport, bookmark read model, organizer engine,
extension UI, distribution.

## Global commands

- Install: none (no manifest).
- Test: none (no test suite, no test runner).
- Lint: none (no linter config).
- Doctor: `.\scripts\poseidon.ps1 doctor` (needs the external Poseidon venv).
- Status: `.\scripts\poseidon.ps1 status`.

## Phase 0 status

- [x] Reconnaissance
- [x] Contexts detected (3)
- [x] Per-context documentation
- [x] Dependency map
- [x] Risk register

## Handoff → Phase 1

Mandatory reading for `01-sdd-spec-writer`:
- `docs/context/00-overview.md`
- `docs/context/01-dependency-map.md`
- `docs/context/<user-story-context>.md` — for US-001 the story will create a new
  `bridge` context that does not exist yet; use `00-overview.md` + `docs/HANDOFF.md`
  until that context is scaffolded.

Repository sources of truth: `docs/HANDOFF.md` (closed decisions, safety rules),
`docs/BACKLOG.md` (candidate stories), `AGENTS.md` (workflow and non-negotiables).
