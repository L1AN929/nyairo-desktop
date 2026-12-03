<#
.SYNOPSIS
    Minimal, network-free fixture for the interrupted-first-install resume path.

.DESCRIPTION
    Simulates the reported failure: a previous run left
    vendor\hermes\.venv\Scripts\python.exe in place but the pinned dependencies were
    not fully installed. The stub setup_profile.py fails (like the real one did when
    an imported dependency was missing) until a pinned `uv sync --frozen` finishes.

    It then proves:
      1. the OLD flow (bootstrap without -EnsureDeps) skips deps because python.exe
         exists and therefore fails at the profile step, without calling uv;
      2. the NEW flow (-EnsureDeps) runs `uv sync --frozen ... --extra messaging
         --extra web`, writes the .nyairo-deps-complete marker, and completes;
      3. a normal later start (venv + marker present, no -EnsureDeps) does not run
         uv again;
      4. -SkipDeps still skips dependencies, and an already-valid profile is
         preserved.

    Nothing real is installed: uv is a fake .cmd that logs its arguments and creates
    the deps-ready marker; setup_profile/windows_runtime are stubs; the venv is a
    plain `python -m venv`. No network, no user profile, no system changes.

.PARAMETER CoreRoot
    Path to the core repo that contains scripts\bootstrap_windows.ps1.
    Default: ..\..\..\nyairo-v092-core relative to this script.

.EXAMPLE
    powershell -NoProfile -ExecutionPolicy Bypass -File tools\native-candidate\Test-NativeCandidateBootstrapRetry.ps1
#>
[CmdletBinding()]
param(
    [string]$CoreRoot = ''
)

$ErrorActionPreference = 'Stop'

if (-not $CoreRoot) {
    $CoreRoot = Join-Path $PSScriptRoot '..\..\..\nyairo-v092-core'
}
$bootstrapSrc = Join-Path $CoreRoot 'scripts\bootstrap_windows.ps1'
if (-not (Test-Path -LiteralPath $bootstrapSrc)) { throw "bootstrap not found: $bootstrapSrc" }

$pythonCmd = Get-Command py -ErrorAction SilentlyContinue
if ($pythonCmd) { $pyExe = 'py'; $pyPre = @('-3.13') }
else {
    $pythonCmd = Get-Command python -ErrorAction SilentlyContinue
    if (-not $pythonCmd) { throw 'Need py -3.13 or python to build the fixture venv.' }
    $pyExe = 'python'; $pyPre = @()
}

$work = Join-Path ([System.IO.Path]::GetTempPath()) ("nyairo-retry-fixture-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force -Path $work | Out-Null
Write-Host "[fixture] root: $work"

$script:failures = 0
function Check([string]$name, [bool]$ok, [string]$detail) {
    if ($ok) { Write-Host "PASS  $name" }
    else { Write-Host "FAIL  $name -- $detail"; $script:failures++ }
}

function New-Fixture([string]$tag) {
    $backend = Join-Path $work "backend-$tag"
    $profile = Join-Path $work "profile-$tag"
    $scripts = Join-Path $backend 'scripts'
    $venv = Join-Path $backend 'vendor\hermes\.venv'
    $venvPy = Join-Path $venv 'Scripts\python.exe'
    $bin = Join-Path $backend 'bin'
    New-Item -ItemType Directory -Force -Path $scripts, (Join-Path $backend 'vendor\hermes'), $bin, $profile | Out-Null
    New-Item -ItemType Directory -Force -Path (Join-Path $backend 'plugins\chiyo') | Out-Null

    Copy-Item -LiteralPath $bootstrapSrc -Destination (Join-Path $scripts 'bootstrap_windows.ps1') -Force
    Set-Content -LiteralPath (Join-Path $backend 'vendor\hermes\pyproject.toml') -Value "[project]`nname='fixture'`nversion='0.0.0'`n" -Encoding ASCII
    Set-Content -LiteralPath (Join-Path $backend 'vendor\hermes\uv.lock') -Value "version = 1`n" -Encoding ASCII

    # A real interpreter so `python.exe --version` and the python stubs run.
    # --without-pip keeps this offline and independent of ensurepip.
    & $pyExe @pyPre -m venv --without-pip $venv
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $venvPy)) { throw "venv creation failed for $tag" }

    # Stub profile setup: fails like the real import error until the pinned sync
    # (fake uv) has created deps-ready.
    $setupStub = @'
import sys, json, pathlib
args = sys.argv[1:]
home = None
for i, a in enumerate(args):
    if a == '--home' and i + 1 < len(args):
        home = args[i + 1]
if not home:
    sys.exit(2)
backend = pathlib.Path(__file__).resolve().parents[1]
if not (backend / 'vendor' / 'hermes' / '.venv' / 'deps-ready').exists():
    sys.stderr.write('Traceback (most recent call last):\nModuleNotFoundError: No module named \'yaml\'\n')
    sys.exit(1)
cfg = pathlib.Path(home) / 'chiyo' / 'config.json'
cfg.parent.mkdir(parents=True, exist_ok=True)
cfg.write_text(json.dumps({'owner': 'fixture'}), encoding='utf-8')
print('Profile ready.')
'@
    Set-Content -LiteralPath (Join-Path $scripts 'setup_profile.py') -Value $setupStub -Encoding UTF8

    $doctorStub = @'
import json, sys
print(json.dumps({'ok': True, 'gateway': {'port': 8642}, 'python_version': '3.13.0'}))
sys.exit(0)
'@
    Set-Content -LiteralPath (Join-Path $scripts 'windows_runtime.py') -Value $doctorStub -Encoding UTF8

    # Fake uv: log args, then simulate a completed sync by dropping deps-ready.
    $uvCmd = @'
@echo off
echo %*>>"%~dp0uv-calls.log"
type nul > "%~dp0..\vendor\hermes\.venv\deps-ready"
exit /b 0
'@
    Set-Content -LiteralPath (Join-Path $bin 'uv.cmd') -Value $uvCmd -Encoding ASCII

    # Pre-seed binding so the fixture reaches the doctor without yaml.
    Set-Content -LiteralPath (Join-Path $profile 'config.yaml') -Encoding ASCII -Value @'
gateway:
  api_server:
    enabled: true
    host: 127.0.0.1
    port: 8642
'@
    Set-Content -LiteralPath (Join-Path $profile '.env') -Encoding ASCII -Value ('API_SERVER_KEY=' + ('x' * 32) + "`n")

    [pscustomobject]@{
        Backend = $backend
        Profile = $profile
        VenvPy  = $venvPy
        Log     = Join-Path $bin 'uv-calls.log'
        Marker  = Join-Path $venv '.nyairo-deps-complete'
        Cfg     = Join-Path $profile 'chiyo\config.json'
    }
}

function Invoke-Bootstrap($fx, [string[]]$extra) {
    $boot = Join-Path $fx.Backend 'scripts\bootstrap_windows.ps1'
    $bin = Join-Path $fx.Backend 'bin'
    $savedPath = $env:PATH
    $savedEap = $ErrorActionPreference
    $env:PATH = $bin + ';' + $savedPath
    # The old flow is expected to emit a python traceback on stderr; do not let
    # that read as a terminating error in this harness.
    $ErrorActionPreference = 'Continue'
    try {
        $argv = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $boot, '-Profile', $fx.Profile) + $extra
        $out = & powershell.exe @argv 2>&1 | Out-String
        $code = $LASTEXITCODE
    } finally {
        $env:PATH = $savedPath
        $ErrorActionPreference = $savedEap
    }
    return [pscustomobject]@{ Code = $code; Output = $out }
}

function Read-Log($path) {
    if (Test-Path -LiteralPath $path) { return (Get-Content -LiteralPath $path -Raw) }
    return ''
}

# 1. OLD flow: python.exe present, deps incomplete, no -EnsureDeps.
$old = New-Fixture 'old'
$r = Invoke-Bootstrap $old @()
$log = Read-Log $old.Log
Check 'old flow fails on interrupted deps' ($r.Code -ne 0) ("exit=$($r.Code)")
Check 'old flow does not call uv sync' (-not ($log -match 'sync')) ("uv calls: $log")
Check 'old flow left no completion marker' (-not (Test-Path -LiteralPath $old.Marker)) 'marker unexpectedly present'

# 2. NEW flow: same state, -EnsureDeps finishes the pinned sync.
$new = New-Fixture 'new'
$r = Invoke-Bootstrap $new @('-EnsureDeps')
$log = Read-Log $new.Log
$synced = ($log -match 'sync' -and $log -match '--frozen' -and $log -match '--extra messaging' -and $log -match '--extra web')
Check 'new flow completes' ($r.Code -eq 0) ("exit=$($r.Code) output=$($r.Output)")
Check 'new flow calls pinned uv sync' $synced ("uv calls: $log")
Check 'new flow writes completion marker' (Test-Path -LiteralPath $new.Marker) 'marker missing'
Check 'new flow creates the profile' (Test-Path -LiteralPath $new.Cfg) 'profile config missing'

# 3. Normal later start: marker present, no -EnsureDeps -> no uv call.
Remove-Item -LiteralPath $new.Log -Force -ErrorAction SilentlyContinue
$r = Invoke-Bootstrap $new @()
$log = Read-Log $new.Log
Check 'normal start still succeeds' ($r.Code -eq 0) ("exit=$($r.Code) output=$($r.Output)")
Check 'normal start does not re-run uv sync' (-not ($log -match 'sync')) ("uv calls: $log")

# 4. -SkipDeps keeps skipping even with an incomplete venv; existing profile preserved.
$skip = New-Fixture 'skip'
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $skip.Cfg) | Out-Null
Set-Content -LiteralPath $skip.Cfg -Value '{"owner":"existing","gateway_bindings":{}}' -Encoding UTF8
$r = Invoke-Bootstrap $skip @('-SkipDeps')
$log = Read-Log $skip.Log
Check '-SkipDeps run succeeds' ($r.Code -eq 0) ("exit=$($r.Code) output=$($r.Output)")
Check '-SkipDeps does not call uv' (-not ($log -match 'sync')) ("uv calls: $log")
Check '-SkipDeps preserves existing profile' ((Get-Content -LiteralPath $skip.Cfg -Raw) -match 'existing') 'profile overwritten'

Write-Host ''
if ($script:failures -gt 0) {
    Write-Host "[fixture] $($script:failures) check(s) failed (root: $work)"
    exit 1
}
Write-Host '[fixture] all checks passed'
exit 0
