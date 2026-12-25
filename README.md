# 雲远程（yunremote）

自建的远程控制与内网穿透工具：一台常开的 NAS 做服务端，电脑和手机随时连回家。

- **飞牛 NAS**：穿透服务端（ID 注册 / 打洞协调 / 中继）+ 管理面板
- **Windows**：被控端 + 主控端（采集、编码、输入、文件、剪贴板）
- **Android**：主控端（远程桌面 + 内网访问）
- 不做 iOS / macOS 端

## 现状

| 事项 | 状态 |
|---|---|
| 仓库骨架 | 已建立 |
| 网络入口方案 | 已定（见 `docs/decisions/0001-网络入口.md`） |
| 客户端 | 基于 RustDesk fork，待接入 |
| 服务端 | 上游 `hbbs`/`hbbr` 预编译二进制 + 自建管理面板 |
| 管理面板 | v0.2.0 已装到飞牛（`http://192.168.0.21:8088`），设备/配对码/WireGuard 接口实测通过，见 `docs/02-部署飞牛.md` |
| 身份模块 M1 | 已完成并双机实测：机器码 → 识别码（9 位 + Luhn 校验）、AES-GCM 与机器绑定落盘、X25519 密钥对，见 `docs/04-身份模块.md` |
| 通道模块 M2 | 已完成并双机实测：UDP 打洞直连 + TCP 中继兜底；数据面走 QUIC（加密、可靠、多路复用），见 `docs/05-通道.md` |
| 内网模块 M3 | 已完成：SOCKS5 代理 + 端口转发，用户态实现，不需要虚拟网卡与管理员权限，见 `docs/06-客户端与内网.md` |
| 远控模块 M4 | 复用 RustDesk 客户端，桌面端一键拉起，被控 ID 走自建 hbbs |
| 设备簿 M5 / 体检 M6 / 更新 M7 | 已完成：识别码即设备 ID，六项体检定位卡点，版本检查读 GitHub Release |
| 界面 M8 | 已完成：毛玻璃界面，深/浅色跟随系统，应用窗口模式、关窗后进程常驻 |
| 桌面壳 | `yunremote-desktop.exe`（被控 + 主控 + 内网，有界面），可 `--background` 后台常驻 |
| 飞牛壳 | `yunremote-node`，systemd 托管、静默无界面 |
| 安卓壳 | 未开始：需要 Android SDK 工具链，浏览器可先看面板 |
| 构建工具链 | Go 1.27.5 已装（`C:\Tools\go`），面板三端产物由 `tools/build.py` 出；Rust / Flutter / vcpkg 未装，计划走 GitHub Actions |
| Windows 安装包 | v0.4.0 已出（Inno Setup，官方简体中文语言包 + 中文许可页，免管理员），安装/运行/卸载全中文实测通过 |

## 安装（Windows 预览版）

下载 [`YunRemote-Setup-0.5.0.exe`](https://github.com/yunye88/yunremote/releases/download/v0.5.0/YunRemote-Setup-0.5.0.exe) 双击安装，装到 `%LOCALAPPDATA%\Programs\YunRemote`，不需要管理员权限。

装完有三个入口：

- **雲远程**：主程序，一个窗口里管识别码、通道、内网代理、端口转发、设备、远控、体检
- **雲远程 身份工具**：显示本机识别码、公钥、指纹采集项
- **雲远程 服务端面板**：本地起管理面板，浏览器自动打开 `127.0.0.1:8088`

装好之后第一件事：主程序「设置」里填会合服务器地址与令牌，「对方识别码」填家里那台机器的识别码（留空就是连自己，用于自测）。

卸载不删 `%LOCALAPPDATA%\YunRemote\identity.dat` —— 识别码是设备凭据，不随安装目录走。

通道自检（可选）：安装目录下有 `yunremote-peer.exe`，用来测两台机器之间能不能打洞直连、中继兜底是否正常，用法见 `docs/05-通道.md`。

自己编译安装包：`python tools\build.py`（出二进制）→ `python tools\build_installer.py`（出 Setup）。官方 Inno 包不自带简体中文语言文件，所以 `.iss` 用 `Default.isl` + `[Messages]` 覆盖成中文；`launchers\*.cmd` 刻意只用 ASCII + CRLF，否则 cmd.exe 按 OEM 代码页解析 UTF-8 时会吃掉引号导致路径被拆断。

## 架构

```
手机/电脑(客户端)  ──┐
                     ├─→ 公网入口(hbbs 协调 → 打洞直连，失败走 hbbr 中继)
家里 Windows(被控)  ──┘            ↑
                              飞牛 NAS：管理面板 / 密钥分发 / 内网访问(WireGuard)
```

设计要点：

1. **一套传输两处复用**：远程桌面与内网访问共用同一个服务端，不重复造网络层。
2. **模块只通过协议通信**：UI 只调 bridge，面板只走 API，便于后续替换实现。
3. **稳定性优先**：打洞优先、中继兜底，连接质量可视化。

## 目录

```
src/ libs/ flutter/   上游 RustDesk 内核（尽量少改）
identity/             身份模块：机器码 → 识别码、设备密钥
app/                  桌面端与节点（三个壳共用一套内核）
gateway/              内网：SOCKS5 代理 + 端口转发
channel/              通道模块：打洞直连 + 中继兜底 + 线路质量
hub/                  自建管理面板与会合/中继服务（Go）
installer/            Windows 安装包脚本（Inno Setup，全中文）
packaging/fpk/        飞牛 FPK 打包
tools/release.py      一键发版
docs/                 架构与决策记录
```

## 许可证与来源

本项目基于 [RustDesk](https://github.com/rustdesk/rustdesk)（AGPL-3.0）二次开发，整体以 **AGPL-3.0** 发布，详见 `LICENSE` 与 `NOTICE`。

使用或分发本软件时，请遵守 AGPL-3.0：保留原作者版权声明、标注修改、并以同一许可证开放源码。
