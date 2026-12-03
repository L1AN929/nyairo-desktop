<#
.SYNOPSIS
    Start the isolated Nyairo native candidate (ordinary user, no WSL, no production paths).

.DESCRIPTION
    This launcher is intentionally separate from the production install:
      · backend root and profile are selected explicitly or from the packaged payload;
      · LOCALAPPDATA, TEMP and the WebView2 cache are redirected under
        %LOCALAPPDATA%\NyairoNativeCandidate;
      · ports are moved off the production defaults (8642/3831/8766);
      · an isolated config.json selects runtime=native.

    Two backend modes are supported:

    1. Explicit backend (unchanged): pass -BackendRoot <prepared checkout>, or
       install with /BACKENDROOT=<path>. The checkout must already contain
       vendor\hermes\.venv\Scripts\python.exe and scripts\windows_runtime.py,
       unless -PrepareBackend is given.
    2. Packaged source (new): when the installer ships {app}\backend-src, the
       launcher copies that pinned source tree into its own user staging dir
       (%LOCALAPPDATA%\NyairoNativeCandidate\backend), resolves the bundled uv
       from {app}\toolchain\uv, and on first start runs the backend's own
       scripts\bootstrap_windows.ps1 to create the dependency venv and a neutral
       profile under the candidate data dir. It never calls WSL and never writes
       the real %LOCALAPPDATA%\nyairo profile. If that first preparation was
       interrupted after python.exe was created but before the pinned deps
       finished, the next start re-runs the idempotent `uv sync --frozen` (via the
       core bootstrap's -EnsureDeps switch) instead of trusting python.exe alone;
       a .nyairo-deps-complete marker records a finished sync so normal starts
       skip re-preparation.

    uv, downloaded Python and the uv cache all resolve under the candidate data
    dir; nothing is installed system-wide or into the app install directory.

.PARAMETER BackendRoot
    Prepared backend checkout. Defaults to <app>\backend-root.txt or <app>\backend.
    When neither is present but <app>\backend-src exists, the packaged source
    tree is staged and prepared automatically.

.PARAMETER Profile
    Dedicated native profile directory. Default: <candidate data>\profile, or
    <app>\profile-root.txt when the installer recorded one.

.PARAMETER DayRoot
    Dedicated native day root. Default: <candidate data>\day.

.PARAMETER PrepareBackend
    Force <BackendRoot>\scripts\bootstrap_windows.ps1 -Profile <Profile> to run even
    when the venv already exists (explicit backend mode).

.PARAMETER NoAutoPrepare
    Do not auto-run the packaged-source bootstrap on first start.

.PARAMETER NoStart
    Prepare config/environment and print the paths, but do not start the GUI.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File Start-Nyairo-Native-Candidate.ps1

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File Start-Nyairo-Native-Candidate.ps1 `
      -BackendRoot D:\nyairo-v092-core -Profile "$env:TEMP\nyairo-candidate\profile"
#>
param(
    [string]$BackendRoot = '',
    [string]$Profile = '',
    [string]$DayRoot = '',
    [int]$Port = 18642,
    [int]$DayPort = 13831,
    [int]$EditorPort = 18766,
    [switch]$PrepareBackend,
    [switch]$NoAutoPrepare,
    [switch]$NoStart
)

$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$exe = Join-Path $here 'nyairo-native-candidate.exe'
if (-not (Test-Path -LiteralPath $exe)) { throw "candidate exe missing: $exe" }

function Resolve-Abs([string]$label, [string]$value) {
    if (-not $value) { throw "$label is required (absolute Windows path)." }
    if (-not [System.IO.Path]::IsPathRooted($value)) { throw "$label must be absolute: $value" }
    return [System.IO.Path]::GetFullPath($value).TrimEnd('\', '/')
}

function Get-Sha256Hex([string]$path) {
    $stream = [System.IO.File]::OpenRead($path)
    try {
        $sha = [System.Security.Cryptography.SHA256]::Create()
        try { $hash = $sha.ComputeHash($stream) } finally { $sha.Dispose() }
        return (($hash | ForEach-Object { $_.ToString('x2') }) -join '')
    } finally { $stream.Dispose() }
}

function Read-Recorded([string]$name) {
    $p = Join-Path $here $name
    if (Test-Path -LiteralPath $p) { return (Get-Content -LiteralPath $p -Raw).Trim() }
    return ''
}

# Candidate data root is always the candidate's own directory. Resolve it before
# any LOCALAPPDATA override so the packaged-source staging is stable per user.
$userLocal = $env:LOCALAPPDATA
if (-not $userLocal) { $userLocal = Join-Path $env:USERPROFILE 'AppData\Local' }
$dataRoot = Join-Path $userLocal 'NyairoNativeCandidate'

# ── backend selection ────────────────────────────────────────────────────────
$bundledSrc = Join-Path $here 'backend-src'
$bundledUv = Join-Path $here 'toolchain\uv\uv.exe'
$sourceMode = $false

if (-not $BackendRoot) { $BackendRoot = Read-Recorded 'backend-root.txt' }
if (-not $BackendRoot -and (Test-Path -LiteralPath (Join-Path $here 'backend'))) {
    $BackendRoot = Join-Path $here 'backend'
}
if (-not $BackendRoot -and (Test-Path -LiteralPath (Join-Path $bundledSrc 'scripts\bootstrap_windows.ps1'))) {
    $sourceMode = $true
    $staging = Join-Path $dataRoot 'backend'
    $needCopy = $true
    $bundledMarker = Join-Path $bundledSrc '.candidate-payload.json'
    $stagedMarker = Join-Path $staging '.candidate-payload.json'
    if ((Test-Path -LiteralPath $stagedMarker) -and (Test-Path -LiteralPath $bundledMarker)) {
        try {
            $a = Get-Content -LiteralPath $bundledMarker -Raw | ConvertFrom-Json
            $b = Get-Content -LiteralPath $stagedMarker -Raw | ConvertFrom-Json
            if ($a.payloadId -and $b.payloadId -and ($a.payloadId -eq $b.payloadId)) { $needCopy = $false }
        } catch { }
    } elseif ((Test-Path -LiteralPath (Join-Path $staging 'scripts\bootstrap_windows.ps1')) -and -not (Test-Path -LiteralPath $bundledMarker)) {
        $needCopy = $false
    }
    if ($needCopy) {
        Write-Host "[candidate] staging packaged source -> $staging"
        New-Item -ItemType Directory -Force -Path $staging | Out-Null
        $rc = Start-Process -FilePath 'robocopy.exe' -PassThru -Wait -ArgumentList @(
            ('"{0}"' -f $bundledSrc), ('"{0}"' -f $staging), '/E', '/IS', '/IT',
            '/XD', '.git', '.venv', '__pycache__', '.pytest_cache', '.mypy_cache',
            '.ruff_cache', 'tests', 'node_modules', '.agents',
            '/XF', '.candidate-payload.json', '*.pyc', '*.log', '*.zip', '*.tar', '*.tar.gz', '*.7z',
            'Thumbs.db', '.DS_Store',
            '/NFL', '/NDL', '/NJH', '/NJS', '/NP'
        )
        if ($rc.ExitCode -ge 8) { throw "staging copy failed (robocopy $($rc.ExitCode))" }
        if (Test-Path -LiteralPath $bundledMarker) {
            Copy-Item -LiteralPath $bundledMarker -Destination $stagedMarker -Force
        }
    }
    $BackendRoot = $staging
}
if (-not $BackendRoot) {
    throw ("No native backend selected. Install a candidate that ships backend-src, " +
        "install with /BACKENDROOT=<prepared checkout>, or pass -BackendRoot.")
}
$BackendRoot = Resolve-Abs 'BackendRoot' $BackendRoot

# ── profile / day root ───────────────────────────────────────────────────────
if (-not $Profile) { $Profile = Read-Recorded 'profile-root.txt' }
if (-not $Profile) { $Profile = Join-Path $dataRoot 'profile' }
if (-not $DayRoot) { $DayRoot = Join-Path $dataRoot 'day' }
$Profile = Resolve-Abs 'Profile' $Profile
$DayRoot = Resolve-Abs 'DayRoot' $DayRoot
if ($Profile -eq $BackendRoot -or $Profile.StartsWith($BackendRoot + '\')) {
    throw "Profile must live outside BackendRoot: $Profile"
}

# ── candidate-local toolchain (uv / Python / cache) ──────────────────────────
$toolchainRoot = Join-Path $dataRoot 'toolchain'
$uvDir = Join-Path $toolchainRoot 'uv'
$uvExe = Join-Path $uvDir 'uv.exe'
if (Test-Path -LiteralPath $bundledUv) {
    $needUv = $true
    if (Test-Path -LiteralPath $uvExe) {
        $a = (Get-Sha256Hex $bundledUv)
        $b = (Get-Sha256Hex $uvExe)
        if ($a -eq $b) { $needUv = $false }
    }
    $licDir = Join-Path $here 'toolchain\uv\licenses'
    $licDest = Join-Path $uvDir 'licenses'
    $needLic = (Test-Path -LiteralPath $licDir) -and -not (Test-Path -LiteralPath (Join-Path $licDest 'LICENSE-MIT'))
    if ($needUv -or $needLic) {
        New-Item -ItemType Directory -Force -Path $uvDir | Out-Null
        if ($needUv) { Copy-Item -LiteralPath $bundledUv -Destination $uvExe -Force }
        if ($needLic) {
            if (Test-Path -LiteralPath $licDest) { Remove-Item -LiteralPath $licDest -Recurse -Force }
            Copy-Item -LiteralPath $licDir -Destination $licDest -Recurse -Force
        }
    }
}
$uvPythonDir = Join-Path $dataRoot 'uv\python'
$uvCacheDir = Join-Path $dataRoot 'uv\cache'
$uvToolDir = Join-Path $dataRoot 'uv\tools'
$uvBinDir = Join-Path $dataRoot 'uv\bin'
New-Item -ItemType Directory -Force -Path $uvPythonDir, $uvCacheDir, $uvToolDir, $uvBinDir | Out-Null

# Candidate-local temp/log dirs. Bootstrap's own temp logs land here, never in
# the roaming/real user temp tree.
$tempDir = Join-Path $dataRoot 'temp'
$logDir = Join-Path $dataRoot 'logs'
New-Item -ItemType Directory -Force -Path $tempDir, $logDir | Out-Null
$env:TMP = $tempDir
$env:TEMP = $tempDir

# Resolve the real uv, then expose a uv.cmd shim. uv writes progress to stderr;
# Windows PowerShell 5.1 promotes native stderr to a terminating error when the
# core bootstrap runs with $ErrorActionPreference = 'Stop'. Redirecting uv's
# stderr at the cmd.exe layer keeps the upstream bootstrap unchanged while still
# using the real bundled 0.11.6 binary.
$realUv = ''
if (Test-Path -LiteralPath $uvExe) {
    $realUv = $uvExe
} else {
    $c = Get-Command uv -ErrorAction SilentlyContinue
    if ($c -and $c.Source -and ($c.Source -notlike '*.cmd') -and ($c.Source -notlike '*.bat')) { $realUv = $c.Source }
}
if ($realUv) {
    $shimDir = Join-Path $toolchainRoot 'uvshim'
    New-Item -ItemType Directory -Force -Path $shimDir | Out-Null
    $uvStderrLog = Join-Path $logDir 'uv-stderr.log'
    $env:UV_STDERR_LOG = $uvStderrLog
    $shim = @"
@echo off
"$realUv" %* 2>>"$uvStderrLog"
exit /b %ERRORLEVEL%
"@
    Set-Content -LiteralPath (Join-Path $shimDir 'uv.cmd') -Value $shim -Encoding ASCII
    if (-not ($env:PATH.Split(';') -contains $shimDir)) { $env:PATH = $shimDir + ';' + $env:PATH }
    $env:UV_EXE = $realUv
}
$env:UV_PYTHON_INSTALL_DIR = $uvPythonDir
$env:UV_PYTHON_BIN_DIR = $uvBinDir
$env:UV_CACHE_DIR = $uvCacheDir
$env:UV_TOOL_DIR = $uvToolDir
$env:UV_TOOL_BIN_DIR = $uvBinDir
$env:UV_PYTHON = '3.13'
$env:UV_LINK_MODE = 'copy'

$venvPy = Join-Path $BackendRoot 'vendor\hermes\.venv\Scripts\python.exe'
# The core bootstrap writes this marker only after a pinned `uv sync --frozen`
# completes. A runnable python.exe alone (e.g. left behind by an interrupted first
# install) is not treated as "ready".
$depsMarker = Join-Path $BackendRoot 'vendor\hermes\.venv\.nyairo-deps-complete'
$runtime = Join-Path $BackendRoot 'scripts\windows_runtime.py'
$profileCfg = Join-Path $Profile 'chiyo\config.json'

# ── first-start preparation ──────────────────────────────────────────────────
$autoPrepare = $sourceMode -and (-not $NoAutoPrepare)
$needPrepare = $false
if ($PrepareBackend) {
    $needPrepare = $true
} elseif ($autoPrepare -and ((-not (Test-Path -LiteralPath $venvPy)) -or (-not (Test-Path -LiteralPath $profileCfg)) -or (-not (Test-Path -LiteralPath $depsMarker)))) {
    $needPrepare = $true
}

if ($needPrepare) {
    $bootstrap = Join-Path $BackendRoot 'scripts\bootstrap_windows.ps1'
    if (-not (Test-Path -LiteralPath $bootstrap)) { throw "bootstrap script missing: $bootstrap" }
    Write-Host "[candidate] first start: preparing dependencies and profile ..."
    Write-Host "[candidate] uv        : $uvExe"
    Write-Host "[candidate] python dir: $uvPythonDir"
    Write-Host "[candidate] cache dir : $uvCacheDir"
    $firstRunLog = Join-Path $logDir 'first-run.log'
    "[candidate] $(Get-Date -Format o) prepare backend=$BackendRoot profile=$Profile" |
        Out-File -LiteralPath $firstRunLog -Append -Encoding UTF8
    # Run the upstream bootstrap without letting its native stderr terminate the
    # launcher; the shim above keeps uv's progress out of PowerShell's error
    # stream, and this Continue window is a second guard.
    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    # Packaged auto-prepare always asks the core bootstrap to ensure the pinned
    # environment: this finishes a first install that was interrupted after
    # python.exe appeared but before the dependencies were fully synced.
    $bootArgs = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $bootstrap, '-Profile', $Profile)
    if ($sourceMode) { $bootArgs += '-EnsureDeps' }
    try {
        $bootOut = & powershell.exe @bootArgs 2>&1 | Out-String
        $bootCode = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $prevEap
    }
    $bootOut | Out-File -LiteralPath $firstRunLog -Append -Encoding UTF8
    Write-Host $bootOut
    if ($bootCode -ne 0) {
        throw "bootstrap_windows.ps1 failed (see $firstRunLog and $tempDir\nyairo-native-*.log)."
    }
}

foreach ($p in @($venvPy, $runtime)) {
    if (-not (Test-Path -LiteralPath $p)) {
        $hint = if ($sourceMode) { 'Reinstall the candidate or delete the staging dir and retry.' } else { 'Run -PrepareBackend, or install with a prepared -BackendRoot.' }
        throw "Native backend material missing: $p . $hint"
    }
}

# Prove the prepared material before handing off to the desktop shell. The
# doctor reads the profile itself; we only surface its JSON summary.
$doctorOut = & $venvPy -X utf8 $runtime doctor --profile $Profile 2>&1
$doctorCode = $LASTEXITCODE
$doctorJson = $null
try { $doctorJson = ($doctorOut | Out-String | ConvertFrom-Json) } catch { }
if ($doctorCode -ne 0 -or -not $doctorJson -or -not $doctorJson.ok) {
    Write-Host ($doctorOut | Out-String)
    throw "native doctor reported the backend is not ready (profile=$Profile)."
}
Write-Host ("[candidate] doctor ok: port={0} python={1}" -f $doctorJson.gateway.port, $doctorJson.python_version)

# Isolated app data / WebView2 cache (never %LOCALAPPDATA%\nyairo).
$appData = Join-Path $dataRoot 'appdata'
New-Item -ItemType Directory -Force -Path (Join-Path $appData 'nyairo') | Out-Null

$cfg = [ordered]@{
    distro             = ''
    root               = $BackendRoot
    profile            = $Profile
    port               = $Port
    day_root           = $DayRoot
    day_port           = $DayPort
    editor_port        = $EditorPort
    close_to_tray      = $false
    auto_start_gateway = $true
    runtime            = 'native'
}
$cfgPath = Join-Path $appData 'nyairo\config.json'
$cfg | ConvertTo-Json | Set-Content -LiteralPath $cfgPath -Encoding UTF8

$env:LOCALAPPDATA = $appData
$env:TMP = $tempDir
$env:TEMP = $tempDir
$env:NYAIRO_RUNTIME = 'native'
$env:NYAIRO_ROOT = $BackendRoot
$env:NYAIRO_PROFILE = $Profile
$env:NYAIRO_DAY_ROOT = $DayRoot

Write-Host "[candidate] mode    : $(if ($sourceMode) { 'packaged-source' } else { 'explicit-backend' })"
Write-Host "[candidate] backend : $BackendRoot"
Write-Host "[candidate] profile : $Profile"
Write-Host "[candidate] day root: $DayRoot"
Write-Host "[candidate] appdata : $appData"
Write-Host "[candidate] logs    : $logDir"
Write-Host "[candidate] ports   : gateway=$Port day=$DayPort editor=$EditorPort"
Write-Host "[candidate] config  : $cfgPath"

# The native day/world/body/supply owners ship with this candidate. The desktop
# initialises and starts nyairo_day under the isolated day root when the world
# entry is first used. Frozen legacy profiles can be bound through the Day adopt command.
Write-Host '[candidate] note    : native day/world/body/supply included; see README-CANDIDATE.txt for binding a frozen v0.9.2 profile.'

if ($NoStart) { exit 0 }

$proc = Start-Process -FilePath $exe -PassThru
$proc.Id | Set-Content -LiteralPath (Join-Path $dataRoot 'launcher.pid') -Encoding ASCII
Write-Host "[candidate] started : pid=$($proc.Id)"
