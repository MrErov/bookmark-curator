# AGENTS.md — Bookmark Curator

This repository is built with the **Poseidon Agent / Keel Nav** six-phase workflow.

## Read first

1. `docs/HANDOFF.md` — product, architecture, safety rules, and decisions already made.
2. `docs/BACKLOG.md` — epics and the suggested order of user stories.
3. `.meta-skills/` — the phase instructions. Do not edit them.
4. `templates/` — spec and report templates. Do not edit them.

## Workflow rules

- Follow the phase order: **0 Context → 1a Spec → 1b Goldfish Audit → 2 TDD → 3 ODD → 4 Drift**.
- Do not write production code before the spec is `audited` or `approved`.
- One user story per spec. Keep it to **3–7 testable acceptance criteria**.
- Tests first. Never delete, skip, or weaken tests to make a build green.
- Do not change the `status`, `goldfish_audit`, or `drift_report` frontmatter yourself; Poseidon owns those transitions.

## Non-negotiable safety rules

- The organizer **never deletes bookmarks**. Doubtful items go to a pending folder; redundant items are marked, not removed.
- Every bulk operation requires a snapshot and a reviewable plan before applying it.
- Verify after applying: counts, unique URLs, IDs/GUIDs when available, and vanished nodes.
- Path addressing is canonical for users; Chrome IDs are internal.
- Never edit Chrome's on-disk bookmark files (`Bookmarks`, `AccountBookmarks`, `EncryptedAccountBookmarks2`).
- Keep README and docs explicit: **Bookmark Curator organizes Chrome bookmarks**; it is not a link saver, a read-later app, or a sync service.

## Efficient start

```powershell
# See docs/HANDOFF.md §15 for details
.\scripts\poseidon.ps1 doctor
.\scripts\poseidon.ps1 status

# Always pass --model: the global OpenCode config has an invalid default
# model, so `opencode run` without it fails. Pick a model from `opencode models`.
.\scripts\poseidon.ps1 run --phase 0 --executor opencode --model opencode/big-pickle
```

After each phase, check the artifact size. Poseidon overwrites the artifact with
the agent's final summary; recover the real file with
`.\scripts\recover-artifact.ps1 -Artifact specs/<US>.spec.md`.

Current state: Phase 0 complete, US-001 spec written and under Goldfish Audit. There is no production code yet.
