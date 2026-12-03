# CONTEXT: product-docs

## Purpose
Holds the product brief, closed decisions, safety rules, candidate backlog, and
licensing for Bookmark Curator. It is the authoritative human-facing context.

## Responsibilities
- Define what the product is and is not.
- Record decisions the Navigator has closed (do not re-litigate).
- List candidate user stories and suggested ordering.
- Carry license and upstream attribution requirements.

## Public interface
- `docs/HANDOFF.md` — product, architecture intent, safety rules, risks, roadmap,
  and how to continue the Poseidon workflow.
- `docs/BACKLOG.md` — epics A–F and candidate stories US-001…US-017.
- `README.md` — public one-paragraph product statement and planned capabilities.
- `LICENSE` — MIT, Copyright © 2026 MrErov and contributors.
- `NOTICE` — upstream MIT attribution (`wickes1/chromium-bookmarks-mcp`) for
  three adapted patterns.

## Dependencies
- Internal: none at runtime; it describes the planned `bridge`, read-model,
  organizer, extension, and distribution contexts.
- External: none.

## Persistence / State
- N/A. Markdown and license files in git.

## Commands
- Build: `N/A`
- Test: `N/A`
- Run: `N/A`

## Gotchas / Observed tech debt
- README still says Phase 0 is pending while `.poseidon/phase0.log` exists.
- `docs/HANDOFF.md` has uncommitted local changes.
- `docs/HANDOFF.md` mixes Spanish prose with English product docs; it states the
  public docs should be English and the user conversation Spanish.

## Last updated
2026-12-03 (skill 0.1.0)
