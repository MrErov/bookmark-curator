# CONTEXT: operator-tooling

## Purpose
Runs the Poseidon Agent against this repository without using the blocked
`poseidon.exe`, and binds each workflow role to an executor.

## Responsibilities
- Launch the Poseidon Python module with the repo as working directory.
- Resolve the external Poseidon checkout or honor `POSEIDON_HOME`.
- Map workflow phases to executor roles.

## Public interface
- `scripts/poseidon.ps1` — wrapper accepting Poseidon arguments
  (`doctor`, `status`, `run --phase ...`); forwards to
  `python -m poseidon.main`.
- `config.yaml` — `version: 2`, `default_role: architect`, roles `architect` and
  `tester` both on `opencode`, plus `phase_roles` for `0`, `1a`, `1b`, `2`, `3`, `4`.

## Dependencies
- Internal: `poseidon-workflow` (the commands it serves).
- External: Poseidon Agent checkout at `..\poseidon-agent` (overridable via
  `POSEIDON_HOME`); OpenCode CLI; Herdr optional.

## Persistence / State
- `.poseidon/` — local logs (git-ignored); `phase0.log` is present.
- No secrets or credentials stored here.

## Commands
- Build: `N/A`
- Test: `N/A`
- Run doctor: `.\scripts\poseidon.ps1 doctor`
- Run status: `.\scripts\poseidon.ps1 status`
- Run a phase: `.\scripts\poseidon.ps1 run --phase 0 --executor opencode --model opencode/deepseek-v4.1-flash-free`

## Gotchas / Observed tech debt
- `poseidon.exe` is blocked by Windows Application Control; the wrapper exists
  because of that.
- `--model` must be passed explicitly on this machine per `docs/HANDOFF.md` §15.4.
- No version pin for the external Poseidon checkout; `POSEIDON_HOME` controls it.

## Last updated
2026-12-03 (skill 0.1.0)
