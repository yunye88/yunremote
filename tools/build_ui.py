"""把 ui-host/YunRemote.UI.cs 编译成本地窗口外壳，并把 WebView2 运行库放到 dist/ui/。

依赖三件东西，都在 build/webview2/pkg 里（NuGet 的 Microsoft.Web.WebView2）：
  lib/net462/Microsoft.Web.WebView2.Core.dll
  lib/net462/Microsoft.Web.WebView2.WinForms.dll
  runtimes/win-x64/native/WebView2Loader.dll

为什么用 csc.exe 而不是 dotnet：目标机是干净的 Win10，只有 .NET Framework 4.8，
没有 .NET SDK。csc 生成的是托管 exe，几十 KB，双击就跑。
C# 版本是 5，所以源码里不能用字符串插值、?.、表达式体成员。
"""
import os
import shutil
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PKG = os.path.join(ROOT, "build", "webview2", "pkg")
OUT = os.path.join(ROOT, "dist", "ui")
SRC = os.path.join(ROOT, "ui-host", "YunRemote.UI.cs")
ICON = os.path.join(ROOT, "installer", "icon.ico")
CSC = r"C:\Windows\Microsoft.NET\Framework64\v4.0.30319\csc.exe"


def main():
    for p in (CSC, SRC, ICON):
        if not os.path.exists(p):
            sys.exit("缺少文件: " + p)
    core = os.path.join(PKG, "lib", "net462", "Microsoft.Web.WebView2.Core.dll")
    winforms = os.path.join(PKG, "lib", "net462", "Microsoft.Web.WebView2.WinForms.dll")
    loader = os.path.join(PKG, "runtimes", "win-x64", "native", "WebView2Loader.dll")
    for p in (core, winforms, loader):
        if not os.path.exists(p):
            sys.exit("缺少 WebView2 SDK 文件: " + p)

    os.makedirs(OUT, exist_ok=True)
    exe = os.path.join(OUT, "YunRemote.UI.exe")
    cmd = [
        CSC, "/nologo", "/target:winexe", "/platform:x64", "/optimize+",
        "/out:" + exe, "/win32icon:" + ICON,
        "/r:" + core, "/r:" + winforms,
        "/r:System.dll", "/r:System.Core.dll", "/r:System.Drawing.dll", "/r:System.Windows.Forms.dll",
        SRC,
    ]
    r = subprocess.run(cmd, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if r.returncode != 0:
        print(r.stdout)
        print(r.stderr)
        sys.exit("编译失败")
    for f, dst in ((core, "Microsoft.Web.WebView2.Core.dll"),
                   (winforms, "Microsoft.Web.WebView2.WinForms.dll"),
                   (loader, "WebView2Loader.dll")):
        shutil.copy2(f, os.path.join(OUT, dst))
    # 外壳运行时读这个文件当窗口/托盘图标（比 ExtractAssociatedIcon 可靠）
    shutil.copy2(ICON, os.path.join(OUT, "icon.ico"))
    size = os.path.getsize(exe)
    print("产物     %s  (%.0f KB)" % (exe, size / 1024))
    print("运行库   %s" % OUT)


if __name__ == "__main__":
    main()
