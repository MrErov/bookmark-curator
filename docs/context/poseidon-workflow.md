# CONTEXT: poseidon-workflow

## Purpose
Defines the six-phase SDD workflow the repository follows: context → spec →
goldfish audit → TDD → ODD → drift control. It governs how work is planned and
verified, not how the product behaves.

## Responsibilities
- Provide one instruction file per workflow phase.
- Provide reusable templates for specs, test plans, and drift reports.
- Enforce ordering and quality gates between phases.

## Public interface
- `.meta-skills/00-context-bootstrap.md` — Phase 0 mapping protocol (this run).
- `.meta-skills/01-sdd-spec-writer.md` — Phase 1a spec authoring.
- `.meta-skills/02-egm-goldfish-audit.md` — Phase 1b audit.
- `.meta-skills/03-tdd-cycle.md` — Phase 2 tests-first implementation.
- `.meta-skills/04-odd-vertical-slice.md` — Phase 3 vertical slice.
- `.meta-skills/05-drift-control.md` — Phase 4 drift check.
- `templates/spec.template.md`, `templates/test-plan.template.md`,
  `templates/drift-report.template.md`.

## Dependencies
- Internal: none.
- External: Poseidon Agent runner (`scripts/poseidon.ps1` → Python venv),
  OpenCode as executor.

## Persistence / State
- N/A. The phase state lives in spec frontmatter; Poseidon owns transitions.

## Commands
- Build: `N/A`
- Test: `N/A`
- Run: invoked through `.\scripts\poseidon.ps1 run ...` (see `operator-tooling`).

## Gotchas / Observed tech debt
- Skills and templates are vendored copies; `AGENTS.md` forbids editing them.
- Phase transitions (`status`, `goldfish_audit`, `drift_report`) are owned by
  Poseidon, so automated edits to those fields would conflict with the workflow.

## Last updated
2026-12-03 (skill 0.1.0)
