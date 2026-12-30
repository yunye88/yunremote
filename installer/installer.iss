; 雲远程 Windows 安装包脚本（Inno Setup 6，全中文）
; 编译: python tools/build_installer.py   或   ISCC.exe /DMyAppVersion=0.5.0 installer\installer.iss
;
; 中文语言包：官方安装包不自带 ChineseSimplified.isl，本仓库自带 installer\ChineseSimplified.isl
; （取自 jrsoftware/issrc 的 Files/Languages/ChineseSimplified.isl，sha d0d44258f51aa3127fc0d1167a7c8be328a9bdcf）。
; 不要改成 compiler:Languages\ChineseSimplified.isl，那台机器上通常没有这个文件。

#ifndef MyAppVersion
  #define MyAppVersion "2.0.0"
#endif

#define MyAppName "雲远程"
#define MyAppPublisher "yunye88"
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
; 5.0 起安装需要管理员：要注册「组网内核宿主」服务（提权只在安装时一次）
PrivilegesRequired=admin
OutputDir=..\dist
OutputBaseFilename=YunRemote-Setup-{#MyAppVersion}
SetupIconFile=icon.ico
UninstallDisplayIcon={app}\assets\icon.ico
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
; 组网服务的公共数据目录（凭据、控制令牌、日志），服务以 SYSTEM 身份读写
Name: "{commonappdata}\YunRemote"

[Files]
Source: "..\dist\yunremote-desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
; 5.0 组网内核宿主（Windows 服务）：装好后桌面端开关组网不再需要管理员
Source: "..\dist\yunremote-mesh.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-node.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-id.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-hub.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\yunremote-peer.exe"; DestDir: "{app}"; Flags: ignoreversion
; 5.0 核心模块：组网内核与虚拟网卡驱动，必须和 yunremote-desktop.exe 同目录
Source: "..\vendor\easytier\easytier-core.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\vendor\easytier\wintun.dll"; DestDir: "{app}"; Flags: ignoreversion
; easytier-core 直接依赖 Packet.dll（缺它启动会报 0xc0000135）；WinDivert64.sys 供其流量接管用
Source: "..\vendor\easytier\Packet.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\vendor\easytier\WinDivert64.sys"; DestDir: "{app}"; Flags: ignoreversion
; 5.1 高清画面：被控端用本机显卡编码 H.265/H.264，ffmpeg 随包分发
Source: "..\dist\ffmpeg\*"; DestDir: "{app}\ffmpeg"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\dist\ui\YunRemote.UI.exe"; DestDir: "{app}\ui"; Flags: ignoreversion
Source: "..\dist\ui\Microsoft.Web.WebView2.Core.dll"; DestDir: "{app}\ui"; Flags: ignoreversion
Source: "..\dist\ui\Microsoft.Web.WebView2.WinForms.dll"; DestDir: "{app}\ui"; Flags: ignoreversion
Source: "..\dist\ui\WebView2Loader.dll"; DestDir: "{app}\ui"; Flags: ignoreversion
Source: "icon.ico"; DestDir: "{app}"; Flags: ignoreversion
; 快捷方式指向 assets\icon.ico：Windows 按图标路径缓存，路径变了才会立刻换新图标
Source: "icon.ico"; DestDir: "{app}\assets"; Flags: ignoreversion
Source: "icon.ico"; DestDir: "{app}\ui"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion isreadme
Source: "..\LICENCE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\docs\04-身份模块.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\05-通道.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\06-客户端与内网.md"; DestDir: "{app}\docs"; Flags: ignoreversion
Source: "..\docs\07-远控.md"; DestDir: "{app}\docs"; Flags: ignoreversion

[InstallDelete]
; 0.7.0 起三个图标合成一个：清掉老版本留下的两个独立快捷方式
Type: files; Name: "{group}\雲远程 身份工具.lnk"
Type: files; Name: "{group}\雲远程 服务端面板.lnk"
Type: files; Name: "{autodesktop}\雲远程 身份工具.lnk"
Type: files; Name: "{autodesktop}\雲远程 服务端面板.lnk"

[Icons]
; 直接指向 exe，不再套 cmd：批处理在中文 Windows 上极易被代码页搞乱，而且控制台标题是英文
; 桌面上只留一个「雲远程」：身份信息在概览页，服务端面板在主程序里（客户区 → 服务端）
Name: "{group}\雲远程"; Filename: "{app}\yunremote-desktop.exe"; IconFilename: "{app}\assets\icon.ico"; WorkingDir: "{app}"; Comment: "雲远程（被控 + 主控 + 内网 + 服务端）"
Name: "{group}\身份模块说明"; Filename: "{app}\docs\04-身份模块.md"
Name: "{group}\通道模块说明"; Filename: "{app}\docs\05-通道.md"
Name: "{group}\客户端与内网说明"; Filename: "{app}\docs\06-客户端与内网.md"
Name: "{group}\远控说明"; Filename: "{app}\docs\07-远控.md"
Name: "{group}\卸载 {#MyAppName}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\雲远程"; Filename: "{app}\yunremote-desktop.exe"; IconFilename: "{app}\assets\icon.ico"; WorkingDir: "{app}"; Comment: "雲远程"; Tasks: desktopicon

[Run]
; 装完顺手让资源管理器重读图标缓存，不然桌面/开始菜单可能还挂着上一版的图
Filename: "{sys}\ie4uinit.exe"; Parameters: "-show"; Flags: runhidden nowait
Filename: "{app}\yunremote-mesh.exe"; Parameters: "-install"; StatusMsg: "正在注册组网服务（只需一次）..."; Flags: runhidden waituntilterminated
Filename: "{app}\yunremote-desktop.exe"; Description: "立即启动雲远程"; Flags: postinstall nowait

[UninstallRun]
; 卸载前先把服务停掉并删除，否则服务占用文件删不干净
Filename: "{app}\yunremote-mesh.exe"; Parameters: "-uninstall"; RunOnceId: "StopMeshSvc"; Flags: runhidden waituntilterminated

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
