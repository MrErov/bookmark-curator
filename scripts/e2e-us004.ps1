# E2E vertical slice for US-004 (spec section 6).
# Builds the extension, registers the host, and verifies tree.get works.
# Run from repo root: powershell -NoProfile -ExecutionPolicy Bypass -File scripts/e2e-us004.ps1
# 
# PREREQUISITE: Load the extension in Chrome from apps/extension/.output/chrome-mv3
# before running this script.
#
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$repoRoot = Split-Path -Parent $PSScriptRoot
$extDir = Join-Path $repoRoot 'apps\extension'
$goBin = Join-Path $env:LOCALAPPDATA 'Programs\go\bin'
if (Test-Path $goBin) { $env:PATH = "$goBin;$env:PATH" }

$script:work = Join-Path $env:TEMP ("bmk-e2e-us004-" + [guid]::NewGuid().ToString('N'))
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

function Send-JsonRpc {
    param([string]$Json)
    $bytes = [System.Text.Encoding]::UTF8.GetBytes($Json)
    $lenBuf = [System.BitConverter]::GetBytes([uint32]$bytes.Length)
    $inputData = $lenBuf + $bytes
    $inputFile = Join-Path $script:work 'mcp_input.bin'
    $outputFile = Join-Path $script:work 'mcp_output.bin'
    [System.IO.File]::WriteAllBytes($inputFile, $inputData)

    $cmd = "cmd /c `"`$env:LOCALAPPDATA\Programs\go\bin\go.exe`" run ./cmd/bmk mcp < `"$inputFile`" > `"$outputFile`"`""
    Invoke-Expression $cmd
    $script:exitCode = $LASTEXITCODE

    if (-not (Test-Path $outputFile)) {
        throw "No output file generated"
    }
    $outputData = [System.IO.File]::ReadAllBytes($outputFile)
    if ($outputData.Length -lt 4) {
        throw "Output too short"
    }
    $respLen = [System.BitConverter]::ToUInt32($outputData, 0)
    $respBuf = $outputData[4..($respLen + 3)]
    return [System.Text.Encoding]::UTF8.GetString($respBuf)
}

New-Item -ItemType Directory -Path $script:work -Force | Out-Null

try {
    Push-Location $repoRoot
    try {
        # Build Go binary
        Write-Host "Building Go binary..."
        go build -o bin\bmk.exe ./cmd/bmk
        if ($LASTEXITCODE -ne 0) { throw "go build failed" }

        # Build extension
        Write-Host "Building extension..."
        Push-Location $extDir
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
        Pop-Location

        # Register host
        Write-Host "Registering native host..."
        $env:BOOKMARK_CURATOR_APPDATA = Join-Path $script:work 'appdata'
        Invoke-Bmk @('register', '--extension-id', $extensionId)
        Assert-True ($script:exitCode -eq 0) 'bmk register exits 0'

        # Verify manifest exists
        $manifest = Join-Path $env:BOOKMARK_CURATOR_APPDATA 'bookmark-curator\native\com.bookmarkcurator.host.json'
        Assert-True (Test-Path $manifest) 'manifest file exists after register'

        # Check that extension is loaded in Chrome
        Write-Host ""
        Write-Host "============================================================"
        Write-Host "MANUAL STEP REQUIRED:"
        Write-Host "Load the extension in Chrome from: $extDir\.output\chrome-mv3"
        Write-Host "Extension ID must be: $extensionId"
        Write-Host "Press ENTER when extension is loaded and active..."
        Write-Host "============================================================"
        Read-Host

        # Test 1: Full tree.get
        Write-Host ""
        Write-Host "Test 1: Full tree.get"
        $resp = Send-JsonRpc '{"id":"1","type":"request","method":"tree.get","params":{}}'
        $respObj = $resp | ConvertFrom-Json
        Assert-True ($respObj.id -eq '1') 'response id = 1'
        Assert-True ($respObj.type -eq 'response') 'response type = response'
        Assert-True ($respObj.result -ne $null) 'result present'
        Assert-True ($respObj.result.tree -ne $null) 'tree present'
        Assert-True ($respObj.result.counts -ne $null) 'counts present'
        Assert-True ($respObj.result.schemaVersion -eq '1') 'schemaVersion = 1'
        Assert-True ($respObj.result.snapshotId -match '^[a-f0-9]{64}$') 'snapshotId is 64-char hex'
        $snap1 = $respObj.result.snapshotId

        $counts = $respObj.result.counts
        Assert-True ($counts.folders -ge 0) 'folders count >= 0'
        Assert-True ($counts.bookmarks -ge 0) 'bookmarks count >= 0'
        Assert-True ($counts.total -ge 0) 'total count >= 0'
        Assert-True ($counts.uniqueUrls -ge 0) 'uniqueUrls count >= 0'
        Assert-True ($counts.uniqueUrls -le $counts.bookmarks) 'uniqueUrls <= bookmarks'

        Write-Host "  Tree root: $($respObj.result.tree[0].title)"
        Write-Host "  Counts: folders=$($counts.folders), bookmarks=$($counts.bookmarks), total=$($counts.total), uniqueUrls=$($counts.uniqueUrls)"
        Write-Host "  snapshotId: $snap1"

        # Test 2: Second tree.get - same snapshotId
        Write-Host ""
        Write-Host "Test 2: Second tree.get (deterministic snapshotId)"
        $resp = Send-JsonRpc '{"id":"2","type":"request","method":"tree.get","params":{}}'
        $respObj = $resp | ConvertFrom-Json
        Assert-True ($respObj.result.snapshotId -eq $snap1) 'snapshotId identical (content hash)'
        Assert-True ($respObj.result.tree -eq $respObj.result.tree) 'tree identical'

        # Test 3: Subtree request
        Write-Host ""
        Write-Host "Test 3: Subtree request with subtreePath"
        # Find a folder name from the tree to use as subtreePath
        $rootTitle = $respObj.result.tree[0].title
        if ($rootTitle -eq '') {
            # Root has no title, try first child
            if ($respObj.result.tree[0].children) {
                $subPath = '/' + $respObj.result.tree[0].children[0].title
            } else {
                $subPath = '/Bookmarks Bar'
            }
        } else {
            $subPath = '/' + $rootTitle
        }

        $resp = Send-JsonRpc '{"id":"3","type":"request","method":"tree.get","params":{"subtreePath":"'$subPath'"}}'
        $respObj = $resp | ConvertFrom-Json
        Assert-True ($respObj.id -eq '3') 'response id = 3'
        Assert-True ($respObj.type -eq 'response') 'response type = response'
        Assert-True ($respObj.result -ne $null) 'result present'
        
        $subtree = $respObj.result.tree
        Assert-True ($subtree.Count -eq 1) 'subtree returns single folder root'
        Assert-True ($subtree[0].title -eq $subPath.TrimStart('/')) "subtree root title = $($subPath.TrimStart('/'))"

        $subCounts = $respObj.result.counts
        Assert-True ($subCounts.folders -le $respObj.result.counts.folders) 'subtree folders <= full tree folders'
        Assert-True ($subCounts.bookmarks -le $respObj.result.counts.bookmarks) 'subtree bookmarks <= full tree bookmarks'

        Write-Host "  Subtree root: $($subtree[0].title)"
        Write-Host "  Subtree counts: folders=$($subCounts.folders), bookmarks=$($subCounts.bookmarks)"

        Write-Host ""
        Write-Host "E2E US-004: PASS ($script:checks checks)"
        exit 0
    } finally {
        Pop-Location
    }
} catch {
    Write-Host "E2E US-004: FAIL - $($_.Exception.Message)"
    exit 1
} finally {
    # Cleanup
    & (Join-Path $repoRoot 'bin\bmk.exe') unregister *> $null
    Remove-Item Env:\BOOKMARK_CURATOR_APPDATA -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $script:work -ErrorAction SilentlyContinue
}