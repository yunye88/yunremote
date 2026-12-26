# 雲远程（yunremote）

自建的远程控制与内网穿透工具：一台常开的 NAS（飞牛）做会合与出口，电脑和手机随时连回家。

- **飞牛 NAS**：只做穿透服务端（登记 / 打洞协调 / 中继）+ 管理面板，静默无界面
- **Windows**：一个 exe 双角色 —— 被控端（让别人看画面、动键鼠）+ 主控端（连别的机器、进内网），带 Apple 风格界面，可隐藏后台
- **Android**：主控端，用手机浏览器打开桌面端页面即可（PWA，可添加到主屏），不另做 APK
- 不做 iOS / macOS 端

## 安装（Windows 预览版）

下载 [`YunRemote-Setup-0.8.3.exe`](https://github.com/yunye88/yunremote/releases/download/v0.8.3/YunRemote-Setup-0.8.3.exe) 双击安装，装到 `%LOCALAPPDATA%\Programs\YunRemote`，不需要管理员权限，安装与运行界面全中文。

装完只有一个入口：**雲远程**。原来并排的三个图标已经收进一个程序里 ——

- 识别码、公钥在「概览」页
- 服务端面板在「服务端」页（起停按钮 + 面板本体就嵌在页面里，不用再开浏览器）
- 窗口是自带的 Win32 窗体（`ui\YunRemote.UI.exe` + WebView2），有标题栏、任务栏条目和托盘图标，不是浏览器窗口；关窗缩小到托盘，托盘菜单里「退出程序」才是真退出

第一次用的顺序：

1. 「设置 → 连接」填会合服务器地址（`http://192.168.0.21:8088`）与面板令牌
2. 「设置 → 本机作为被控」打开「允许别人连进来」；要让人远程操作就再打开「允许看画面」「允许操作鼠标键盘」
3. 「设置 → 手机访问」打开后重启软件，手机同一 Wi-Fi 下打开面板给的地址（带访问码）即可远控或看摄像头
4. 「远控」页填对方识别码 → 开始观看

### 双击之后会发生什么

0.8.1 起双击 **雲远程** 直接出主界面，**不会再弹黑框控制台**，也不会因为多双击几次报端口冲突：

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
| 远控 M4 | **自研**画面 + 输入：被控端 GDI 截屏 → 缩放 → JPEG 顺着同一条 QUIC 通道推给主控端，主控端把鼠标键盘事件回送注入；界面里直接看画面、直接点，见 `docs/07-远控.md` |
| 文件 M10 | 在对端机器上翻目录、下载、上传：走同一条通道，`xfer` 模块自己守边界（只许在用户目录与各磁盘内，系统目录拒绝写入），上传先写 `.yrtmp` 再改名，见 `docs/09-文件传输.md` |
| 剪贴板 M11 | 纯文本互传（单次 1 MB），`clip` 模块用 user32 老接口直接读写，见 `docs/10-剪贴板.md` |
| 直连 M12 | 连线码直连：两边各问 STUN 拿公网映射，把 34 字符的码互相发过去，同时打洞建立 QUIC，不经过会合服务器；对称 NAT 下会明确提示回到会合服务器，见 `docs/11-连线码直连.md` |
| 多显示器 M13 | 被控端枚举所有屏幕（`EnumDisplayMonitors`），主控端下拉选第几块，副屏也能看 |
| 摄像头 M9 | 飞牛节点用 ffmpeg 把 RTSP/HTTP 流按段切片录到 `/vol1/1000/camera/<名字>/`，界面里按摄像头浏览、回放（支持拖进度），见 `docs/08-摄像头.md` |
| 设备簿 M5 / 体检 M6 / 更新 M7 | 识别码即设备 ID；六项体检定位卡点；版本检查读 GitHub Release |
| 界面 M8 | Apple HIG + Liquid Glass：分层灰阶、毛玻璃、圆角卡片、分段控件，深/浅色跟随系统；手机宽度自动变底部标签栏 |
| 桌面壳 | `yunremote-desktop.exe`（被控 + 主控 + 远控 + 内网，有界面），`--background` 后台常驻，关窗进程不停 |
| 飞牛壳 | `yunremote-node`，systemd 托管、静默无界面，兼做内网出口与摄像头录像 |
| 手机壳 | PWA：`manifest.webmanifest` + 图标，添加到主屏后像 App 一样全屏；访问受六位访问码保护 |
| Windows 安装包 | Inno Setup，官方简体中文语言包 + 中文许可页，免管理员；0.8.0 单图标安装、原生窗口、面板内置已实测 |

## 架构

```
              ┌──────────── 飞牛 NAS（192.168.0.21）────────────┐
              │  yunremote-hub  :8088  登记 / 打洞协调 / 面板    │
              │  yunremote-node        内网出口 + 摄像头录像     │
              └───────────────▲────────────────────────────────┘
                              │ 登记 + 交换地址（HTTP）
   家里 Windows（被控端）──────┼──────► 主控端（电脑 / 手机）
   GDI 截屏 + 输入注入          │       看画面 + 发输入
              └──── QUIC 通道（先打洞直连，打不通走中继）────►
```

设计要点：

1. **一条通道复用所有功能**：内网连接、端口转发、远控画面、远控输入都是同一条 QUIC 通道上的不同「流」，靠流首字节的命令字分流，不需要为每个功能单开端口。
2. **模块只通过协议通信**：`identity` / `channel` / `gateway` / `rd` / `camera` 各自独立 `go.mod`，界面只调本机 HTTP 接口。
3. **稳定性优先**：打洞优先、中继兜底；通道断了自动重拨；被控端反复开关不会把 UDP 端口占死。
4. **零配置优先**：默认只连自己家那台飞牛，不需要域名、DDNS、端口映射，也不需要 VPS。

## 目录

```
app/                  三个壳共用一套内核（desktop / node）
  internal/core/      配置、身份、通道客户端、体检、更新
  internal/ui/        界面（内嵌 HTML，Apple 风格）
  internal/camera/    摄像头录像（ffmpeg 切片）
identity/             身份模块：机器码 → 识别码、设备密钥
channel/              通道：打洞直连 + 中继兜底 + QUIC 数据面
gateway/              内网：SOCKS5 代理 + 端口转发 + 流分流钩子
rd/                   远控：多屏截屏、缩放、JPEG、输入注入（纯 syscall，无第三方客户端）
xfer/                 文件：列目录、下载、上传（自带路径边界与原子落盘）
clip/                 剪贴板：纯文本 get/set（Windows 走 user32）
hub/                  管理面板与会合/中继服务（Go）
installer/            Windows 安装包脚本（Inno Setup，全中文）
packaging/            systemd 单元 / 飞牛打包
tools/                构建、部署、发版脚本
docs/                 架构与决策记录
```

## 自己编译

```powershell
$env:GOPROXY="https://goproxy.cn,direct"
python tools\build.py hub id peer desktop node     # 出二进制到 dist/
python tools\build_installer.py                    # 出 Windows 安装包
```

飞牛部署：

```bash
sudo install -m 755 yunremote-node-linux-amd64 /opt/yunremote/bin/yunremote-node
sudo install -m 755 yunremote-hub-linux-amd64  /opt/yunremote/yunremote-hub
sudo systemctl restart yunremote-hub yunremote-node
```

## 许可证与来源

以 **AGPL-3.0** 发布，详见 `LICENSE` 与 `NOTICE`。早期曾 fork [RustDesk](https://github.com/rustdesk/rustdesk)（AGPL-3.0）复用其远控思路与部分界面素材；0.6.0 起远控改为本仓库自研实现（`rd/`），不再依赖外部客户端。
