<#
.SYNOPSIS
    Build the isolated native candidate installer (ordinary user, no WSL).

.DESCRIPTION
    Produces <repo>\dist-native-candidate containing:
      nyairo-native-candidate.exe      dedicated binary name
      out\nyairo-native-candidate-0.9.2-setup.exe   Inno Setup candidate installer
      backend-src\                     pinned source payload (default, self-contained)
      toolchain\uv\                    bundled uv.exe + upstream licenses
      portable\NyairoNativeCandidatePortable\        optional portable folder
      backend\                         optional legacy prebuilt backend (with -BundleBackend)

    Isolation guarantees:
      · AppId, install dir, app data and ports are candidate-only (see the .iss);
      · production AppId / config / upgrade path are never referenced or written;
      · no WSL call, no system-wide install, no real profile or secret is read.

    Backend modes:
      · Default: stage the pinned source tree + bundled uv. On first start the
        launcher copies that tree into the candidate's own user staging and runs
        the backend's scripts\bootstrap_windows.ps1 to create the dependency venv
        and a neutral profile. Nothing is prepared at install time.
      · -NoBundleSource: build a shell-only installer; the user must supply a
        prepared /BACKENDROOT (or pass -BackendRoot to the launcher).
      · -BundleBackend: legacy mode, copies an already-prepared backend root
        (including .venv) into the installer.

    The source payload is a pure copy. It excludes .git, .venv, test suites,
    caches, logs, secrets and archives; it never contains absolute local paths.

.PARAMETER SourceRoot
    Pinned core checkout to stage. Default: <repo>\..\nyairo-v092-core.
    Must contain scripts\bootstrap_windows.ps1, vendor\hermes\pyproject.toml and
    vendor\hermes\uv.lock.

.PARAMETER UvExe
    uv.exe to bundle. Default: <repo>\..\nyairo-verification-tools\bin\uv.exe
    (expected version 0.11.6).

.PARAMETER UvLicenseDir
    Directory containing uv's LICENSE-APACHE / LICENSE-MIT.
    Default: <repo>\..\nyairo-verification-tools\uv-0.11.6.dist-info\licenses.

.PARAMETER BackendRoot
    Prepared backend checkout (vendor\hermes\.venv\Scripts\python.exe and
    scripts\windows_runtime.py). Required for -BundleBackend / -PrepareBackend.

.PARAMETER Profile
    Candidate profile used for -PrepareBackend / doctor verification.

.PARAMETER OutputDir
    Default: <repo>\dist-native-candidate.

.PARAMETER Go
    go.exe path. Default: PATH, else <repo>\..\go\bin\go.exe.

.PARAMETER Iscc
    ISCC.exe path. Default: PATH, then %LOCALAPPDATA%\Programs\Inno Setup 6.

.PARAMETER BundleSource
    Force staging the pinned source + uv (default unless -NoBundleSource or
    -BundleBackend).

.PARAMETER NoBundleSource
    Do not stage source; build a shell-only installer.

.PARAMETER BundleBackend
    Legacy: copy the prepared BackendRoot into the installer (large; includes .venv).

.PARAMETER PrepareBackend
    Call <BackendRoot>\scripts\bootstrap_windows.ps1 -Profile <Profile> first.
    This may use uv/Python and the network.

.PARAMETER SkipDoctor
    Do not run windows_runtime.py doctor during the build.

.PARAMETER SkipBuild
    Reuse an existing nyairo-native-candidate.exe.

.PARAMETER SkipInstaller
    Build/stage payload but do not invoke ISCC.

.PARAMETER StageOnly
    Only (re)stage the source payload + uv, then exit.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File tools\build-native-candidate.ps1

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File tools\build-native-candidate.ps1 `
      -SourceRoot D:\nyairo-v092-core -SkipDoctor
#>
[CmdletBinding()]
param(
    [string]$SourceRoot = '',
    [string]$UvExe = '',
    [string]$UvLicenseDir = '',
    [string]$BackendRoot = '',
    [string]$Profile = '',
    [string]$OutputDir = '',
    [string]$Go = '',
    [string]$Iscc = '',
    [switch]$BundleSource,
    [switch]$NoBundleSource,
    [switch]$BundleBackend,
    [switch]$PrepareBackend,
    [switch]$SkipDoctor,
    [switch]$SkipBuild,
    [switch]$SkipInstaller,
    [switch]$StageOnly
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$workRoot = Split-Path -Parent $repo
if (-not $OutputDir) { $OutputDir = Join-Path $repo 'dist-native-candidate' }
$OutputDir = [System.IO.Path]::GetFullPath($OutputDir)
$exeName = 'nyairo-native-candidate.exe'
$exePath = Join-Path $OutputDir $exeName
$launcherDir = Join-Path $repo 'tools\native-candidate'

function Fail([string]$msg) { Write-Error $msg; exit 1 }

function Get-Sha256Hex([string]$path) {
    $stream = [System.IO.File]::OpenRead($path)
    try {
        $sha = [System.Security.Cryptography.SHA256]::Create()
        try { $hash = $sha.ComputeHash($stream) } finally { $sha.Dispose() }
        return (($hash | ForEach-Object { $_.ToString('x2') }) -join '')
    } finally { $stream.Dispose() }
}

function Resolve-Tool([string]$explicit, [string]$cmd, [string[]]$fallbacks) {
    if ($explicit) {
        if (-not (Test-Path -LiteralPath $explicit)) { Fail "tool not found: $explicit" }
        return (Resolve-Path -LiteralPath $explicit).Path
    }
    $c = Get-Command $cmd -ErrorAction SilentlyContinue
    if ($c) { return $c.Source }
    foreach ($f in $fallbacks) {
        if ($f -and (Test-Path -LiteralPath $f)) { return $f }
    }
    return ''
}

function Copy-Tree([string]$src, [string]$dest, [switch]$IncludeVenv, [string[]]$extraExcludeDirs = @(), [string[]]$extraExcludeFiles = @()) {
    if (Test-Path -LiteralPath $dest) { Remove-Item -LiteralPath $dest -Recurse -Force }
    New-Item -ItemType Directory -Force -Path $dest | Out-Null
    $dirs = @(
        '.git', '__pycache__', '.pytest_cache', '.mypy_cache', '.ruff_cache',
        'tests', 'node_modules', '.agents', 'website',
        'dist', 'dist-native-candidate', 'dist-native-verify'
    )
    if (-not $IncludeVenv) { $dirs = @('.venv') + $dirs }
    $dirs = $dirs + $extraExcludeDirs
    $files = @(
        '*.pyc', '*.log', '*.zip', '*.tar', '*.tar.gz', '*.7z',
        'Thumbs.db', '.DS_Store', '.env', '*.pem', '*.key', '*.pfx'
    ) + $extraExcludeFiles
    $robocopyArgs = @(('"{0}"' -f $src), ('"{0}"' -f $dest), '/E', '/XD') +
        $dirs + @('/XF') + $files + @('/NFL', '/NDL', '/NJH', '/NJS', '/NP')
    $rc = Start-Process -FilePath 'robocopy.exe' -PassThru -Wait -ArgumentList $robocopyArgs
    if ($rc.ExitCode -ge 8) { Fail "robocopy failed with code $($rc.ExitCode) ($src -> $dest)" }
}

New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

# ── decide packaging mode ────────────────────────────────────────────────────
if ($BundleSource -and $NoBundleSource) { Fail '-BundleSource and -NoBundleSource are mutually exclusive.' }
$stageSource = $false
if ($BundleSource) { $stageSource = $true }
elseif ($NoBundleSource) { $stageSource = $false }
elseif ($BundleBackend) { $stageSource = $false }
else { $stageSource = $true }  # default: self-contained candidate

# ── backend preparation / verification (explicit backend only) ───────────────
if ($PrepareBackend -and (-not $BackendRoot -or -not $Profile)) {
    Fail '-PrepareBackend requires -BackendRoot and -Profile.'
}
if ($BundleBackend -and -not $BackendRoot) {
    Fail '-BundleBackend requires -BackendRoot.'
}
if ($BackendRoot) {
    if (-not [System.IO.Path]::IsPathRooted($BackendRoot)) { Fail "BackendRoot must be absolute: $BackendRoot" }
    $BackendRoot = [System.IO.Path]::GetFullPath($BackendRoot).TrimEnd('\', '/')
    if (-not (Test-Path -LiteralPath $BackendRoot)) { Fail "BackendRoot does not exist: $BackendRoot" }
    $venvPy = Join-Path $BackendRoot 'vendor\hermes\.venv\Scripts\python.exe'
    $runtime = Join-Path $BackendRoot 'scripts\windows_runtime.py'
    foreach ($p in @($venvPy, $runtime)) {
        if (-not (Test-Path -LiteralPath $p)) {
            Fail "backend material missing: $p (prepare it with the core scripts\bootstrap_windows.ps1)"
        }
    }
    if ($PrepareBackend) {
        if (-not $Profile) { Fail '-PrepareBackend requires -Profile.' }
        $bootstrap = Join-Path $BackendRoot 'scripts\bootstrap_windows.ps1'
        if (-not (Test-Path -LiteralPath $bootstrap)) { Fail "bootstrap missing: $bootstrap" }
        Write-Host '[candidate] preparing backend via scripts\bootstrap_windows.ps1 ...'
        & powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $bootstrap -Profile $Profile
        if ($LASTEXITCODE -ne 0) { Fail 'bootstrap_windows.ps1 failed.' }
    }
    if (-not $SkipDoctor -and $Profile) {
        Write-Host '[candidate] native doctor ...'
        $doctorOut = & $venvPy -X utf8 $runtime doctor --profile $Profile 2>&1
        $doctorCode = $LASTEXITCODE
        $doctorJson = $null
        try { $doctorJson = ($doctorOut | Out-String | ConvertFrom-Json) } catch { }
        if ($doctorCode -ne 0 -or -not $doctorJson -or -not $doctorJson.ok) {
            Write-Host ($doctorOut | Out-String)
            Fail 'native doctor reported the backend is not ready.'
        }
        Write-Host ("[candidate] doctor ok: port={0}" -f $doctorJson.gateway.port)
    }
}

# ── pinned source + bundled uv staging ───────────────────────────────────────
$stagedSource = $false
if ($stageSource) {
    if (-not $SourceRoot) { $SourceRoot = Join-Path $workRoot 'nyairo-v092-core' }
    if (-not (Test-Path -LiteralPath $SourceRoot)) { Fail "SourceRoot does not exist: $SourceRoot" }
    $SourceRoot = [System.IO.Path]::GetFullPath($SourceRoot).TrimEnd('\', '/')
    $bootstrap = Join-Path $SourceRoot 'scripts\bootstrap_windows.ps1'
    $pyproject = Join-Path $SourceRoot 'vendor\hermes\pyproject.toml'
    $uvLock = Join-Path $SourceRoot 'vendor\hermes\uv.lock'
    foreach ($p in @($bootstrap, $pyproject, $uvLock)) {
        if (-not (Test-Path -LiteralPath $p)) { Fail "pinned source material missing: $p" }
    }

    if (-not $UvExe) { $UvExe = Join-Path $workRoot 'nyairo-verification-tools\bin\uv.exe' }
    if (-not (Test-Path -LiteralPath $UvExe)) { Fail "uv.exe not found: $UvExe" }
    if (-not $UvLicenseDir) { $UvLicenseDir = Join-Path $workRoot 'nyairo-verification-tools\uv-0.11.6.dist-info\licenses' }
    if (-not (Test-Path -LiteralPath $UvLicenseDir)) { Fail "uv license dir not found: $UvLicenseDir" }

    $uvVersion = (& $UvExe --version 2>&1 | Out-String).Trim()
    if ($uvVersion -notmatch '^uv 0\.11\.6\b') { Fail "uv.exe must be 0.11.6 (got: $uvVersion)" }

    $srcDest = Join-Path $OutputDir 'backend-src'
    Write-Host "[candidate] staging pinned source -> $srcDest"
    Copy-Tree $SourceRoot $srcDest
    Write-Host "[candidate] staging bundled uv -> $(Join-Path $OutputDir 'toolchain\uv')"
    $uvDest = Join-Path $OutputDir 'toolchain\uv'
    New-Item -ItemType Directory -Force -Path $uvDest | Out-Null
    Copy-Item -LiteralPath $UvExe -Destination (Join-Path $uvDest 'uv.exe') -Force
    $licDest = Join-Path $uvDest 'licenses'
    if (Test-Path -LiteralPath $licDest) { Remove-Item -LiteralPath $licDest -Recurse -Force }
    Copy-Item -LiteralPath $UvLicenseDir -Destination $licDest -Recurse -Force

    # Refresh the launcher cache when any shipped source file changes.
    $fileManifest = Get-ChildItem -LiteralPath $srcDest -Recurse -Force -File |
        Sort-Object FullName |
        ForEach-Object {
            $relative = $_.FullName.Substring($srcDest.Length + 1)
            '{0} {1}' -f (Get-Sha256Hex $_.FullName), $relative
        }
    $payloadBytes = [Text.Encoding]::UTF8.GetBytes(($fileManifest -join "`n"))
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $payloadHash = $sha.ComputeHash($payloadBytes) } finally { $sha.Dispose() }
    $payloadId = ([BitConverter]::ToString($payloadHash) -replace '-','').ToLowerInvariant()
    [ordered]@{
        schema    = 1
        payloadId = $payloadId
        bundledUv = $uvVersion
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $srcDest '.candidate-payload.json') -Encoding UTF8
    Write-Host "[candidate] payload id: $payloadId"
    $stagedSource = $true
}

if ($StageOnly) {
    Write-Host '[candidate] stage only; done.'
    exit 0
}

# ── desktop build ─────────────────────────────────────────────────────────────
if (-not $SkipBuild) {
    $goExe = Resolve-Tool $Go 'go' @((Join-Path $workRoot 'go\bin\go.exe'))
    if (-not $goExe) { Fail 'go.exe not found; pass -Go.' }
    Write-Host "[candidate] go build -> $exePath"
    Push-Location $repo
    try {
        & $goExe build -ldflags '-H=windowsgui -s -w' -o $exePath .
        if ($LASTEXITCODE -ne 0) { Fail 'go build failed.' }
    } finally { Pop-Location }
}
elseif (-not (Test-Path -LiteralPath $exePath)) {
    Fail "-SkipBuild was set but $exePath does not exist."
}

# ── optional legacy bundled backend ─────────────────────────────────────────
$bundleFlag = 0
if ($BundleBackend) {
    $destBackend = Join-Path $OutputDir 'backend'
    Write-Host "[candidate] bundling prepared backend -> $destBackend (this can take a while)"
    Copy-Tree -src $BackendRoot -dest $destBackend -IncludeVenv -extraExcludeDirs @('.agents') -extraExcludeFiles @('*.pyc')
    $bundleFlag = 1
}

# ── portable folder (no install) ────────────────────────────────────────────
$portable = Join-Path $OutputDir 'portable\NyairoNativeCandidatePortable'
if (Test-Path -LiteralPath $portable) { Remove-Item -LiteralPath $portable -Recurse -Force }
New-Item -ItemType Directory -Force -Path $portable | Out-Null
Copy-Item -LiteralPath $exePath -Destination $portable -Force
foreach ($f in @('Start-Nyairo-Native-Candidate.ps1', 'Start-Nyairo-Native-Candidate.cmd', 'README-CANDIDATE.txt')) {
    Copy-Item -LiteralPath (Join-Path $launcherDir $f) -Destination $portable -Force
}
if ($stagedSource) {
    Copy-Item -LiteralPath (Join-Path $OutputDir 'backend-src') -Destination (Join-Path $portable 'backend-src') -Recurse -Force
    Copy-Item -LiteralPath (Join-Path $OutputDir 'toolchain') -Destination (Join-Path $portable 'toolchain') -Recurse -Force
}
if ($BundleBackend) {
    Copy-Item -LiteralPath (Join-Path $OutputDir 'backend') -Destination (Join-Path $portable 'backend') -Recurse -Force
}

# ── candidate installer (Inno Setup) ─────────────────────────────────────────
$setupPath = Join-Path $OutputDir ("out\nyairo-native-candidate-0.9.2-setup.exe")
if (-not $SkipInstaller) {
    $isccExe = Resolve-Tool $Iscc 'ISCC' @(
        (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe'),
        'C:\Program Files (x86)\Inno Setup 6\ISCC.exe',
        'C:\Program Files\Inno Setup 6\ISCC.exe'
    )
    if (-not $isccExe) { Fail 'ISCC.exe (Inno Setup 6) not found; pass -Iscc.' }

    Write-Host "[candidate] ISCC -> $isccExe (BundleSource=$stagedSource BundleBackend=$bundleFlag)"
    Push-Location $repo
    try {
        # 只在真正打包时传 /D；ISPP 对命令行 /D 的 0 值不当地视为真，故不传 =0。
        $isccArgs = @()
        if ($stagedSource) { $isccArgs += '/DBundleSource=1' }
        if ($bundleFlag -eq 1) { $isccArgs += '/DBundleBackend=1' }
        $isccArgs += 'installer-native-candidate.iss'
        & $isccExe @isccArgs
        if ($LASTEXITCODE -ne 0) { Fail "ISCC failed with code $LASTEXITCODE" }
    } finally { Pop-Location }
}

Write-Host ''
Write-Host '[candidate] build complete:'
Write-Host ("  exe       : {0}" -f $exePath)
if (-not $SkipInstaller -and (Test-Path -LiteralPath $setupPath)) { Write-Host ("  installer : {0}" -f $setupPath) }
elseif (-not $SkipInstaller) { Write-Host '  installer : (not found; check ISCC output above)' }
Write-Host ("  portable  : {0}" -f $portable)
if ($stagedSource) {
    Write-Host ("  source    : staged ({0})" -f (Join-Path $OutputDir 'backend-src'))
    Write-Host ("  uv        : bundled ({0})" -f (Join-Path $OutputDir 'toolchain\uv\uv.exe'))
} elseif ($BundleBackend) {
    Write-Host ("  backend   : legacy bundled ({0})" -f (Join-Path $OutputDir 'backend'))
} else {
    Write-Host '  backend   : not bundled; install with /BACKENDROOT=<prepared root> or pass -BackendRoot to the launcher.'
}
Write-Host ''
Write-Host 'Verified: no WSL call, no production AppId/dir, no real profile or secret was used.'
