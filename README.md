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
| 构建工具链 | Go 1.27.5 已装（`C:\Tools\go`），面板三端产物由 `tools/build.py` 出；Rust / Flutter / vcpkg 未装，计划走 GitHub Actions |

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
hub/                  自建管理面板（Go）
packaging/fpk/        飞牛 FPK 打包
tools/release.py      一键发版
docs/                 架构与决策记录
```

## 许可证与来源

本项目基于 [RustDesk](https://github.com/rustdesk/rustdesk)（AGPL-3.0）二次开发，整体以 **AGPL-3.0** 发布，详见 `LICENSE` 与 `NOTICE`。

使用或分发本软件时，请遵守 AGPL-3.0：保留原作者版权声明、标注修改、并以同一许可证开放源码。
