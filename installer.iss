; nyairo 安装与卸载脚本（Inno Setup 6 · 凪浦定制视觉版）
;
; 设计取舍：
;   · 不打包整个 rc1（204MB + 依赖）——那是运行时的事，装机时从发行包取
;   · 安装包只装壳：exe + bootstrap.sh + 图标 + 卸载项
;   · 首次运行由界面引导完成六步（导出/依赖/配置/通道/启动/验证）
;   · 全部装到用户目录，不需要管理员权限
;   · 卸载入口默认拉起 nyairo.exe --uninstall-ui 无边框可视化安全卸载向导

#define AppName "nyairo"
#define AppVersion "1.0.0"
#define AppPublisher "nyairo"
#define AppURL "https://nyairo.com"
#define AppExe "nyairo.exe"
#define AppIdStr "{{8F3A2C71-4D5E-4B9A-9C21-7E6D5B4A3F12}"

[Setup]
AppId={#AppIdStr}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
AppPublisherURL={#AppURL}
AppSupportURL={#AppURL}
AppUpdatesURL={#AppURL}
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
; 装到用户目录，避免 UAC 弹窗打扰
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
OutputDir=dist\out
OutputBaseFilename=nyairo-{#AppVersion}-setup
SetupIconFile=assets\icon.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName} · 凪浦日常陪伴桌面端
; 重建卸载记录，移除旧版本中递归删除整个 {app} 的危险记录。
UninstallLogMode=overwrite
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
WizardSizePercent=115,110
WizardImageFile=assets\wizard-large.bmp
WizardSmallImageFile=assets\wizard-small.bmp
WizardImageStretch=yes
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
DisableWelcomePage=no
LicenseFile=

[Languages]
Name: "chinesesimplified"; MessagesFile: "assets\ChineseSimplified.isl"

[Messages]
WelcomeLabel1=欢迎安装 [name]
WelcomeLabel2=这将在您的电脑上安装 [name/ver] 桌面客户端。%n%n· 轻量安装：仅写入用户目录，无需管理员权限%n· 连续陪伴：内置凪浦海滨小镇、常驻记忆与共读工作台%n· 数据无忧：升级或卸载程序绝不会抹除 TA 的记忆与个人档案%n%n点击「下一步」继续安装。
ClickNext=点击「下一步」继续，或点击「取消」退出安装向导。
FinishedHeadingLabel=[name] 已准备就绪
FinishedLabelNoIcons=桌面客户端已完成安装。首次启动时将自动为您检查并连接本地运行环境。
FinishedLabel=桌面客户端已完成安装。您可以通过桌面快捷方式随时唤起窗口，或在系统托盘查看 TA 的实时状态。
RunEntryExec=立即启动 [name] 并进入凪浦

[Tasks]
Name: "desktopicon"; Description: "在桌面创建 {#AppName} 快捷方式（推荐）"; GroupDescription: "桌面与启动偏好:"
Name: "startupicon"; Description: "开机时自动在后台托盘静默运行"; GroupDescription: "桌面与启动偏好:"

[Files]
Source: "nyairo.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "dist\bootstrap.sh"; DestDir: "{app}\dist"; Flags: ignoreversion
Source: "assets\icon.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "README-INSTALL.txt"; DestDir: "{app}"; Flags: ignoreversion isreadme

[Icons]
Name: "{group}\{#AppName}"; Filename: "{app}\{#AppExe}"
Name: "{group}\卸载 {#AppName}"; Filename: "{app}\{#AppExe}"; Parameters: "--uninstall-ui"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; Tasks: desktopicon
Name: "{userstartup}\{#AppName}"; Filename: "{app}\{#AppExe}"; Tasks: startupicon

[Run]
Filename: "{app}\{#AppExe}"; Description: "立即启动 {#AppName} 并进入凪浦"; Flags: nowait postinstall skipifsilent

[UninstallRun]
; 卸载时先让程序自己收尾（停掉 WSL 里的网关并清理自启项）
Filename: "{app}\{#AppExe}"; Parameters: "--uninstall-inno"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "StopGateway"
; Inno 只移除其跟踪的文件和空目录，保留用户放入安装目录的其它文件。

[Code]
var
  SafetyNotePanel: TPanel;
  SafetyNoteTitle: TNewStaticText;
  SafetyNoteBody: TNewStaticText;

function InitializeSetup(): Boolean;
var
  ResultCode: Integer;
begin
  Result := True;
  if not Exec('wsl.exe', '-l -q', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) or (ResultCode <> 0) then
  begin
    if MsgBox('尚未检测到可用的 WSL（Windows Linux 子系统）。' #13#10 #13#10 +
              'nyairo 的记忆与世界引擎运行在本地 WSL 环境中。' #13#10 +
              '您可以先完成桌面端安装，稍后打开程序时会有清晰的一键引导。' #13#10 #13#10 +
              '是否继续安装桌面端？', mbConfirmation, MB_YESNO) = IDNO then
      Result := False;
  end;
end;

procedure InitializeWizard();
begin
  WizardForm.Font.Name := 'Microsoft YaHei UI';
  WizardForm.WelcomeLabel1.Font.Size := 16;
  WizardForm.WelcomeLabel1.Font.Style := [fsBold];
  WizardForm.FinishedHeadingLabel.Font.Size := 16;
  WizardForm.FinishedHeadingLabel.Font.Style := [fsBold];
  WizardForm.PageNameLabel.Font.Size := 11;
  WizardForm.PageNameLabel.Font.Style := [fsBold];

  // 在选择目录页底部增加安心说明卡片
  SafetyNotePanel := TPanel.Create(WizardForm);
  SafetyNotePanel.Parent := WizardForm.SelectDirPage;
  SafetyNotePanel.Left := 0;
  SafetyNotePanel.Top := ScaleY(148);
  SafetyNotePanel.Width := WizardForm.SelectDirPage.ClientWidth;
  SafetyNotePanel.Height := ScaleY(76);
  SafetyNotePanel.BevelOuter := bvNone;
  SafetyNotePanel.Color := $00F8F5F1;
  SafetyNotePanel.ParentBackground := False;

  SafetyNoteTitle := TNewStaticText.Create(SafetyNotePanel);
  SafetyNoteTitle.Parent := SafetyNotePanel;
  SafetyNoteTitle.Left := ScaleX(14);
  SafetyNoteTitle.Top := ScaleY(12);
  SafetyNoteTitle.Font.Style := [fsBold];
  SafetyNoteTitle.Font.Color := $0038281E;
  SafetyNoteTitle.Caption := '安心安装与记忆保护说明';

  SafetyNoteBody := TNewStaticText.Create(SafetyNotePanel);
  SafetyNoteBody.Parent := SafetyNotePanel;
  SafetyNoteBody.Left := ScaleX(14);
  SafetyNoteBody.Top := ScaleY(34);
  SafetyNoteBody.Width := SafetyNotePanel.Width - ScaleX(28);
  SafetyNoteBody.Height := ScaleY(36);
  SafetyNoteBody.AutoSize := False;
  SafetyNoteBody.WordWrap := True;
  SafetyNoteBody.Font.Color := $006A5D52;
  SafetyNoteBody.Caption := '桌面程序独立安装在用户目录，不会修改系统目录。若您此前已安装过 nyairo，覆盖安装或升级将自动保留全部常驻记忆、作品与凪浦小镇进度。';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  UninstKey: String;
  AppExePath: String;
  UninstExePath: String;
begin
  if CurStep = ssPostInstall then
  begin
    // 将控制面板「已安装的应用 -> 卸载」指向 nyairo.exe --uninstall-ui 可视化向导，
    // 同时保留 QuietUninstallString 供静默卸载调用。
    UninstKey := 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{8F3A2C71-4D5E-4B9A-9C21-7E6D5B4A3F12}_is1';
    AppExePath := ExpandConstant('"{app}\{#AppExe}" --uninstall-ui');
    UninstExePath := ExpandConstant('"{uninstallexe}" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART');
    RegWriteStringValue(HKCU, UninstKey, 'UninstallString', AppExePath);
    RegWriteStringValue(HKCU, UninstKey, 'QuietUninstallString', UninstExePath);
  end;
end;

procedure InitializeUninstallProgressForm();
var
  NoteLbl: TNewStaticText;
begin
  UninstallProgressForm.Font.Name := 'Microsoft YaHei UI';
  UninstallProgressForm.PageNameLabel.Caption := '正在安全卸载 nyairo 桌面端';
  UninstallProgressForm.PageDescriptionLabel.Caption := '正在为您停靠后台网关并清理桌面文件，WSL 内的伴侣记忆与小镇档案将被完整保留。';

  NoteLbl := TNewStaticText.Create(UninstallProgressForm);
  NoteLbl.Parent := UninstallProgressForm.InnerPage;
  NoteLbl.Left := 0;
  NoteLbl.Top := ScaleY(96);
  NoteLbl.Width := UninstallProgressForm.InnerPage.ClientWidth;
  NoteLbl.AutoSize := False;
  NoteLbl.WordWrap := True;
  NoteLbl.Height := ScaleY(44);
  NoteLbl.Font.Color := $006A5D52;
  NoteLbl.Caption := '提示：卸载桌面客户端不会删除您的伴侣记忆与个人档案。日后重新安装 nyairo 时，一切都会原样接回。';
end;
