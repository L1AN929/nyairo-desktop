# nyairo 桌面端（Windows 原生客户端 · v1.0.1）

<p align="center">
  <a href="https://github.com/L1AN929/nyairo"><img src="https://img.shields.io/badge/core_runtime-L1AN929%2Fnyairo-334155.svg" alt="Core Runtime"></a>
  <a href="https://github.com/L1AN929/nyairo/releases/tag/v1.0.1"><img src="https://img.shields.io/badge/release-v1.0.1-0284c7.svg" alt="Release v1.0.1"></a>
  <a href="https://nyairo.com/"><img src="https://img.shields.io/badge/website-nyairo.com-0ea5e9.svg" alt="Website"></a>
  <a href="https://linux.do/"><img src="https://img.shields.io/badge/community-LINUX%20DO-f59e0b.svg" alt="LINUX DO"></a>
  <img src="https://img.shields.io/badge/license-Apache--2.0-1f2937.svg" alt="Apache-2.0 License">
</p>

一个能自己过日子的数字个体的 Windows 原生桌面程序，基于 **Go + WebView2** 构建，配合系统自带的 **WSL 2（Ubuntu）** 驱动本地个体运行时（核心后端与街区引擎见开源主仓库 [L1AN929/nyairo](https://github.com/L1AN929/nyairo)）。

---

## 快速概览

- **当前稳定版安装包**：`nyairo-1.0.1-setup.exe`（免管理员权限安装）
- **安装包下载与校验**：[nyairo.com](https://nyairo.com/) · [GitHub Releases v1.0.1](https://github.com/L1AN929/nyairo/releases/tag/v1.0.1)
- **后端版本**：首次部署下载并校验 `v1.0.1`。从旧版升级请按 [v1.0.1 升级说明](https://github.com/L1AN929/nyairo/blob/v1.0.1/UPDATE.md)操作。新版启动时会为匹配的实例选中已迁移的后端，并继续使用原个人存档。
- **开源协议**：[Apache-2.0](LICENSE)
- **安装与数据路径**：
  - 桌面端程序：`%LOCALAPPDATA%\Programs\nyairo`
  - 桌面端配置与日志：`%LOCALAPPDATA%\nyairo\config.json`、`%LOCALAPPDATA%\nyairo\desktop.log`
  - 个体数据与长期记忆：WSL 2（Ubuntu）内的 `~/.nyairo`（卸载或升级桌面端不会改动个人数据）

### v0.9.0 引入的桌面端能力

历史升级资料保留在 [v0.9.0 → v0.9.2 WSL 后端迁移说明](https://github.com/L1AN929/nyairo/blob/v0.9.2/UPDATE.md)，对应旧安装包名为 `nyairo-0.9.2-setup.exe`。

| 模块 | 能力与变化 |
| :--- | :--- |
| **首屏与在场** | 首屏保留呼吸条与 2D 房间画布，递茶、调台灯、推开窗等屋里互动在本地即时给出动作与轻回应，不额外消耗外接模型额度 |
| **入住与排班** | 三步推门入住引导（起名、亮灯试收音机、挑第一句开场白），支持 24 小时与跨午夜自由周排班、整日留白与「今日临时放假」一键覆盖 |
| **街区与店铺** | 随清晨、白昼、傍晚、夜色与节气变化的四时街区活地图；点入向阳咖啡店等店铺室内平面可顺路带走手冲与点心，空白林地随天数自然演化 |
| **心愿与小手机** | 五幕开放抽屉心愿主线与四季不重复轮回；随身小手机全面中文化卡片排版，新增当季手记归档与每日 50,000 额度前检 |
| **回忆与设置** | 常驻记忆检索/纠偏、双人共读批注、无损 `.nyairo-suitcase.zip` 搬家旅行箱、个人微信扫码及 QQ / Telegram 通道接入 |

---

## 核心工程设计

1. **安全伴侣代理与隐私隔离**：桌面端 HTTP 接口统一由 Go 侧隔离代理（`v05.go`、`v07_extra.go`、`v09_daily_living.go`、`v09_living_agency.go` 等），剥离内部私密字段与凭据，未公开草稿或独处状态绝不在伴侣界面越权透出。
2. **自由身份设定与 `SOUL.md` 指纹保护**：默认中性称呼与代词 `TA`，可在「设置 -> 身份」自定义名字与代词；通过内容指纹识别用户手动编辑过的 `SOUL.md`，防止界面改名误覆盖原稿。
3. **无边框标题栏与平滑窗口拖动**：移除默认 `WS_CAPTION`，保留原生圆角与缩放边框，通过跨进程光标追踪实现跟手拖拽与双击还原最大化。
4. **WSL 常驻查询工作管道**：维护 WSL 侧常驻 Python 查询进程与请求匹配，比对快照签名按需局部更新界面，避免反复冷启动卡顿。
5. **原生安装包与安全卸载向导**：`installer.iss` 使用 `PrivilegesRequired=lowest` 写入用户目录，升级前协调单实例安全退出重启，卸载默认唤起无边框保留数据向导。

---

## 本地构建与验证

### 1. 编译桌面端与打包安装程序

在项目根目录下使用 Go 1.27.1与 Inno Setup 6 构建：

```powershell
# 如需在修改品牌图标后重新生成 assets\icon.ico、assets\tray.png 与 rsrc.syso
pwsh -File tools\make-icons.ps1

# 编译无控制台窗口的原生可执行文件
$publisher = (Get-Content -Raw tools/update-publisher.pub).Trim()
if ($publisher -notmatch '^[a-f0-9]{64}$') { throw "更新公钥格式错误" }
go build -ldflags "-H=windowsgui -s -w -X main.updatePublisherKeyHex=$publisher" -o nyairo.exe .

# 打包 Windows 安装程序（输出至 dist\out\nyairo-1.0.1-setup.exe）
& "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe" installer.iss
```

正式桌面端从 `https://nyairo.com/downloads/latest.json` 检查更新。客户端使用编译时固定的 Ed25519 公钥验证清单原始字节，再按清单中的大小和 SHA-256 验证 Windows 安装器。

发布下一版时复用 `tools/update-publisher.pub`。在签发 1.0 的 Windows 用户下，使用装有 `cryptography` 和 `pywin32` 的 Python 运行以下命令。先填写 `latest.json` 中新版本的安装器文件名、URL、字节数与 SHA-256。

```powershell
python tools/sign-update.py sign .\latest.json .\nyairo-1.0.2-setup.exe
```

先上传版本化安装器和同名 `.sha256`，再将 `latest.json` 和 64 字节的 `latest.json.sig` 同步发布到官网 `/downloads/`。保留清单和签名的原始字节。签发密钥保存在 `%LOCALAPPDATA%\NyairoReleaseSigning\publisher.dpapi`，由 Windows 当前用户的 DPAPI 保护。为保持签发能力，备份时需保留可恢复的 Windows 用户配置和 DPAPI 主密钥。源码包只携带公钥。


未设置发布公钥的构建会拒绝远程更新。使用本地 `latest.json` 的离线开发路径仍可运行，正式发布必须同时提供可信公钥和配套签名。

### 局域网手机连接

手机连接默认关闭。开启时必须选中一张本机私有 IPv4 网卡，并配置受手机信任的 TLS 证书。把服务证书链命名为 `lan-mobile.crt`，把对应私钥命名为 `lan-mobile.key`，放入 `%LOCALAPPDATA%\nyairo`。证书须包含所选 IP 的 IP SAN、处于有效期内并允许 TLS 服务器认证。不要把 CA 私钥放进这个目录。

没有现成证书时，可在可信设备上用 OpenSSL 创建本地 CA 与服务器证书。先为服务器证书生成 CSR 与私钥，再由 CA 签发，并在手机上安装并信任 CA 证书。服务器证书必须为所选局域网 IP 写入 IP SAN。iPhone 还要在“设置 → 通用 → 关于本机 → 证书信任设置”启用完整信任。Android 则从系统安全设置安装 CA 证书。不同系统版本的菜单名称可能略有差异。

开启后把桌面显示的 HTTPS 链接发到同一 Wi-Fi 的手机，在手机页面输入桌面显示的一次性配对码。配对码五分钟失效且只能兑换一次，成功后浏览器保存独立的安全 Cookie，会话 24 小时后到期。桌面端可以撤销单台设备、生成额外设备的配对码，或换码并撤销全部设备。关闭连接会立即撤销全部会话。

### 诊断包与本机日志

“设置 → 环境与诊断”中的诊断导出会生成 ZIP，包含 `summary.json`、`identity.json` 和内容说明。摘要记录版本、系统信息、模块开关、服务状态计数、相关文件是否存在、是否自定义称呼与人格，以及可解析的会话开始时间。排查详细错误时，可在同一页面查看本机日志。分享诊断包前可解压检查其中的状态摘要。

### 安装升级与卸载

Inno 安装包升级时会重建卸载记录，清除旧版本记录中递归删除整个程序目录的指令。原生卸载只删除明确列出的 nyairo 程序文件、引导脚本、图标和旧安装器文件，不会调用目录中遗留的 Inno 卸载器。用户文件和未知文件会保留，非空目录不会被递归删除。旧版本留下的未知程序文件，以及在有限重试后仍被占用的程序文件，也可能继续留在安装目录中。WSL 个人档案继续保存在原位置。

### 2. 运行桌面端单元测试

```powershell
go test -count=1 ./...
```

本机已安装 Chrome 与 Node 22 时，可额外运行隔离的 HTTPS 手机配对测试。测试会创建临时浏览器目录，并为该进程允许临时证书公钥，合成后台提供测试数据。

```powershell
$env:NYAIRO_LAN_CHROME_E2E = '1'
go test -count=1 -v -run '^TestV05LanRealChromeSecurity$' .
```

---

## 相关链接与认可社区

- **官方网站**：[https://nyairo.com/](https://nyairo.com/)
- **核心与虚拟世界开源仓库**：[https://github.com/L1AN929/nyairo](https://github.com/L1AN929/nyairo)
- **认可社区与友情链接**：[LINUX DO 社区 (https://linux.do/)](https://linux.do/)

本仓库代码遵循 [Apache-2.0](LICENSE) 开源许可证。
