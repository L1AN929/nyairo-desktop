; Nyairo 原生候选安装器（隔离身份 · 普通账户）
;
; 这不是正式发行安装器。与 installer.iss 的生产 AppId / 目录 / 升级路径完全分离：
;   · 唯一 AppId → 不会被正式版升级，也不会升级正式版；
;   · 安装到 %LOCALAPPDATA%\Programs\NyairoNativeCandidate；
;   · 应用数据、临时目录、端口由启动器隔离到候选自己的目录；
;   · 不检查 WSL，不调用 WSL，不安装系统级 Python/uv；
;   · 卸载只删候选程序目录，候选档案在 AppData 内保留。
;
; 可选参数（安装命令行）：
;   /BACKENDROOT=<已准备的原生后端根>   写入 backend-root.txt，启动器据此运行
;   /PROFILE=<候选档案目录>            写入 profile-root.txt，启动器据此运行
;
; 构建时：
;   /DBundleSource=1  把 dist-native-candidate\backend-src（固定源码）与
;                     dist-native-candidate\toolchain（自带 uv）打进安装包。
;                     首次启动时启动器会把这些纯复制到自己的用户 staging，
;                     再用自带 uv 准备依赖与档案，不写真实用户配置。
;   /DBundleBackend=1 旧模式：把已含 .venv 的 dist-native-candidate\backend
;                     整个打进安装包。

#ifndef BundleBackend
  #define BundleBackend 0
#endif

#ifndef BundleSource
  #define BundleSource 0
#endif

#define AppName "Nyairo Native Candidate"
#define AppVersion "0.9.2"
#define AppPublisher "nyairo"
#define AppExe "nyairo-native-candidate.exe"
; 与生产 {8F3A2C71-...} 不同的独立身份。
#define AppIdStr "{{B5E4C2A9-7D31-4F08-9A6E-2C8F1D4E7A63}"

[Setup]
AppId={#AppIdStr}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
DefaultDirName={localappdata}\Programs\NyairoNativeCandidate
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=dist-native-candidate\out
OutputBaseFilename=nyairo-native-candidate-{#AppVersion}-setup
SetupIconFile=assets\icon.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName} · 隔离候选
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
DisableWelcomePage=no
; 同一候选身份内允许原位升级，但与正式版互不影响。
UsePreviousAppDir=yes
UsePreviousLanguage=no
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "chinesesimplified"; MessagesFile: "assets\ChineseSimplified.isl"

[Files]
Source: "dist-native-candidate\nyairo-native-candidate.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "tools\native-candidate\Start-Nyairo-Native-Candidate.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "tools\native-candidate\Start-Nyairo-Native-Candidate.cmd"; DestDir: "{app}"; Flags: ignoreversion
Source: "tools\native-candidate\README-CANDIDATE.txt"; DestDir: "{app}"; Flags: ignoreversion isreadme
#if BundleSource
Source: "dist-native-candidate\backend-src\*"; DestDir: "{app}\backend-src"; Flags: recursesubdirs createallsubdirs ignoreversion
Source: "dist-native-candidate\toolchain\uv\*"; DestDir: "{app}\toolchain\uv"; Flags: recursesubdirs createallsubdirs ignoreversion
#endif
#if BundleBackend
Source: "dist-native-candidate\backend\*"; DestDir: "{app}\backend"; Flags: recursesubdirs createallsubdirs ignoreversion
#endif

[Icons]
Name: "{group}\{#AppName}"; Filename: "{app}\Start-Nyairo-Native-Candidate.cmd"; Check: HasBackend
Name: "{group}\卸载 {#AppName}"; Filename: "{uninstallexe}"

[Run]
Filename: "{app}\Start-Nyairo-Native-Candidate.cmd"; Description: "启动隔离候选"; Flags: nowait postinstall skipifsilent; Check: HasBackend

[UninstallRun]
; 只按候选独有的映像名收尾，绝不碰正式版 nyairo.exe。
Filename: "{cmd}"; Parameters: "/c taskkill /IM {#AppExe} /F >NUL 2>&1"; Flags: runhidden waituntilterminated; RunOnceId: "StopCandidate"

[UninstallDelete]
Type: filesandordirs; Name: "{app}"

[Code]
function GetCmdParam(const Name: string): string;
var
  i: Integer;
  p, prefix: string;
begin
  Result := '';
  prefix := '/' + Name + '=';
  for i := 1 to ParamCount do
  begin
    p := ParamStr(i);
    if CompareText(Copy(p, 1, Length(prefix)), prefix) = 0 then
    begin
      Result := Copy(p, Length(prefix) + 1, MaxInt);
      Exit;
    end;
  end;
end;

function HasBackend(): Boolean;
begin
  Result := FileExists(ExpandConstant('{app}\backend-root.txt')) or
            DirExists(ExpandConstant('{app}\backend')) or
            FileExists(ExpandConstant('{app}\backend-src\scripts\bootstrap_windows.ps1'));
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  backend, profile: string;
begin
  if CurStep = ssPostInstall then
  begin
    backend := GetCmdParam('BACKENDROOT');
    if backend <> '' then
      SaveStringToFile(ExpandConstant('{app}\backend-root.txt'), backend, False);
    profile := GetCmdParam('PROFILE');
    if profile <> '' then
      SaveStringToFile(ExpandConstant('{app}\profile-root.txt'), profile, False);
  end;
end;
