# E2E vertical slice for US-002 (spec section 6).
# Builds the extension, registers the host, and verifies ping works.
# Run from repo root: powershell -NoProfile -ExecutionPolicy Bypass -File scripts/e2e-us002.ps1
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$repoRoot = Split-Path -Parent $PSScriptRoot
$extDir = Join-Path $repoRoot 'apps\extension'
$goBin = Join-Path $env:LOCALAPPDATA 'Programs\go\bin'
if (Test-Path $goBin) { $env:PATH = "$goBin;$env:PATH" }

$script:work = Join-Path $env:TEMP ("bmk-e2e-us002-" + [guid]::NewGuid().ToString('N'))
$script:checks = 0
$script:exitCode = 0

$extensionId = 'abcdefghijklmnopabcdefghijklmnop'

function Invoke-Bmk {
    param([string[]]$CommandArgs)
    $outFile = Join-Path $script:work 'stdout.txt'
    $errFile = Join-Path $script:work 'stderr.txt'
    $args = "run ./cmd/bmk " + ($CommandArgs -join ' ')
    $process = Start-Process -FilePath 'cmd.exe' -ArgumentList "/c", "`"$env:LOCALAPPDATA\Programs\go\bin\go.exe`" $args" `
        -NoNewWindow -Wait -PassThru -RedirectStandardOutput $outFile -RedirectStandardError $errFile -WorkingDirectory $repoRoot
    $script:exitCode = $process.ExitCode
    $script:stdOut = Get-Content $outFile -Raw -ErrorAction SilentlyContinue
    $script:stdErr = Get-Content $errFile -Raw -ErrorAction SilentlyContinue
    if ($null -eq $script:stdOut) { $script:stdOut = '' }
    if ($null -eq $script:stdErr) { $script:stdErr = '' }
}

function Assert-True {
    param([bool]$Condition, [string]$Message)
    if (-not $Condition) { throw "assertion failed: $Message" }
    $script:checks++
    Write-Host "ok $script:checks - $Message"
}

New-Item -ItemType Directory -Path $script:work -Force | Out-Null

try {
    Push-Location $repoRoot
    try {
        # Build extension
        Push-Location $extDir
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
        Pop-Location

        # Register host
        $env:BOOKMARK_CURATOR_APPDATA = Join-Path $script:work 'appdata'
        Invoke-Bmk @('register', '--extension-id', $extensionId)
        Assert-True ($script:exitCode -eq 0) 'bmk register exits 0'

        # Verify manifest exists
        $manifest = Join-Path $env:BOOKMARK_CURATOR_APPDATA 'bookmark-curator\native\com.bookmarkcurator.host.json'
        Assert-True (Test-Path $manifest) 'manifest file exists after register'

        # Test host ping directly (T-4) - use go run for host subcommand
        $input = '{"id":"req-1","type":"request","method":"ping","params":{}}'
        $inputBytes = [System.Text.Encoding]::UTF8.GetBytes($input)
        $lenBuf = [System.BitConverter]::GetBytes([uint32]$inputBytes.Length)
        $stdin = [System.IO.MemoryStream]::new($lenBuf + $inputBytes)
        $stdout = [System.IO.MemoryStream]::new()

        $proc = Start-Process -FilePath 'cmd.exe' -ArgumentList "/c", "`"$env:LOCALAPPDATA\Programs\go\bin\go.exe`" run ./cmd/bmk host" `
            -NoNewWindow -RedirectStandardInput $stdin -RedirectStandardOutput $stdout -PassThru -WorkingDirectory $repoRoot
        $proc.WaitForExit(2000)
        Assert-True ($proc.ExitCode -eq 0) 'bmk host exits 0 on stdin close (T-4)'

        $stdout.Position = 0
        $respLenBuf = [byte[]]::new(4)
        $stdout.Read($respLenBuf, 0, 4) | Out-Null
        $respLen = [System.BitConverter]::ToUInt32($respLenBuf, 0)
        $respBuf = [byte[]]::new($respLen)
        $stdout.Read($respBuf, 0, $respLen) | Out-Null
        $resp = [System.Text.Encoding]::UTF8.GetString($respBuf) | ConvertFrom-Json
        Assert-True ($resp.id -eq 'req-1') 'host ping response has correct id'
        Assert-True ($resp.type -eq 'response') 'host ping response type is response'
        Assert-True ($resp.result.extensionVersion -eq '0.1.0') 'host ping returns extensionVersion 0.1.0'

        Write-Host "E2E US-002: PASS ($script:checks checks)"
        exit 0
    } finally {
        Pop-Location
    }
} catch {
    Write-Host "E2E US-002: FAIL - $($_.Exception.Message)"
    exit 1
} finally {
    # Cleanup
    $env:BOOKMARK_CURATOR_APPDATA = Join-Path $script:work 'appdata'
    Start-Process -FilePath 'cmd.exe' -ArgumentList "/c", "`"$env:LOCALAPPDATA\Programs\go\bin\go.exe`" run ./cmd/bmk unregister" `
        -NoNewWindow -Wait -WorkingDirectory $repoRoot *> $null
    Remove-Item Env:\BOOKMARK_CURATOR_APPDATA -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $script:work -ErrorAction SilentlyContinue
}