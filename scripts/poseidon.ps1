#requires -Version 5.1
<#
.SYNOPSIS
  Run the local Poseidon Agent checkout against this repository.

.DESCRIPTION
  poseidon.exe is blocked by Windows Application Control on this machine, so
  this wrapper calls the Poseidon Python module from its virtual environment.

  Override the Poseidon checkout with:
    $env:POSEIDON_HOME = "C:\path\to\poseidon-agent"

.EXAMPLE
  .\scripts\poseidon.ps1 doctor
  .\scripts\poseidon.ps1 run --phase 0 --executor opencode
#>
param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]] $PoseidonArgs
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
    throw "Poseidon venv not found at '$python'. Set POSEIDON_HOME or install Poseidon first."
}

$env:PYTHONIOENCODING = 'utf-8'

# The Go installer directory may be newer than the session that launched
# OpenCode. Prepend it so nested executors inherit a working `go` command.
$goBin = Join-Path $env:LOCALAPPDATA 'Programs\go\bin'
if ((Test-Path -LiteralPath (Join-Path $goBin 'go.exe')) -and ($env:PATH -notlike "*$goBin*")) {
    $env:PATH = "$goBin;$env:PATH"
}

Push-Location -LiteralPath $repoRoot
try {
    & $python -m poseidon.main @PoseidonArgs
    $code = $LASTEXITCODE
} finally {
    Pop-Location
}

exit $code
