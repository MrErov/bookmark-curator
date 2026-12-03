# Risk Register

> Phase 0 — 2026-12-03. Evidence is structural only; no refactor proposals.

| ID | Context | Risk | Evidence | Severity |
|----|---------|------|----------|----------|
| R1 | repo | No production code or scaffold exists | tree depth 3 shows only docs, workflow, scripts; no `.go`/`.ts` files | high |
| R2 | repo | No dependency manifests, so no reproducible build | no `go.mod`, `package.json`, `wxt.config.*`, lockfile | high |
| R3 | repo | No test infrastructure or lint config | no test dirs, no `.test.*`, no linter/CI config | high |
| R4 | bridge (planned) | The contract source of truth does not exist yet | `api/bridge.schema.json` named in `docs/HANDOFF.md` §5.1 but absent | medium |
| R5 | bridge (planned) | Native-host registration is unproven on this machine | only a registry path is specified; no code, no test | medium |
| R6 | operator-tooling | Workflow depends on an external checkout | `scripts/poseidon.ps1` requires `..\poseidon-agent\.venv`; `poseidon.exe` blocked by Application Control | medium |
| R7 | operator-tooling | Executor model must be passed explicitly | `docs/HANDOFF.md` §15.4 says global OpenCode config drops the default model and `--model` is required | medium |
| R8 | product-docs | Documentation state may drift from repo state | `README.md` says "Phase 0 pending"; `.poseidon/phase0.log` exists; `docs/HANDOFF.md` has uncommitted changes | low |
| R9 | repo | `.gitignore` implies an `apps/extension/` layout that does not exist | rules `apps/extension/.output/`, `apps/extension/.wxt/` present, directory absent | low |

## Uncovered zones

- Everything outside `docs/`, `.meta-skills/`, `templates/`, `scripts/`, and root
  config files: there is no other code to cover.
- No CI, no release pipeline, no packaged artifact.

## Change hotspots

- Git history: 1 commit (`8cd3a71 chore: bootstrap ...`). No churn to rank.
- Uncommitted change: `docs/HANDOFF.md` (modified, not staged). Phase 0 did not
  touch it.
