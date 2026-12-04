#requires -Version 5.1
<#
.SYNOPSIS
  Recover a file written by an OpenCode agent from its local session database.

.DESCRIPTION
  Poseidon's simple executor saves the agent's final message over the phase
  artifact. When the agent wrote the real artifact with its own tools, that
  message is a short summary and the artifact is lost.

  This script reads the OpenCode SQLite database (opencode.db), finds the most
  recent write/edit of the given path, and prints or restores its content.

  Workaround until Poseidon stops overwriting artifacts produced by local CLI
  executors. See docs/HANDOFF.md §15.4.

.PARAMETER Artifact
  Path suffix to look for, e.g. specs/US-001.spec.md (case-insensitive).

.PARAMETER Destination
  Where to write the recovered content. Defaults to the artifact path itself,
  relative to the repository root.

.PARAMETER DryRun
  Print the content instead of writing it.

.EXAMPLE
  .\scripts\recover-artifact.ps1 -Artifact specs/US-001.spec.md
#>
param(
    [Parameter(Mandatory = $true)]
    [string] $Artifact,

    [string] $Destination,

    [switch] $DryRun
)

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
$poseidonHome = if ($env:POSEIDON_HOME) {
    $env:POSEIDON_HOME
} else {
    Join-Path (Split-Path -Parent $repoRoot) 'poseidon-agent'
}
$python = Join-Path $poseidonHome '.venv\Scripts\python.exe'
if (-not (Test-Path -LiteralPath $python)) {
    throw "Python not found at '$python'. Set POSEIDON_HOME."
}

$target = $Artifact.Replace('\', '/')
$dest = if ($Destination) { $Destination } else { Join-Path $repoRoot $Artifact }

$env:RECOVER_ARTIFACT = $target
$env:RECOVER_DEST = $dest
$env:RECOVER_DRY = if ($DryRun) { '1' } else { '0' }
$env:PYTHONIOENCODING = 'utf-8'

$script = @'
import json
import os
import sqlite3
import sys

db = os.path.expanduser("~/.local/share/opencode/opencode.db")
target = os.environ["RECOVER_ARTIFACT"].replace("\\", "/").lower()
dest = os.environ["RECOVER_DEST"]
dry = os.environ.get("RECOVER_DRY") == "1"

if not os.path.isfile(db):
    sys.exit(f"OpenCode database not found at {db}")

con = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
rows = con.execute(
    "SELECT session_id, data FROM part WHERE data LIKE ? ORDER BY time_created DESC",
    (f"%{os.path.basename(target)}%",),
).fetchall()

for session_id, data in rows:
    try:
        part = json.loads(data)
    except Exception:
        continue
    if part.get("type") != "tool":
        continue
    tool = part.get("tool")
    if tool not in ("write", "edit"):
        continue
    state = part.get("state") or {}
    args = state.get("input") or {}
    path = (args.get("filePath") or args.get("path") or "").replace("\\", "/").lower()
    if not path.endswith(target):
        continue
    content = args.get("content") if tool == "write" else args.get("newString")
    if not content:
        continue

    if dry:
        sys.stdout.write(content)
    else:
        parent = os.path.dirname(dest)
        if parent:
            os.makedirs(parent, exist_ok=True)
        with open(dest, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(content)
        print(f"Recovered {dest} ({len(content)} chars) from session {session_id}")
    sys.exit(0)

sys.exit(f"No write/edit found for '{target}' in {db}")
'@

$script | & $python -
exit $LASTEXITCODE
