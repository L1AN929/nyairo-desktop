# 生成更新清单（latest.json）
#
# 用途：把已构建好的 nyairo.exe 发布为一个可被「检查更新」识别的版本。
#
# 更新器读 latest.json 的顺序（见 updater.go manifestURL）：
#   1. 环境变量 NYAIRO_UPDATE_MANIFEST
#   2. exe 旁边的 latest.json
#   3. %LOCALAPPDATA%\nyairo\latest.json
#
# 所以最省事的本地验证方式：把 exe 和新生成的 latest.json 放同一目录，
# 启动那个 exe，点「检查更新」就能看到效果。
#
# 用法：
#   powershell -File tools\make-update.ps1 -Version 0.3.0 -SourceDir .\dist\staging
#   powershell -File tools\make-update.ps1 -Version 0.3.0 -Notes "修了什么什么"

param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$SourceDir = ".",
    # 更新包文件名。正式发布应该用安装器（nyairo-<ver>-setup.exe），
    # 因为 InstallUpdate 会把它当安装器用 /SILENT 拉起。
    # 早先写死成 nyairo.exe，结果更新时启动的是应用本身，
    # 被单实例互斥挡住，看起来像"什么都没发生"。
    [string]$Exe = "nyairo.exe",
    [string]$Notes = "",
    [string]$OutFile = "",
    [switch]$Mandatory
)

$ErrorActionPreference = "Stop"

$exeName = $Exe
$exePath = Join-Path $SourceDir $exeName

if (-not (Test-Path -LiteralPath $exePath)) {
    Write-Error "找不到 $exePath"
    exit 1
}

if ($Version -notmatch '^\d+(\.\d+)*') {
    Write-Error "版本号格式不对：$Version（要像 0.3.0 这样）"
    exit 1
}

$exeItem = Get-Item -LiteralPath $exePath
$hash = (Get-FileHash -LiteralPath $exePath -Algorithm SHA256).Hash.ToLower()
$size = $exeItem.Length

# 下载地址：默认用 file:// 指向本地，方便自测；
# 真正发布时应换成 https 地址。
$url = $exeItem.FullName -replace '\\', '/'
$url = "file:///" + $url

$manifest = [ordered]@{
    version   = $Version
    url       = $url
    sha256    = $hash
    size      = $size
    notes     = if ($Notes) { $Notes } else { "版本 $Version" }
    mandatory = [bool]$Mandatory
}

if (-not $OutFile) {
    $OutFile = Join-Path $SourceDir "latest.json"
}

# 必须写无 BOM 的 UTF-8：Windows PowerShell 的 -Encoding utf8 会加 BOM，
# 而 JSON 解析器遇到 BOM 会直接报「不是合法 JSON」。
$json = $manifest | ConvertTo-Json -Depth 4
[System.IO.File]::WriteAllText($OutFile, $json, [System.Text.UTF8Encoding]::new($false))

Write-Output "已生成清单: $OutFile"
Write-Output ""
Write-Output "  version : $Version"
Write-Output "  size    : $([math]::Round($size/1MB,2)) MB"
Write-Output "  sha256  : $hash"
Write-Output "  url     : $url"
Write-Output ""
Write-Output "验证方式：把 exe 和 latest.json 放同一目录，启动那个 exe 后点「检查更新」。"
