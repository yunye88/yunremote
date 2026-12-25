; 雲远程 Windows 安装包脚本（Inno Setup 6）
; 编译: python tools/build_installer.py   或   ISCC.exe /DMyAppVersion=0.3.0 installer\installer.iss

#ifndef MyAppVersion
  #define MyAppVersion "0.3.0"
#endif

#define MyAppName "雲远程"
#define MyAppPublisher "yunye"
#define MyAppURL "https://github.com/yunye88/yunremote"

[Setup]
; AppId 一经发布不可改，否则覆盖安装会变成并列两套
AppId={{7B3C9A54-2F18-4C6E-9D0A-1E5B8C2D4F31}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppVerName={#MyAppName} {#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}/issues
AppUpdatesURL={#MyAppURL}/releases
DefaultDirName={localappdata}\Programs\YunRemote
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=YunRemote-Setup-{#MyAppVersion}
SetupIconFile=icon.ico
UninstallDisplayIcon={app}\icon.ico
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
LicenseFile=..\LICENCE
MinVersion=10.0

[Languages]
; 官方包不带简体中文 .isl，这里用英文基础表 + 下面 [Messages] 全量覆盖成中文
Name: "zhcn"; MessagesFile: "compiler:Default.isl"

[Messages]
SetupAppTitle=安装
SetupWindowTitle=安装 - %1
UninstallAppFullTitle=%1 卸载
ButtonBack=< 上一步(&B)
ButtonNext=下一步(&N) >
ButtonInstall=安装(&I)
ButtonCancel=取消
ButtonFinish=完成(&F)
ButtonBrowse=浏览(&B)...
ClickNext=点击「下一步」继续，或「取消」退出安装。
WelcomeLabel1=欢迎使用 [name] 安装向导
WelcomeLabel2=这将把 [name/ver] 安装到你的电脑。%n%n继续前建议关闭其它正在运行的程序。
WizardSelectDir=选择安装位置
SelectDirLabel3=安装程序将把 [name] 安装到以下文件夹。
SelectDirBrowseLabel=点击「下一步」继续；如需更换目录，点击「浏览」。
WizardSelectTasks=选择附加任务
SelectTasksLabel2=选择安装 [name] 时要执行的附加任务，然后点击「下一步」。
WizardReady=准备安装
ReadyLabel1=安装程序已准备好，将在你的电脑上安装 [name]。
ReadyLabel2a=点击「安装」开始；如需修改设置，点击「上一步」。
ReadyLabel2b=点击「安装」开始。
PreparingDesc=正在准备安装 [name]……
WizardInstalling=正在安装
InstallingLabel=正在把 [name] 安装到你的电脑，请稍候。
FinishedHeadingLabel=完成 [name] 安装
FinishedLabelNoIcons=[name] 已安装完成。
FinishedLabel=[name] 已安装完成，可从开始菜单的快捷方式启动。
ConfirmUninstall=确定要完全卸载 %1 及其所有组件吗？设备身份文件会保留。
UninstalledAll=%1 已成功卸载。

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "附加任务："; Flags: checkedonce

[Files]
Source: "..\dist\yunremote-id.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-hub.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "icon.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "launchers\*.cmd"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion isreadme
Source: "..\LICENCE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\docs\04-身份模块.md"; DestDir: "{app}\docs"; Flags: ignoreversion

[Icons]
Name: "{group}\雲远程 身份工具"; Filename: "{app}\雲远程-身份.cmd"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"
Name: "{group}\雲远程 服务端面板"; Filename: "{app}\雲远程-服务端.cmd"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"
Name: "{group}\身份模块说明"; Filename: "{app}\docs\04-身份模块.md"
Name: "{group}\卸载 {#MyAppName}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\雲远程 身份工具"; Filename: "{app}\雲远程-身份.cmd"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"; Tasks: desktopicon

[Run]
Filename: "{app}\雲远程-身份.cmd"; Description: "立即查看本机识别码"; Flags: postinstall nowait shellexec

[UninstallDelete]
; 故意不删 %LOCALAPPDATA%\YunRemote\identity.dat
; 身份文件是用户的设备凭据，卸载不等于放弃绑定关系

[Code]
// 卸载前提示：身份文件会保留
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    MsgBox('雲远程已卸载。' + #13#10 + #13#10 +
           '设备身份文件仍保留在：' + #13#10 +
           ExpandConstant('{localappdata}') + '\YunRemote\identity.dat' + #13#10 + #13#10 +
           '如需彻底清除，请手动删除该目录。', mbInformation, MB_OK);
end;
