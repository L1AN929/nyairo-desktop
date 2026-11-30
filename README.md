# nyairo 桌面端（Windows 原生客户端 · v0.9.2）

<p align="center">
  <a href="https://github.com/L1AN929/nyairo"><img src="https://img.shields.io/badge/core_runtime-L1AN929%2Fnyairo-334155.svg" alt="Core Runtime"></a>
  <a href="https://github.com/L1AN929/nyairo/releases/tag/v0.9.2"><img src="https://img.shields.io/badge/release-v0.9.2-0284c7.svg" alt="Release v0.9.2"></a>
  <a href="https://nyairo.com/"><img src="https://img.shields.io/badge/website-nyairo.com-0ea5e9.svg" alt="Website"></a>
  <a href="https://linux.do/"><img src="https://img.shields.io/badge/community-LINUX%20DO-f59e0b.svg" alt="LINUX DO"></a>
  <img src="https://img.shields.io/badge/license-Apache--2.0-1f2937.svg" alt="Apache-2.0 License">
</p>

一个能自己过日子的数字个体的 Windows 原生桌面程序，基于 **Go + WebView2** 构建，配合系统自带的 **WSL 2（Ubuntu）** 驱动本地个体运行时（核心后端与街区引擎见开源主仓库 [L1AN929/nyairo](https://github.com/L1AN929/nyairo)）。

---

## 快速概览

- **当前预发布包**：`nyairo-0.9.2-setup.exe`（约 6.2 MB，免管理员权限安装）
- **安装包下载与校验**：[https://nyairo.com/](https://nyairo.com/) · [GitHub Releases v0.9.2](https://github.com/L1AN929/nyairo/releases/tag/v0.9.2)
- **后端版本**：首次部署下载并校验 `v0.9.2`。从 v0.9.0 升级，请按 [WSL 后端迁移说明](https://github.com/L1AN929/nyairo/blob/v0.9.2/UPDATE.md)操作。新版启动时会为匹配的实例选中已迁移的后端，并继续使用原个人存档。
- **开源协议**：[Apache-2.0](LICENSE)
- **安装与数据路径**：
  - 桌面端程序：`%LOCALAPPDATA%\Programs\nyairo`
  - 桌面端配置与日志：`%LOCALAPPDATA%\nyairo\config.json`、`%LOCALAPPDATA%\nyairo\desktop.log`
  - 个体数据与长期记忆：WSL 2（Ubuntu）内的 `~/.nyairo`（卸载或升级桌面端不会改动个人数据）

### v0.9.0 引入的桌面端能力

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
go build -ldflags "-H=windowsgui -s -w" -o nyairo.exe .

# 打包 Windows 安装程序（输出至 dist\out\nyairo-0.9.2-setup.exe）
& "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe" installer.iss
```

### 2. 运行桌面端单元测试

```powershell
go test -count=1 ./...
```

---

## 相关链接与认可社区

- **官方网站**：[https://nyairo.com/](https://nyairo.com/)
- **核心与虚拟世界开源仓库**：[https://github.com/L1AN929/nyairo](https://github.com/L1AN929/nyairo)
- **认可社区与友情链接**：[LINUX DO 社区 (https://linux.do/)](https://linux.do/)

本仓库代码遵循 [Apache-2.0](LICENSE) 开源许可证。
