Nyairo 原生候选安装（普通账户 · 隔离身份）
================================================

这是一个独立候选安装，不是正式发行版。它使用独立 AppId、独立安装目录、
独立应用数据目录和独立端口，不会覆盖或升级现有 nyairo 安装，也不会改动
已有的 WSL 安装。

身份隔离
  AppId          {B5E4C2A9-7D31-4F08-9A6E-2C8F1D4E7A63}
  安装目录       %LOCALAPPDATA%\Programs\NyairoNativeCandidate
  应用数据       %LOCALAPPDATA%\NyairoNativeCandidate\appdata
  端口           gateway 18642 / day 13831 / editor 18766
  更新策略       候选目录内没有 latest.json，独立 AppData 也没有；
                 默认检查更新会显示“未配置更新源”，不会自动换成正式版。

默认：自包含源码包（首次启动自动准备）
  installer 会把两份固定材料装到程序目录：
    {app}\backend-src\            固定源码树（纯复制，不含 .git / .venv / 测试 / 缓存）
    {app}\toolchain\uv\           自带 uv.exe（0.11.6）及上游许可证
  首次启动时，启动器会：
    1. 把 backend-src 纯复制到自己的用户 staging：
         %LOCALAPPDATA%\NyairoNativeCandidate\backend
    2. 把自带 uv 复制到 %LOCALAPPDATA%\NyairoNativeCandidate\toolchain\uv
    3. 用该 uv 运行 vendor\hermes 的 pinned lock（uv sync --frozen），
       依赖 venv 建在 staging 内；
    4. 在 %LOCALAPPDATA%\NyairoNativeCandidate\profile 建一个中性档案。
  首次启动需要网络访问已锁定依赖的正式来源；之后可离线启动。
  首次准备中途被打断（例如依赖下载阶段断网或超时）时，只留下一个可运行的
  python.exe 不代表 pinned 依赖已齐。再次启动会在打包自动准备路径里调用
  bootstrap 的 -EnsureDeps，按需重跑幂等的 uv sync --frozen，把缺的依赖补齐；
  只有成功完成一次 pinned 同步，才会在 .venv 写入 .nyairo-deps-complete 标记，
  正常启动看到该标记就不再重复准备。-SkipDeps、-NoAutoPrepare 与既有有效档案
  保持原行为。
  uv 的 Python 下载目录、缓存、工具目录都在
  %LOCALAPPDATA%\NyairoNativeCandidate\uv\ 下，不写系统级位置，也不写
  %LOCALAPPDATA%\nyairo 的真实用户配置。
  首次准备日志：%LOCALAPPDATA%\NyairoNativeCandidate\logs\first-run.log

显式后端（保留）
  不使用自带源码包时，仍可显式指定：
    1. 安装时 /BACKENDROOT=<已准备的后端根>，写入 backend-root.txt；
       或启动器传 -BackendRoot <路径>。
       该后端根需已有 vendor\hermes\.venv\Scripts\python.exe 与
       scripts\windows_runtime.py；缺依赖时加 -PrepareBackend。
    2. 安装时 /PROFILE=<档案目录>，或启动器传 -Profile/-DayRoot。
  显式模式只在加 -PrepareBackend 时调用后端自己的 bootstrap 脚本，
  不会自动改写现有后端。

启动
  开始菜单 “Nyairo 原生候选” 或
  tools\native-candidate\Start-Nyairo-Native-Candidate.cmd
  可选：-NoStart（只准备并打印路径，不启动窗口）
        -NoAutoPrepare（自带源码包首次启动不自动准备）
  原生网关的就绪等待上限与 Hermes 自身的主启动窗口一致（300s）：干净客体的
  冷启动可能超过两分钟才开始监听，桌面会继续等而不是提前重启；进程提前退出
  或到达上限仍未监听仍按失败处理；关窗会在一个探测周期内取消并回收本代。

迁移旧档案（可选）
  先停掉旧 WSL 实例，把旧档案复制成 Windows 本机目录，然后：
  nyairo-native-candidate.exe --native-migrate ^
      --migrate-source-profile <旧档案副本> ^
      --migrate-source-day <旧 day 副本> ^
      --migrate-target-profile <候选档案> ^
      --migrate-target-day <候选 day>
  预览不写盘；加 --native-migrate-apply 才就位。已存在的目标内容不会被覆盖。
  迁移对象：人设、会话、长期记忆、一个世界状态，以及 v0.9.2 日常记忆组：
    day/one-day/life/memory/evidence.db      （M0 证据）
    day/one-day/life/memory/controls.db      （擦除/纠错控制账本）
    day-memory-authority/authority.db        （day 根同级的独立授权底账）
    day-memory-authority/authority.db.floor.json（当日水位）
  这四件必须同时存在才会整组迁移；缺一、带 -wal/-shm、或 one-day/instance.json
  的 NYA02_MEMORY_* 指向与固定布局不符时，直接拒绝并在错误里注明，不会只搬一半。
  世界状态兼容旧布局 day/one-day/world/home/data/world/world_state.json。
  旧 instance.json、端口、pid、授权凭据、模型/通道凭据一律不迁移。

卸载
  卸载只删程序目录，候选档案与 staging 保留。
  需要彻底清除时手动删除 %LOCALAPPDATA%\NyairoNativeCandidate。

原生日常服务（已包含）
  本候选已包含原生 Day / World / Body / Supply。桌面从「街区」进入时会自动
  初始化并启动 nyairo_day（运行在隔离的候选 day 根），地图读取与合法的世界
  动作（如 MOVE）都走真实 owner；不会伪造世界在线状态，也不会用 WSL 填补缺口。
  首次进入街区要先准备实例：Supply 自己允许 60s、serve 就绪允许 90s，桌面把
  首次启动的等待上限放宽到 5 分钟（已存在实例的常规启动 2 分钟）；超时或关窗
  会连同这次启动拉起的整棵子进程一起收掉，不留孤儿。
  如果首次准备停在半路（进程被杀、断电或关窗），下一次进入会把上次由本入口
  自己标记过的半成品目录完整移到同级保留位置
  （day.nyairo-interrupted-<时间>-<标记>，不删除、不覆盖），然后重新准备；
  没有本入口标记的已有、迁入或未知非空目录仍会拒绝（ROOT_NOT_EMPTY）并保持原样。

运行日常与查看时间线
  配置模型后，可用随附的 Python 运行日常。以下命令使用默认日常根；续接旧档时，
  把 $day 换成启动器 -DayRoot 所用的目录。运行结果可以在「今天」和时间线读取。

    $data = Join-Path $env:LOCALAPPDATA 'NyairoNativeCandidate'
    $backend = Join-Path $data 'backend'
    $day = Join-Path $data 'day'
    & "$backend\vendor\hermes\.venv\Scripts\python.exe" -X utf8 "$backend\scripts\nyairo_day.py" run-day --root $day --live-model --duration-seconds 90 --max-new-requests 3

  run-day 使用已有模型配置，也可在当前进程配置 NYA02_MODEL_PROVIDER、
  NYA02_MODEL_BASE_URL、NYA02_MODEL_NAME 和 NYA02_MODEL_API_KEY。
  原生状态目录须以当前 Windows 用户为所有者，并保持私有 NTFS 权限。

原生续接 v0.9.2 的日常档案
  在迁移命令中将目标设为同一新目录下的 profile 和 day，例如
  D:\NyairoImport\profile 和 D:\NyairoImport\day。完成离线迁移后，在安装目录
  打开 PowerShell，先准备原生后端，再将旧档绑定到一个全新且不存在的日常根：

    powershell -NoProfile -ExecutionPolicy Bypass -File .\Start-Nyairo-Native-Candidate.ps1 -NoStart
    $backend = Join-Path $env:LOCALAPPDATA 'NyairoNativeCandidate\backend'
    $import = 'D:\NyairoImport'
    $day = 'D:\NyairoImportedDay'
    & "$backend\vendor\hermes\.venv\Scripts\python.exe" -X utf8 "$backend\scripts\nyairo_day.py" adopt --source $import --target $day --world-package daily_neighborhood_v1 --json
    powershell -NoProfile -ExecutionPolicy Bypass -File .\Start-Nyairo-Native-Candidate.ps1 -Profile "$import\profile" -DayRoot $day

  daily_neighborhood_v1 是示例，必须填旧档实际使用的世界包名，或提供对应世界包
  目录。日常绑定接受停机后的离线快照，并会拒绝已存在的目标目录或不匹配的世界包。
  后续也从最后一条命令启动该档案。模型服务需在候选版内重新配置。
