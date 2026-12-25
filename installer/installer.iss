; 雲远程 Windows 安装包脚本（Inno Setup 6，全中文）
; 编译: python tools/build_installer.py   或   ISCC.exe /DMyAppVersion=0.5.0 installer\installer.iss
;
; 中文语言包：官方安装包不自带 ChineseSimplified.isl，本仓库自带 installer\ChineseSimplified.isl
; （取自 jrsoftware/issrc 的 Files/Languages/ChineseSimplified.isl，sha d0d44258f51aa3127fc0d1167a7c8be328a9bdcf）。
; 不要改成 compiler:Languages\ChineseSimplified.isl，那台机器上通常没有这个文件。

#ifndef MyAppVersion
  #define MyAppVersion "0.6.0"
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
; 许可页由 tools/build_installer.py 生成（中文说明 + AGPL 原文，UTF-8 BOM）
LicenseFile=LICENSE-page.txt
MinVersion=10.0

[Languages]
Name: "zhcn"; MessagesFile: "ChineseSimplified.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "附加任务："; Flags: checkedonce

[Dirs]
; 面板配置与数据落在这里，放程序目录下便于整目录搬走
Name: "{app}\server"

[Files]
Source: "..\dist\yunremote-desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-node.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-id.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-hub.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-peer.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "icon.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion isreadme
Source: "..\LICENCE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\docs\04-身份模块.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\05-通道.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\06-客户端与内网.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\07-远控.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\08-摄像头.md"; DestDir: "{app}\docs"; Flags: ignoreversion

[Icons]
; 直接指向 exe，不再套 cmd：批处理在中文 Windows 上极易被代码页搞乱，而且控制台标题是英文
Name: "{group}\雲远程"; Filename: "{app}\yunremote-desktop.exe"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"; Comment: "雲远程 主程序（被控 + 主控 + 内网）"
Name: "{group}\雲远程 身份工具"; Filename: "{app}\yunremote-id.exe"; Parameters: "show --wait"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"; Comment: "查看本机识别码与公钥"
Name: "{group}\雲远程 服务端面板"; Filename: "{app}\yunremote-hub.exe"; Parameters: "--open"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}\server"; Comment: "启动本机管理面板并打开浏览器"
Name: "{group}\身份模块说明"; Filename: "{app}\docs\04-身份模块.md"
Name: "{group}\通道模块说明"; Filename: "{app}\docs\05-通道.md"
Name: "{group}\客户端与内网说明"; Filename: "{app}\docs\06-客户端与内网.md"
Name: "{group}\远控与摄像头说明"; Filename: "{app}\docs\07-远控.md"
Name: "{group}\卸载 {#MyAppName}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\雲远程"; Filename: "{app}\yunremote-desktop.exe"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"; Comment: "雲远程 主程序"; Tasks: desktopicon
Name: "{autodesktop}\雲远程 身份工具"; Filename: "{app}\yunremote-id.exe"; Parameters: "show --wait"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}"; Comment: "查看本机识别码与公钥"; Tasks: desktopicon
Name: "{autodesktop}\雲远程 服务端面板"; Filename: "{app}\yunremote-hub.exe"; Parameters: "--open"; IconFilename: "{app}\icon.ico"; WorkingDir: "{app}\server"; Comment: "启动本机管理面板并打开浏览器"; Tasks: desktopicon

[Run]
Filename: "{app}\yunremote-desktop.exe"; Description: "立即启动雲远程"; Flags: postinstall nowait

[UninstallDelete]
; 故意不删 %LOCALAPPDATA%\YunRemote\identity.dat
; 身份文件是用户的设备凭据，卸载不等于放弃绑定关系

[Code]
// 卸载后提示：身份文件会保留
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    MsgBox('雲远程已卸载。' + #13#10 + #13#10 +
           '设备身份文件仍保留在：' + #13#10 +
           ExpandConstant('{localappdata}') + '\YunRemote\identity.dat' + #13#10 + #13#10 +
           '如需彻底清除，请手动删除该目录。', mbInformation, MB_OK);
end;
