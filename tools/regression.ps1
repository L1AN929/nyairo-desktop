#!/usr/bin/env pwsh
# 全接口回归：一次性把所有能力验一遍，输出 pass/fail 表
# 不打开窗口，只打 HTTP。

param([string]$Addr = "")

$ErrorActionPreference = "Continue"

if (-not $Addr) {
    $addrFile = Join-Path $env:TEMP "addr.txt"
    if (Test-Path $addrFile) { $Addr = (Get-Content $addrFile -Raw).Trim() }
}
if (-not $Addr) { Write-Output "没有地址，先启动程序"; exit 1 }

$base = "http://$Addr"
$pass = 0; $fail = 0
$rows = @()

function Check($name, $script) {
    try {
        $ok = & $script
        if ($ok) { $script:pass++; $script:rows += [pscustomobject]@{ 检查项 = $name; 结果 = "PASS" } }
        else     { $script:fail++; $script:rows += [pscustomobject]@{ 检查项 = $name; 结果 = "FAIL" } }
    } catch {
        $script:fail++
        $script:rows += [pscustomobject]@{ 检查项 = $name; 结果 = "FAIL($($_.Exception.Message))" }
    }
}

Write-Output "回归目标: $base"
Write-Output ""

# ── 基础 ──
Check "界面可访问" { (Invoke-WebRequest "$base/" -TimeoutSec 15).StatusCode -eq 200 }
Check "版本接口" { $v = Invoke-RestMethod "$base/api/version" -TimeoutSec 15; $v.ok -and $v.version }
Check "logo 可访问" { (Invoke-WebRequest "$base/logo.png" -TimeoutSec 15).StatusCode -eq 200 }

# ── 她的状态 ──
Check "快照可读" { $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40; $null -ne $s.pid }
Check "她在运行" { $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40; $s.alive }
Check "记忆模块 READY" { $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40; $s.modules.memory -eq "READY" }
Check "生活模块 READY" { $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40; $s.modules.life -eq "READY" }
Check "审计 HEALTHY" { $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40; $s.audit.state -eq "HEALTHY" }
Check "记忆链路字段齐全" {
    $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40
    $null -ne $s.memory.open_episodes -and $null -ne $s.memory.understandings -and $null -ne $s.memory.recall
}

# ── 记忆明细 ──
Check "证据列表可读" { $e = Invoke-RestMethod "$base/api/evidence?limit=5" -TimeoutSec 40; $e.error -eq "" }
Check "证据条数与快照一致" {
    $e = Invoke-RestMethod "$base/api/evidence?limit=1" -TimeoutSec 40
    $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40
    # 容忍 ±1：两次读之间网关可能写进一条新证据，这不算不一致
    [Math]::Abs([int]$e.total - [int]$s.memory.evidence) -le 1
}

# ── 会话 ──
Check "会话信息" { $x = Invoke-RestMethod "$base/api/session" -TimeoutSec 40; $x.id }
Check "历史可读" { $h = Invoke-RestMethod "$base/api/history" -TimeoutSec 40; $h.error -eq "" }
Check "历史与会话条数一致" {
    $x = Invoke-RestMethod "$base/api/session" -TimeoutSec 40
    $h = Invoke-RestMethod "$base/api/history" -TimeoutSec 40
    # 同样容忍 ±1：读会话和读历史之间可能多了一条
    [Math]::Abs([int]$h.messages.Count - [int][math]::Min($x.messages, 60)) -le 1
}

# ── 身份 ──
Check "身份可读" { $i = Invoke-RestMethod "$base/api/identity" -TimeoutSec 30; $i.name }
Check "身份与快照一致" {
    $i = Invoke-RestMethod "$base/api/identity" -TimeoutSec 30
    $s = Invoke-RestMethod "$base/api/snapshot" -TimeoutSec 40
    $i.name -eq $s.name
}

# ── 配置 ──
Check "配置可读" { $c = Invoke-RestMethod "$base/api/config" -TimeoutSec 40; $c.ok }
Check "模型已配置" { $c = Invoke-RestMethod "$base/api/config" -TimeoutSec 40; $c.model.model }
Check "密钥已配置" { $c = Invoke-RestMethod "$base/api/config" -TimeoutSec 40; $c.model.has_key }
Check "召回窗口可读" { $c = Invoke-RestMethod "$base/api/config" -TimeoutSec 40; $c.wiring.anchor_seconds -gt 0 }

# ── 环境 ──
Check "WSL 可用" { $e = Invoke-RestMethod "$base/api/env" -TimeoutSec 45; $e.available -and $e.current_ok }
Check "自启状态可读" { $a = Invoke-RestMethod "$base/api/autostart" -TimeoutSec 30; $null -ne $a.enabled }

# ── 主管 ──
Check "主管状态" { $u = Invoke-RestMethod "$base/api/sup/status" -TimeoutSec 20; $u.services[0].status -eq "ready" }

# ── 日志 ──
Check "桌面日志可读" { $l = Invoke-RestMethod "$base/api/logs?name=desktop&lines=20" -TimeoutSec 30; $l.error -eq "" }
Check "网关日志可读" { $l = Invoke-RestMethod "$base/api/logs?name=gateway&lines=20" -TimeoutSec 30; $l.error -eq "" }

# ── 更新 ──
Check "更新状态（未配置应如实说）" {
    $u = Invoke-RestMethod "$base/api/update/state" -TimeoutSec 20
    $u.phase -in @("idle","unconfigured","uptodate","available","error")
}

# ── 诊断包 ──
Check "诊断包可导出" {
    $d = Invoke-RestMethod "$base/api/diagnose" -Method POST -ContentType 'application/json' -Body '{}' -TimeoutSec 90
    if ($d.ok) { Remove-Item $d.path -Force -ErrorAction SilentlyContinue }
    $d.ok -and $d.size -gt 0
}

# ── 界面元素 ──
Check "界面含关键区块" {
    $h = (Invoke-WebRequest "$base/" -TimeoutSec 15).Content
    $need = @('page-her','page-talk','page-memory','page-settings','instSetupBlock',
              'modelNotice','nameNotice','wslCurrent','btnDiagnose','evCount',
              'swAuto','swMem','swLife','fName','fModel','btnSave','btnNewChat')
    $miss = $need | Where-Object { $h -notmatch [regex]::Escape('id="'+$_+'"') }
    $miss.Count -eq 0
}

Write-Output ""
$rows | Format-Table -AutoSize
Write-Output ""
Write-Output "通过 $pass / 失败 $fail"
if ($fail -eq 0) { Write-Output "全部通过" } else { Write-Output "有失败项" }
exit $fail
