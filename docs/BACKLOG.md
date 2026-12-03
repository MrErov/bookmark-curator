# Backlog — Bookmark Curator

This is a **candidate backlog**, not a set of approved specs. The Navigator (project owner) must approve and split each story before Phase 1a.

Each story must fit in one bounded context, with 3–7 testable acceptance criteria. If a story lists more, split it.

## Epic A — Trustworthy local bridge (F1)

| ID | Candidate story | Main risk |
|----|-----------------|-----------|
| US-001 | Register and unregister the Native Messaging host for Chrome, idempotently, with a `doctor` check. | Windows registry, multi-browser paths, extension ID pinning. |
| US-002 | Extension opens a Native Messaging port and answers `ping` with its version; the host exits cleanly when the port closes. | MV3 service-worker lifecycle. |
| US-003 | Host exposes an authenticated loopback WebSocket, publishes `bridge.json` with an ephemeral port + token, and the MCP process verifies `ping`. | Token handling, stale files, port collisions. |

**Suggested first slice:** US-001. It is small, independently testable, and unblocks everything else.

Draft story for US-001 (Navigator must approve):

> As a Chrome user, I want `bmk register` to register the native host for the Bookmark Curator extension, so that the extension can start the local bridge without me editing registry keys or JSON manifests by hand.
>
> Out of scope: the WebSocket bridge, MCP tools, and the organizer.

## Epic B — Read model and export (F2)

| ID | Candidate story |
|----|-----------------|
| US-004 | Capture a canonical bookmark tree snapshot with stable counts and a schema version. |
| US-005 | List, get, and search bookmarks by path, title, URL, or folder. |
| US-006 | Export the tree to JSON and re-import it into an empty/selected scope without duplicating URLs. |

## Epic C — Safe organizer (F3)

| ID | Candidate story |
|----|-----------------|
| US-007 | Produce a reviewable organize plan (create folders, move, rename) without writing anything. |
| US-008 | Detect duplicates and unclassifiable bookmarks; route doubtful items to a pending folder and mark redundant ones without deleting. |
| US-009 | Show a before/after diff with counts, unique URLs, and operations so the user can approve or reject the plan. |

## Epic D — Apply, verify, undo (F4)

| ID | Candidate story |
|----|-----------------|
| US-010 | Apply an approved plan in order, stopping on the first error, with idempotent retries. |
| US-011 | Verify the resulting tree against the plan: counts, unique URLs, IDs/GUIDs, and vanished nodes. |
| US-012 | Undo the last plan by applying its inverse, or restore a snapshot if verification failed. |

## Epic E — Extension UX (F5)

| ID | Candidate story |
|----|-----------------|
| US-013 | Popup shows bridge status, extension version, host version, and a one-click way to open the setup docs. |
| US-014 | First-run onboarding explains permissions and how to load the unpacked extension. |

## Epic F — Distribution and community (F6)

| ID | Candidate story |
|----|-----------------|
| US-015 | Publish cross-platform Go binaries with GoReleaser and a working `npm` entry point. |
| US-016 | Publish the extension zip and a reproducible "load unpacked" guide. |
| US-017 | Add README, architecture, tool reference, demo, and MIT/NOTICE attribution. |

## Ordering notes

- Do **not** start Epic C before the read model (Epic B) is trustworthy.
- Do **not** start Epic D before the organizer plan format is stable.
- Write tools (create/update/move/delete) belong to Epic D, not Epic B; they need snapshot/verify semantics first.
- The Chrome Web Store is deliberately last: v1 ships as an unpacked extension plus npm.
