# 雲远程（yunremote）

自建的远程控制与内网穿透工具：一台常开的 NAS（飞牛）做会合与出口，电脑和手机随时连回家。

- **飞牛 NAS**：装一个应用包就静默跑起来 —— 会合 / 打洞协调 / 中继 + 内网出口，无界面
- **Windows**：一个 exe 双角色 —— 被控端（让别人看画面、动键鼠）+ 主控端（连别的机器、进内网），Apple 风格界面，可隐藏后台
- **Android**：自带控制端 App（`YunRemote-0.9.4-android.apk`，194KB，原生外壳 + 内置控制页），也能用手机浏览器直接打开桌面端页面当 PWA 用
- 不做 iOS / macOS 端；**不做摄像头**（0.9.0 起只保留穿透与远控，录像那套已移除）

作者：**雲晔** · 仓库：[yunye88/yunremote](https://github.com/yunye88/yunremote) · 许可：AGPL-3.0

标志是一朵云：三个圆与平底做一个布尔并集，左右两肩的圆和云底相切，竖向白→淡蓝渐变、左上柔光、底部按 y 平滑加权的接触阴影，再压一层深蓝投影。桌面图标、窗口图标、界面侧栏品牌区、手机 App 图标是同一套几何（`tools/make_icon.py` 一次生成）。

## 安装

### Windows

下载 [`YunRemote-Setup-0.9.4.exe`](https://github.com/yunye88/yunremote/releases/download/v0.9.4/YunRemote-Setup-0.9.4.exe) 双击安装，装到 `%LOCALAPPDATA%\Programs\YunRemote`，不需要管理员权限，安装与运行界面全中文。

装完只有一个图标：**雲远程**。原来并排的几个入口已经收进一个程序里 ——

- 识别码、公钥在「概览」页
- 服务端面板在「服务端」页（起停按钮 + 面板本体就嵌在页面里，不用再开浏览器）
- 窗口是自带的 Win32 窗体（`ui\YunRemote.UI.exe` + WebView2），有标题栏、任务栏条目和托盘图标，不是浏览器窗口；关窗缩小到托盘，托盘菜单里「退出程序」才是真退出
- 标题栏跟随系统深浅色：系统切深色，标题栏也跟着变深，不用重启程序

想让桌面图标更干净（去掉快捷方式左下角那个小箭头，全用户级，可还原）：

```powershell
powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1           # 去掉箭头
powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1 -Restore  # 还原
```

### 飞牛 NAS（fnOS）

应用中心 → 手动安装 → 选 `yunremote-0.9.4.fpk`。包没上架商店，属于第三方未签名包，安装时会弹一次安全提示，点继续即可。

装完的效果：

- 应用出现在应用中心，名字 **雲远程**，开机自启，停止/启动/卸载都跟其他应用一样管
- 后台跑两个进程：`yunremote-hub`（:8088 会合 / 中继 / 面板）与 `yunremote-node`（穿透出口，UDP 43000）
- 访问令牌在 `/vol3/@appdata/yunremote/token.txt`（也在同目录 `config.json` 的 `token` 字段），桌面端「设置 → 连接」填这个令牌
- 日志 `/vol3/@appdata/yunremote/info.log`；识别码沿用旧机器码，重装不会变

命令行安装（没有图形界面时）：

```bash
sudo appcenter-cli install-fpk yunremote-0.9.4.fpk -v 3
sudo appcenter-cli start yunremote
```

> 坑：应用中心会按 `appname` 创建一个同名系统用户。如果这台机器以前手工建过 `yunremote` 用户（老的手工部署），安装会报 `10150`，先 `sudo userdel yunremote` 再装。

### Android

两种用法，任选：

**① 装 App（推荐）**

下载 [`YunRemote-0.9.4-android.apk`](https://github.com/yunye88/yunremote/releases/download/v0.9.4/YunRemote-0.9.4-android.apk)，传到手机点开安装（第三方自签包，系统会提示「未知来源」，允许一次即可）。支持 Android 5.0 以上，鸿蒙 4.x 也装得上。

- 首页「扫描同一 Wi-Fi」会直接列出这个网络里开着「雲远程」的电脑（最近版本号、是否允许手机访问一起带出来），点一下填地址，补六位访问码就能连
- 也可以「粘贴电脑上的链接」：把桌面端「概览 → 手机访问」那行 `http://192.168.0.60:8899/?k=271828` 复制过来，地址和访问码自动拆好
- 设备会记住，卡片上有「在线 / 不在线」小字，长按可以删
- 点进控制页是全屏沉浸、屏幕常亮，返回键先退页面再退出
- 「设置」里能选跟随系统 / 浅色 / 深色，关于页有版本、作者、GitHub 仓库与协议

**② 不装 App**

手机浏览器打开桌面端「概览 → 手机访问」给的地址（带访问码），可加到主屏当 PWA 用。

> 手机端要能连，电脑端必须打开「设置 → 允许手机访问」并记下六位访问码；没打开时 App 里会显示「未开手机访问」。局域网发现走 `GET /api/ping`，这个接口只回应用名、版本、设备名和开关状态，不含识别码与令牌。

## 第一次用的顺序

1. 「设置 → 连接」填会合服务器地址（`http://192.168.0.21:8088`）与面板令牌
2. 「设置 → 本机作为被控」打开「允许别人连进来」；要让人远程操作就再打开「允许看画面」「允许操作鼠标键盘」
3. 「设置 → 手机访问」打开后重启软件，手机打开面板给的地址即可远控
4. 「远控」页填对方识别码 → 开始观看

### 双击之后会发生什么

双击 **雲远程** 直接出主界面，不会弹黑框控制台，也不会因为多双击几次报端口冲突：

- 程序是 GUI 子系统，没有控制台窗口；日志写到 `%LOCALAPPDATA%\YunRemote\logs\desktop.log`（超 2 MB 自动滚一份 `.1`）
- 已有实例在跑时，再双击只会把现有窗口调到前面，不会再起第二套服务
- 窗口没出来先看上面那份日志；也可以用浏览器直接开 `http://127.0.0.1:8899/` 核对内核是否活着

卸载不删 `%LOCALAPPDATA%\YunRemote\identity.dat` —— 识别码是设备凭据，不随安装目录走。

## 功能现状

| 模块 | 状态 |
|---|---|
| 身份 M1 | 机器码 → 10 位识别码（含 Luhn 校验）、AES-GCM 与机器绑定落盘、X25519 密钥对，见 `docs/04-身份模块.md` |
| 通道 M2 | UDP 打洞直连 + TCP 中继兜底，数据面 QUIC（加密、可靠、多路复用），见 `docs/05-通道.md` |
| 内网 M3 | SOCKS5 代理 + 端口转发，用户态，不装虚拟网卡、不要管理员，见 `docs/06-客户端与内网.md` |
| 远控 M4 | **自研**画面 + 输入：被控端 GDI 截屏 → 缩放 → JPEG 顺着同一条 QUIC 通道推给主控端，主控端把鼠标键盘事件回送注入，见 `docs/07-远控.md` |
| 文件 M10 | 在对端机器上翻目录、下载、上传，`xfer` 模块自己守边界（只许在用户目录与各磁盘内，系统目录拒绝写入），见 `docs/09-文件传输.md` |
| 剪贴板 M11 | 纯文本互传（单次 1 MB），`clip` 模块用 user32 老接口直接读写，见 `docs/10-剪贴板.md` |
| 直连 M12 | 连线码直连：两边各问 STUN 拿公网映射，把 34 字符的码互相发过去，同时打洞建立 QUIC，不经过会合服务器，见 `docs/11-连线码直连.md` |
| 多显示器 M13 | 被控端枚举所有屏幕（`EnumDisplayMonitors`），主控端下拉选第几块 |
| 设备簿 M5 / 体检 M6 / 更新 M7 | 识别码即设备 ID；六项体检定位卡点；版本检查读 GitHub Release |
| 界面 M8 | Apple HIG + Liquid Glass：分层灰阶、毛玻璃、圆角卡片、矢量线性图标，深/浅色跟随系统；手机宽度自动变底部标签栏 |
| 桌面壳 | `yunremote-desktop.exe`（被控 + 主控 + 远控 + 内网，有界面），`--background` 后台常驻，关窗进程不停 |
| 飞牛壳 | 应用包 `yunremote.fpk`：`hub`（会合 / 中继 / 面板）+ `node`（穿透出口），静默无界面，应用中心托管启停与自启 |
| 手机壳 | PWA：`manifest.webmanifest` + 图标，添加到主屏后像 App 一样全屏；访问受六位访问码保护 |
| Windows 安装包 | Inno Setup，官方简体中文语言包 + 中文许可页，免管理员；单图标安装、原生窗口、面板内置已实测 |

## 架构

```
              ┌──────────── 飞牛 NAS（192.168.0.21）───────────┐
              │  yunremote-hub  :8088  登记 / 打洞协调 / 面板   │
              │  yunremote-node        内网出口（穿透）         │
              └───────────────▲───────────────────────────────┘
                              │ 登记 + 交换地址（HTTP）
   家里 Windows（被控端）──────┼──────► 主控端（电脑 / 手机）
   GDI 截屏 + 输入注入          │       看画面 + 发输入
              └──── QUIC 通道（先打洞直连，打不通走中继）────►
```

设计要点：

1. **一条通道复用所有功能**：内网连接、端口转发、远控画面、远控输入、文件、剪贴板都是同一条 QUIC 通道上的不同「流」，靠流首字节的命令字分流，不需要为每个功能单开端口。
2. **模块只通过协议通信**：`identity` / `channel` / `gateway` / `rd` / `xfer` / `clip` 各自独立 `go.mod`，界面只调本机 HTTP 接口。
3. **稳定性优先**：打洞优先、中继兜底；通道断了自动重拨；被控端反复开关不会把 UDP 端口占死。
4. **零配置优先**：默认只连自己家那台飞牛，不需要域名、DDNS、端口映射，也不需要 VPS。

## 目录

```
app/                  三个壳共用一套内核（desktop / node）
  internal/core/      配置、身份、通道客户端、体检、更新
  internal/ui/        界面（内嵌 HTML，Apple 风格）
identity/             身份模块：机器码 → 识别码、设备密钥
channel/              通道：打洞直连 + 中继兜底 + QUIC 数据面
gateway/              内网：SOCKS5 代理 + 端口转发 + 流分流钩子
rd/                   远控：多屏截屏、缩放、JPEG、输入注入（纯 syscall，无第三方客户端）
xfer/                 文件：列目录、下载、上传（自带路径边界与原子落盘）
clip/                 剪贴板：纯文本 get/set（Windows 走 user32）
hub/                  管理面板与会合/中继服务（Go）
android/              安卓控制端（Java + 系统控件，无第三方依赖；res/ 图标由脚本生成）
fpk/yunremote/        飞牛应用包源目录（manifest / config / cmd / app / 图标）
installer/            Windows 安装包脚本（Inno Setup，全中文）
packaging/            旧的 systemd 单元（手工部署用，已被应用包取代）
tools/                构建、打包、发版脚本
docs/                 架构与决策记录
```

## 自己编译

```powershell
$env:GOPROXY="https://goproxy.cn,direct"
python tools\build.py hub id peer desktop node     # 出二进制到 dist/
python tools\build_installer.py                    # 出 Windows 安装包
python tools\gen_fpk.py                            # 出飞牛包源目录 + dist\yunremote-<ver>.fpk
python tools\build_ui.py                           # 出原生外壳 ui\YunRemote.UI.exe
python tools\make_android_icons.py                 # 出安卓各尺寸图标（云朵，与桌面图标同源）
python tools\build_android.py                      # 出 dist\YunRemote-<ver>-android.apk
```

安卓端不用 Gradle：`aapt2` 出资源与 `R.java` → `javac`（JDK 8）→ `d8` 转 dex → `zipalign` → `apksigner`，四步都在 `tools/build_android.py` 里。默认找 `C:\Tools\android-sdk`（`build-tools/34.0.0` + `platforms/android-34`），可用环境变量 `ANDROID_SDK` 覆盖；`d8` 与 `apksigner` 需要 JDK 11+（默认吃 `C:\Tools\jdk17`，可用 `JAVA17_HOME` 指定）。

签名密钥在本地 `android/keystore/yunremote.jks`（不进仓库，请自行备份）。脚本发现没有会自动生成一副；**换了密钥就必须先卸载旧版再装**，否则系统会报签名冲突。

飞牛应用包要装到机器上时，在 NAS 上打一次包（会补 checksum）：

```bash
tar -xzf yunremote-0.9.4.fpk -C /tmp/ypkg
fnpack build -d /tmp/ypkg --nosign          # 出 /tmp/yunremote.fpk
sudo appcenter-cli install-fpk /tmp/yunremote.fpk -v 3
```

## 版本变化

- **0.9.4**：新增**安卓控制端 App**（`dist/YunRemote-0.9.4-android.apk`，194KB，原生外壳 + 内置控制页，全中文、Apple 风格、跟随系统深浅；局域网发现、设备记忆、在线状态、粘贴链接自动拆分）；桌面端新增无鉴权的 `GET /api/ping`（只回应用名/版本/设备名/开关，供同一 Wi-Fi 发现）；手机端底部标签栏改为单行不换行
- **0.9.3**：标志改回云朵（更细的体积渐层与柔和投影，桌面/任务栏/侧栏/PWA 图标同一朵）；窗口标题栏跟随系统深浅色（DwmSetWindowAttribute，切主题实时生效）；侧栏节奏收紧，1080p 默认窗口下页脚完整可见；日志区滚动条改成细的深色条；新增 tools\no_shortcut_arrow.ps1 去掉快捷方式左下角小箭头（可 -Restore 还原）
- **0.9.2**：修小窗口下侧栏页脚被窗口底边裁切（侧栏可自行滚动）、内容区滚动条可见；飞牛端升级需先停应用再重装（`appcenter-cli` 不支持同包原地升级）
- **0.9.1**：飞牛应用包（应用中心手动安装 / CLI 安装都能用，带令牌与识别码迁移）；桌面图标换成图形标志并与界面一致；侧栏显示作者与仓库链接；导航图标改为矢量；摄像头模块整体移除
- **0.8.3**：图标按路径缓存导致的旧图标问题修复；`ExtractAssociatedIcon` 白底占位修复
- **0.8.1**：双击不再弹控制台、重复双击不抢端口

## 许可证与来源

以 **AGPL-3.0** 发布，详见 `LICENSE` 与 `NOTICE`。早期曾 fork [RustDesk](https://github.com/rustdesk/rustdesk)（AGPL-3.0）复用其远控思路与部分界面素材；0.6.0 起远控改为本仓库自研实现（`rd/`），不再依赖外部客户端。
