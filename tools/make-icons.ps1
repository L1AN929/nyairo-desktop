# 重新生成全部图标（改动品牌素材后跑一次）
#
# 为什么要分三步：
#   1. 小尺寸要单独处理 —— 512px 直接缩到 16px，猫脸的眼睛会缩成亚像素
#      被插值抹平，任务栏上看着就是一坨色块。
#   2. icon.ico 是容器，小尺寸用优化版、大尺寸用原图缩。
#   3. exe 的图标来自 Windows 资源，必须用 rsrc 生成 .syso 放在包目录里，
#      go build 才会链进去。没有 .syso 时 exe 用的是系统通用占位图标，
#      任务栏、Alt+Tab、资源管理器里全都是那个灰框。
#
# 依赖：python（Pillow、numpy）、rsrc、Inno Setup（安装包图标另算）
#
# 用法：pwsh -File tools\make-icons.ps1

param(
    [string]$Python = "",
    [string]$Rsrc = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root

try {
    if (-not $Python) {
        foreach ($cand in @("python", "python3", "py")) {
            $cmd = Get-Command $cand -ErrorAction SilentlyContinue
            if ($cmd) {
                $Python = $cmd.Source
                break
            }
        }
    }
    if (-not $Python -or -not (Test-Path -LiteralPath $Python)) {
        throw "找不到可用的 Python，请通过 -Python 参数指定解释器路径"
    }

    if (-not $Rsrc) {
        $rsrcCmd = Get-Command "rsrc" -ErrorAction SilentlyContinue
        if ($rsrcCmd) {
            $Rsrc = $rsrcCmd.Source
        } else {
            $goCmd = Get-Command "go" -ErrorAction SilentlyContinue
            if (-not $goCmd) { throw "找不到 go 命令，请先安装 Go 或通过 -Rsrc 指定 rsrc.exe" }
            $goPath = (& $goCmd.Source env GOPATH).Trim()
            if ($goPath) {
                $Rsrc = Join-Path $goPath "bin\rsrc.exe"
            }
        }
    }

    Write-Host "1/3  生成小尺寸优化图标..." -ForegroundColor Cyan
    & $Python "tools\make_small_icons.py"
    if ($LASTEXITCODE -ne 0) { throw "小尺寸图标生成失败" }

    Write-Host "2/3  组装 icon.ico ..." -ForegroundColor Cyan
    & $Python "tools\make_ico.py"
    if ($LASTEXITCODE -ne 0) { throw "ICO 组装失败" }

    Write-Host "3/3  生成 exe 资源 rsrc.syso ..." -ForegroundColor Cyan
    if (-not $Rsrc -or -not (Test-Path -LiteralPath $Rsrc)) {
        $goCmd = Get-Command "go" -ErrorAction SilentlyContinue
        if (-not $goCmd) { throw "找不到 go 命令以安装 rsrc" }
        Write-Host "  没找到 rsrc，尝试安装..." -ForegroundColor Yellow
        & $goCmd.Source install github.com/akavel/rsrc@latest
        $goPath = (& $goCmd.Source env GOPATH).Trim()
        if ($goPath) { $Rsrc = Join-Path $goPath "bin\rsrc.exe" }
        if (-not $Rsrc -or -not (Test-Path -LiteralPath $Rsrc)) { throw "rsrc 不可用（$Rsrc）" }
    }
    & $Rsrc -ico assets\icon.ico -o rsrc.syso
    if ($LASTEXITCODE -ne 0) { throw "rsrc 失败" }

    Write-Host ""
    Write-Host "完成：" -ForegroundColor Green
    foreach ($name in @("logo.png", "logo-dark.png", "tray.png", "icon.ico")) {
        $kb = [math]::Round((Get-Item "assets\$name").Length / 1KB, 1)
        Write-Host "  assets\$name  $kb KB"
    }
    $skb = [math]::Round((Get-Item rsrc.syso).Length / 1KB, 1)
    Write-Host "  rsrc.syso  $skb KB"
    Write-Host ""
    Write-Host "下一步：go build -ldflags `"-H=windowsgui -s -w`" -o nyairo.exe ." -ForegroundColor Gray
    Write-Host "       （rsrc.syso 在包目录里，go build 会自动链进去）" -ForegroundColor Gray
}
finally {
    Pop-Location
}
