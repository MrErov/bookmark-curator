# E2E vertical slice for US-001 (spec section 6).
# Builds the real bmk binary and drives register/doctor/unregister against the
# real HKCU native messaging key. Any pre-existing value is backed up and
# restored. Run from anywhere: powershell -NoProfile -ExecutionPolicy Bypass -File scripts/e2e-us001.ps1
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$repoRoot = Split-Path -Parent $PSScriptRoot
$script:hostKeyPath = 'Software\Google\Chrome\NativeMessagingHosts\com.bookmarkcurator.host'
$extensionId = 'abcdefghijklmnopabcdefghijklmnop'
$invalidIDLine = 'error: --extension-id must be 32 characters in a-p'

$goBin = Join-Path $env:LOCALAPPDATA 'Programs\go\bin'
if (Test-Path $goBin) { $env:PATH = "$goBin;$env:PATH" }

$script:work = Join-Path $env:TEMP ("bmk-e2e-us001-" + [guid]::NewGuid().ToString('N'))
$script:exe = Join-Path $script:work 'bmk.exe'
$script:checks = 0
$script:exitCode = 0
$script:stdOut = ''
$script:stdErr = ''
$previousAppData = $env:BOOKMARK_CURATOR_APPDATA

function Open-HostKey {
    $base = [Microsoft.Win32.RegistryKey]::OpenBaseKey(
        [Microsoft.Win32.RegistryHive]::CurrentUser,
        [Microsoft.Win32.RegistryView]::Registry32)
    try {
        return $base.OpenSubKey($script:hostKeyPath)
    } finally {
        $base.Dispose()
    }
}

function Get-HostKeyValue {
    $key = Open-HostKey
    if ($null -eq $key) { return $null }
    try {
        return [string]$key.GetValue('')
    } finally {
        $key.Dispose()
    }
}

function Invoke-Bmk {
    param([string[]]$CommandArgs)
    $outFile = Join-Path $script:work 'stdout.txt'
    $errFile = Join-Path $script:work 'stderr.txt'
    $process = Start-Process -FilePath $script:exe -ArgumentList $CommandArgs `
        -NoNewWindow -Wait -PassThru -RedirectStandardOutput $outFile -RedirectStandardError $errFile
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
$hadKey = $false
$oldValue = $null
$existingKey = Open-HostKey
if ($null -ne $existingKey) {
    $hadKey = $true
    $oldValue = [string]$existingKey.GetValue('')
    $existingKey.Dispose()
}

try {
    Push-Location $repoRoot
    try {
        go build -o $script:exe ./cmd/bmk
        if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    } finally {
        Pop-Location
    }

    $env:BOOKMARK_CURATOR_APPDATA = Join-Path $script:work 'appdata'
    $manifest = Join-Path $env:BOOKMARK_CURATOR_APPDATA 'bookmark-curator\native\com.bookmarkcurator.host.json'

    # 1. Invalid extension ID: exit 2, exact stderr, zero writes.
    Invoke-Bmk @('register', '--extension-id', 'bad')
    Assert-True ($script:exitCode -eq 2) 'invalid --extension-id exits 2'
    Assert-True ($script:stdErr -eq ($invalidIDLine + "`n")) 'invalid id prints the exact stderr line'
    Assert-True ($script:stdOut -eq '') 'invalid id prints nothing to stdout'
    Assert-True (-not (Test-Path $manifest)) 'invalid id writes no manifest'
    Assert-True ((Get-HostKeyValue) -eq $oldValue) 'invalid id leaves the registry untouched'

    # 2. Real registration: manifest contract + HKCU default value.
    Invoke-Bmk @('register', '--extension-id', $extensionId)
    Assert-True ($script:exitCode -eq 0) 'register exits 0'
    Assert-True (Test-Path $manifest) 'manifest file exists'

    $json = Get-Content $manifest -Raw | ConvertFrom-Json
    Assert-True ($json.name -eq 'com.bookmarkcurator.host') 'manifest name'
    Assert-True ($json.description -eq 'Bookmark Curator native host') 'manifest description'
    Assert-True ($json.type -eq 'stdio') 'manifest type is stdio'
    Assert-True ($json.path -ieq $script:exe) 'manifest path is the running executable'
    Assert-True ([IO.Path]::IsPathRooted($json.path)) 'manifest path is absolute'
    $origins = @($json.allowed_origins)
    Assert-True (($origins.Count -eq 1) -and
        ($origins[0] -eq "chrome-extension://$extensionId/")) 'allowed_origins has one origin with trailing slash'
    Assert-True ((Get-HostKeyValue) -ieq $manifest) 'HKCU default value equals the manifest path'

    # 3. Doctor agrees and a repeated register is idempotent.
    Invoke-Bmk @('doctor')
    Assert-True ($script:exitCode -eq 0) 'doctor exits 0 after register'
    Assert-True ($script:stdOut -eq "doctor: OK registered`n") 'doctor prints exactly doctor: OK registered'
    Assert-True ($script:stdErr -eq '') 'doctor writes nothing to stderr'

    $before = (Get-FileHash $manifest -Algorithm SHA256).Hash
    Invoke-Bmk @('register', '--extension-id', $extensionId)
    Assert-True ($script:exitCode -eq 0) 'second register exits 0'
    Assert-True (((Get-FileHash $manifest -Algorithm SHA256).Hash) -eq $before) 'manifest SHA-256 unchanged'
    Assert-True ((Get-HostKeyValue) -ieq $manifest) 'registry entry still points to the manifest'

    # 4. Unregister removes both, is idempotent, and doctor reports the gaps.
    Invoke-Bmk @('unregister')
    Assert-True ($script:exitCode -eq 0) 'unregister exits 0'
    Assert-True (-not (Test-Path $manifest)) 'unregister removes the manifest'
    Assert-True ($null -eq (Get-HostKeyValue)) 'unregister removes the registry entry'

    Invoke-Bmk @('unregister')
    Assert-True ($script:exitCode -eq 0) 'second unregister exits 0'

    Invoke-Bmk @('doctor')
    Assert-True ($script:exitCode -eq 1) 'doctor exits 1 when unregistered'
    $failLines = @($script:stdErr -split "`n" | Where-Object { $_ -ne '' })
    Assert-True (($failLines.Count -eq 2) -and
        ($failLines[0] -eq 'doctor: FAIL key-missing') -and
        ($failLines[1] -eq 'doctor: FAIL manifest-missing')) 'doctor lists key-missing then manifest-missing'

    Write-Host "E2E US-001: PASS ($script:checks checks)"
    exit 0
} catch {
    Write-Host "E2E US-001: FAIL - $($_.Exception.Message)"
    exit 1
} finally {
    if (Test-Path $script:exe) {
        & $script:exe unregister *> $null
    }
    if ($hadKey) {
        $base = [Microsoft.Win32.RegistryKey]::OpenBaseKey(
            [Microsoft.Win32.RegistryHive]::CurrentUser,
            [Microsoft.Win32.RegistryView]::Registry32)
        try {
            $key = $base.CreateSubKey($script:hostKeyPath)
            if ($null -ne $key) {
                if ($null -ne $oldValue) { $key.SetValue('', $oldValue) }
                $key.Dispose()
            }
        } finally {
            $base.Dispose()
        }
    }
    $env:BOOKMARK_CURATOR_APPDATA = $previousAppData
    Remove-Item -Recurse -Force $script:work -ErrorAction SilentlyContinue
}
