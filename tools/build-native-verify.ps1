<#
.SYNOPSIS
    Build a standalone EXPERIMENTAL native-Windows verification package.

.DESCRIPTION
    This is NOT a release installer and does not touch the production AppId,
    config or upgrade path. It produces a self-contained folder (default
    <repo>\dist-native-verify) containing:

      nyairo-native-experiment.exe   dedicated binary name
      launch-native-verify.ps1       launcher with an isolated LOCALAPPDATA
      README-VERIFY.txt              exact commands, prerequisites and limits

    The package always runs against an explicitly chosen backend checkout that
    was prepared with <backend>\scripts\bootstrap_windows.ps1. It never starts
    WSL, never reads the user's installed profile, and never claims world/day
    services are online when the native backend reports PLATFORM_UNSUPPORTED.

.PARAMETER BackendRoot
    Absolute Windows path to the prepared backend checkout (contains
    vendor\hermes\.venv\Scripts\python.exe and scripts\windows_runtime.py).

.PARAMETER Profile
    Absolute Windows path to a dedicated verification profile. Must be outside
    BackendRoot. Use a throwaway directory; do not point it at a real profile.

.PARAMETER OutputDir
    Package output directory. Default: <repo>\dist-native-verify.

.PARAMETER Go
    Path to go.exe. Default: `go` on PATH, else <repo>\..\go\bin\go.exe.

.PARAMETER PrepareBackend
    Run <BackendRoot>\scripts\bootstrap_windows.ps1 -Profile <Profile> before
    building. Only needed when the venv/profile is not prepared yet; may use
    uv/Python and network. Omit when the backend is already prepared.

.PARAMETER SkipBuild
    Reuse an existing nyairo-native-experiment.exe in OutputDir.

.PARAMETER NoLaunch
    Do not launch the desktop after building (default launches once).

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File tools\build-native-verify.ps1 `
      -BackendRoot D:\nyairo-v092-core `
      -Profile "$env:TEMP\nyairo-native-verify\profile"

.NOTES
    Known limitation: the current core backend refuses the day/life service on
    native Windows (PLATFORM_UNSUPPORTED). The desktop window, native gateway,
    conversation page and map page work; world/day actions do not. This package
    reports that honestly instead of fabricating an online state.
#>
[CmdletBinding()]
param(
    [string]$BackendRoot = '',
    [string]$Profile = '',
    [string]$OutputDir = '',
    [string]$Go = '',
    [switch]$PrepareBackend,
    [switch]$SkipBuild,
    [switch]$NoLaunch
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
if (-not $OutputDir) { $OutputDir = Join-Path $repo 'dist-native-verify' }
$OutputDir = [System.IO.Path]::GetFullPath($OutputDir)
$exeName = 'nyairo-native-experiment.exe'
$exePath = Join-Path $OutputDir $exeName

function Fail([string]$msg) { Write-Error $msg; exit 1 }

function Resolve-Go {
    if ($Go) {
        if (-not (Test-Path -LiteralPath $Go)) { Fail "go.exe not found: $Go" }
        return (Resolve-Path -LiteralPath $Go).Path
    }
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $sibling = Join-Path (Split-Path -Parent $repo) 'go\bin\go.exe'
    if (Test-Path -LiteralPath $sibling) { return $sibling }
    Fail 'go.exe not found on PATH or in <repo>\..\go\bin\go.exe; pass -Go.'
}

function Resolve-Native([string]$label, [string]$value) {
    if (-not $value) { Fail "$label is required (absolute Windows path)." }
    if (-not [System.IO.Path]::IsPathRooted($value)) { Fail "$label must be absolute: $value" }
    return [System.IO.Path]::GetFullPath($value).TrimEnd('\', '/')
}

if (-not $BackendRoot -or -not $Profile) {
    Fail 'BackendRoot and Profile are required. Example: -BackendRoot D:\nyairo-v092-core -Profile "$env:TEMP\nyairo-native-verify\profile"'
}
$BackendRoot = Resolve-Native 'BackendRoot' $BackendRoot
$Profile = Resolve-Native 'Profile' $Profile
if (-not (Test-Path -LiteralPath $BackendRoot)) { Fail "BackendRoot does not exist: $BackendRoot" }
if ($Profile -eq $BackendRoot -or $Profile.StartsWith($BackendRoot + '\')) {
    Fail "Profile must live outside BackendRoot: $Profile"
}

New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

# ── optional backend preparation (uv/Python; only when explicitly asked) ──────
if ($PrepareBackend) {
    $bootstrap = Join-Path $BackendRoot 'scripts\bootstrap_windows.ps1'
    if (-not (Test-Path -LiteralPath $bootstrap)) { Fail "bootstrap script missing: $bootstrap" }
    Write-Host "[verify] preparing backend profile via bootstrap_windows.ps1 ..."
    & powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $bootstrap -Profile $Profile
    if ($LASTEXITCODE -ne 0) { Fail 'bootstrap_windows.ps1 failed (see its JSON output above).' }
}

# ── build ────────────────────────────────────────────────────────────────────
if (-not $SkipBuild) {
    $goExe = Resolve-Go
    Write-Host "[verify] go build -> $exePath"
    Push-Location $repo
    try {
        & $goExe build -ldflags '-H=windowsgui -s -w' -o $exePath .
        if ($LASTEXITCODE -ne 0) { Fail 'go build failed.' }
    } finally { Pop-Location }
}
elseif (-not (Test-Path -LiteralPath $exePath)) {
    Fail "-SkipBuild was set but $exePath does not exist."
}

# ── native backend health check (doctor) ─────────────────────────────────────
$venvPy = Join-Path $BackendRoot 'vendor\hermes\.venv\Scripts\python.exe'
$runtime = Join-Path $BackendRoot 'scripts\windows_runtime.py'
foreach ($p in @($venvPy, $runtime)) {
    if (-not (Test-Path -LiteralPath $p)) { Fail "backend material missing: $p (run bootstrap_windows.ps1 or point -BackendRoot at a prepared checkout)" }
}
Write-Host '[verify] doctor ...'
$doctorOut = & $venvPy -X utf8 $runtime doctor --profile $Profile 2>&1
$doctorCode = $LASTEXITCODE
$doctorJson = $null
try { $doctorJson = ($doctorOut | Out-String | ConvertFrom-Json) } catch { }
if ($doctorCode -ne 0 -or -not $doctorJson -or -not $doctorJson.ok) {
    Write-Host ($doctorOut | Out-String)
    Fail 'native doctor reported the backend is not ready.'
}
Write-Host ("[verify] doctor ok: port={0} python={1}" -f $doctorJson.gateway.port, $doctorJson.python_version)

# ── launcher ─────────────────────────────────────────────────────────────────
$launcher = @'
<#
    Launch the experimental native desktop with an isolated LOCALAPPDATA,
    WebView2 cache, temp dir and the chosen verification profile.
    Never touches the installed app, the real profile or WSL.
#>
param(
    [Parameter(Mandatory=$true)][string]$BackendRoot,
    [Parameter(Mandatory=$true)][string]$Profile,
    [string]$LocalAppData = '',
    [switch]$NoDebug,
    [int]$DebugPort = 9333
)
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$exe = Join-Path $here 'nyairo-native-experiment.exe'
if (-not [System.IO.Path]::IsPathRooted($BackendRoot)) { throw "BackendRoot must be absolute: $BackendRoot" }
if (-not [System.IO.Path]::IsPathRooted($Profile)) { throw "Profile must be absolute: $Profile" }
if (-not $LocalAppData) { $LocalAppData = Join-Path $here 'localappdata' }
$LocalAppData = [System.IO.Path]::GetFullPath($LocalAppData)
$wv = Join-Path $LocalAppData 'webview2'
$tmp = Join-Path $LocalAppData 'temp'
New-Item -ItemType Directory -Force -Path $LocalAppData, $wv, $tmp | Out-Null

$env:LOCALAPPDATA = $LocalAppData
$env:TEMP = $tmp
$env:TMP = $tmp
$env:WEBVIEW2_USER_DATA_FOLDER = $wv
if (-not $NoDebug) {
    $env:WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS = "--remote-debugging-port=$DebugPort --remote-allow-origins=*"
}

Write-Host "[verify] exe=$exe"
Write-Host "[verify] backend=$BackendRoot"
Write-Host "[verify] profile=$Profile (isolated LOCALAPPDATA=$LocalAppData)"
if (-not $NoDebug) { Write-Host "[verify] WebView2 CDP: http://127.0.0.1:$DebugPort/json/list" }
& $exe --native-backend $BackendRoot --native-profile $Profile
exit $LASTEXITCODE
'@
Set-Content -LiteralPath (Join-Path $OutputDir 'launch-native-verify.ps1') -Value $launcher -Encoding UTF8

# ── README ───────────────────────────────────────────────────────────────────
$readme = @"
NyAiro Native (Experimental) — standalone verification package
=============================================================

This is an EXPERIMENTAL verification folder, NOT a production installer.
It does not touch the released app's AppId, configuration or upgrade path.

Contents
  nyairo-native-experiment.exe   dedicated experimental binary
  launch-native-verify.ps1       isolated launcher (separate LOCALAPPDATA/
                                 WebView2 cache/temp/profile)
  README-VERIFY.txt              this file

Prerequisites (prepare once, from the chosen backend checkout)
  powershell -ExecutionPolicy Bypass -File <backend>\scripts\bootstrap_windows.ps1 -Profile <profile>
  If the venv is absent this needs Python/uv and network; the script does not
  install anything system-wide. Backend material is NOT bundled here.

Run
  powershell -ExecutionPolicy Bypass -File .\launch-native-verify.ps1 `
    -BackendRoot <absolute backend path> -Profile <absolute profile path>

  Optional CDP (WebView2 remote debugging, loopback only):
    default port 9333 -> http://127.0.0.1:9333/json/list
    add -NoDebug to disable.

Isolation / safety
  * Uses its own LOCALAPPDATA=<package>\localappdata, so config.json and logs
    never mix with the installed app.
  * Uses the supplied verification profile; never reads the real profile.
  * Starts the native gateway without WSL (windows_runtime.py gateway).
  * Reaps only the pid it recorded and verified by process image.

Verified vs. not verified with the current backend
  WORKING: desktop window, native gateway health (/health 200), conversation
           page (#talk), map page (#world:map), supervisor reports gateway
           ready with the recorded pid.
  NOT AVAILABLE: the core day/life/world service still answers
           PLATFORM_UNSUPPORTED on native Windows, so "world actions" and
           body/day data are unavailable. The UI reports this honestly
           ("日常服务未连接") and this package never fabricates an online state.
  Conversation needs a model configured in the verification profile; the
  neutral bootstrap profile has none, so replies will be unavailable until a
  model is set.

World/day actions are expected to become available once the core checkout
adapts the POSIX-only pieces; no desktop API change is required for that.
"@
Set-Content -LiteralPath (Join-Path $OutputDir 'README-VERIFY.txt') -Value $readme -Encoding UTF8

Write-Host "[verify] package ready: $OutputDir"

if (-not $NoLaunch) {
    Write-Host '[verify] launching once ...'
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $OutputDir 'launch-native-verify.ps1') -BackendRoot $BackendRoot -Profile $Profile
}
