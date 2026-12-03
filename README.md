# Bookmark Curator

**Bookmark Curator is a local-first Chrome bookmark organizer that AI agents can drive over MCP.**

A curator selects, organizes, and preserves. That is the whole product: an agent reads your bookmark tree, searches it, and proposes a reorganization, but nothing is applied until you review a plan, a snapshot is taken, and the result is verified. **The organizer never deletes a bookmark.**

> **Status: greenfield.** This repository contains the product brief, the Backlog, and the Poseidon / Keel Nav workflow. Implementation starts with Phase 0.

## Planned capabilities (v1)

- **Safe organizer** — plan → apply → verify → undo. Doubtful items go to a pending folder; redundant items are marked, not removed.
- **Local-only bridge** — bookmark data stays in Chrome and on your machine. No cloud, no telemetry.
- **One MCP server, any harness** — `bmk mcp` speaks MCP over stdio, so Claude Code, Codex, OpenCode, Cursor, or any MCP client can organize bookmarks with the same tools.
- **Chrome extension** — Native Messaging bridge to a single Go binary, so no open HTTP port and no cloud account.

## Documentation

- [Project handoff and decisions](docs/HANDOFF.md)
- [Backlog and suggested story order](docs/BACKLOG.md)

## License

MIT. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
