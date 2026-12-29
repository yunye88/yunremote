# 雲远程（yunremote）

<p align="center"><img src="assets/logo.svg" width="260" alt="雲远程"></p>

自建的远程控制工具：一台常开的 NAS（飞牛）做会合与账号中心，电脑和手机随时连回家。没有广告位、没有会员墙、没有「升级企业版」——打开就是自己的设备。

**4.0 这一版长什么样**

- **先过账号门，再进软件**：双击图标先出登录页（账号 + 口令，可注册新账号、可用恢复码自助找回）；进去才是主界面，没登录看不到设备，也没法发起远控
- **三栏主控端**：左栏导航（品牌区 / 账号卡 / 远程协助 / 设备列表 / 账户 / 设置 / 底部本机识别码），中栏是账号下的设备目录（搜索、刷新、添加本机，最近 / 全部 / 识别码三个标签），右栏是属性面板——**点了设备才展开**它的识别码、访问码、在线状态与三个入口，不再一屏塞满所有功能；**账户与设置两页不切右栏**，菜单点开就在中栏原位展开表单
- **三个入口，别的一概不放**：桌面控制（看画面 + 动键鼠）、桌面远程观看（只看不动，适合巡检演示）、远程文件（双向浏览 / 上传 / 下载）；下面只跟一条本机操作记录
- **8 位识别码**：`8021 9132` 两段式纯数字，好念好记；末位是 Luhn 校验，抄错了当场提示
- **账号数据在自己家里**：账号服务（Go + 纯 Go SQLite）跑在飞牛的 `:8090`，库就是 `/vol3/@appdata/yunremote/data/account.db` 一个文件。注册、登录、改口令、恢复码、授权、会话全在这一套里；密码 argon2id（m=64MiB, t=3, p=4），令牌只存 SHA-256，不依赖任何第三方云
- **能挂自己的域名**：飞牛上一条命令给它挂反向代理（`tools/fnos-account-proxy.sh`），桌面端把「账号服务地址」填成 `https://你的域名` 就能在外面登录
- **界面**：Apple HIG 风格、深浅色跟随系统、全中文；品牌标志是一朵大云带一朵小云，和桌面图标同一套几何
- 不做 iOS / macOS 端

作者：**雲晔** · 仓库：[yunye88/yunremote](https://github.com/yunye88/yunremote) · 许可：AGPL-3.0

标志是一朵云加一朵远处的云：主云用一条三次贝塞尔闭合成「单峰 + 左肩 + 平底圆角」的干净轮廓（不是几个圆拼出来的，所以缩到 16px 也不糊），竖向白→淡蓝体积渐变、左上柔光、底部接触暗部、下面一层深蓝柔影；远端那朵小云按 0.62 倍缩到右上角、60% 白，靠大小和深浅拉开前后关系，缩到小尺寸时它自然淡出，不另外改几何。品牌色用 Apple 系统色（#54B8FF → #0A6BE8 → #0A56C4），底色是超椭圆连续圆角。桌面图标、窗口图标、界面品牌区、手机 App 图标、README 里的横版标志都是同一套几何（`tools/make_icon.py` 一次生成）。

## 安装

### Windows

下载 [`YunRemote-Setup-4.0.1.exe`](https://github.com/yunye88/yunremote/releases/download/v4.0.1/YunRemote-Setup-4.0.1.exe) 双击安装，装到 `%LOCALAPPDATA%\Programs\YunRemote`，不需要管理员权限，安装与运行界面全中文。

装完只有一个图标：**雲远程**。双击它 ——

- 先出登录页：账号 + 口令，没有账号就点「注册新账号」，忘了口令就点「用恢复码找回」
- 登录进主界面是三栏：左导航、中设备列表、右属性面板；点一台设备，右栏才出现它的识别码、访问码、在线状态和桌面控制 / 桌面远程观看 / 远程文件三个入口
- 窗口是自带的 Win32 窗体（`ui\YunRemote.UI.exe` + WebView2），有标题栏与任务栏条目，不是浏览器窗口；启动时不弹任何黑色控制台窗口
- 标题栏与界面跟随系统深浅色，系统切深色不用重启程序

想让桌面图标更干净（去掉快捷方式左下角那个小箭头，全用户级，可还原）：

```powershell
powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1           # 去掉箭头
powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1 -Restore  # 还原
```

### 飞牛 NAS（fnOS）

应用中心 → 手动安装 → 选 `yunremote-4.0.1.fpk`。包没上架商店，属于第三方未签名包，安装时会弹一次安全提示，点继续即可。

装完的效果：

- 应用出现在应用中心，名字 **雲远程**，开机自启，停止/启动/卸载都跟其他应用一样管
- **飞牛桌面直接出现「雲远程 管理台」图标**，点开就在飞牛窗口里进管理台，不用记端口、不用开浏览器（包内 `ui/config` + manifest `desktop_uidir`，见 [14-节点管理台.md](docs/14-节点管理台.md)）
- 后台跑三个进程：`yunremote-hub`（:8088 会合 / 中继 / 面板）、`yunremote-node`（穿透出口，UDP 43000）、`easytier-core`（组网内核，TUN `10.144.144.1`）
- **组网所需的环境由安装包自己配好**：给 `easytier-core` 授 `cap_net_admin,cap_net_raw`（建 TUN 用）、在 `/etc/sudoers.d/` 放一条只允许执行 `yunremote-net` 的免密规则、并把放行脚本链到 `/usr/local/sbin/`。装完不用手工改防火墙
- 组网跑起来后，`hub` 每 30 秒自检一次虚拟网放行状态（`iptables -I INPUT -i tun0 -d 10.144.144.0/24 -j ACCEPT`），缺了会自己补；面板 `/api/mesh` 里的 `net_ready`、`net_helper`、`net_checked` 就是这套自检的结果
- 访问令牌在 `/vol3/@appdata/yunremote/token.txt`（也在同目录 `config.json` 的 `token` 字段），桌面端「设置 → 连接」填这个令牌
- 日志 `/vol3/@appdata/yunremote/info.log`，组网内核日志在同目录 `data/mesh.log`

命令行安装（没有图形界面时）：

```bash
sudo appcenter-cli install-fpk yunremote-4.0.1.fpk -v 3
sudo appcenter-cli start yunremote
```

> 两条实测坑：① 应用中心会按 `appname` 创建一个同名系统用户，如果这台机器以前手工建过 `yunremote` 用户（老的手工部署），安装会报 `10150`，先 `sudo userdel yunremote` 再装。② 同一个版本号重装时 `install-fpk` 会直接返回"已安装"不覆盖，要换新包必须先 `appcenter-cli uninstall yunremote`（应用数据在 `@appdata` 里会留着）。

### Android

两种用法，任选：

**① 装 App（推荐）**

下载 [`YunRemote-4.0.1-android.apk`](https://github.com/yunye88/yunremote/releases/download/v4.0.1/YunRemote-4.0.1-android.apk)，传到手机点开安装（第三方自签包，系统会提示「未知来源」，允许一次即可）。支持 Android 5.0 以上，鸿蒙 4.x 也装得上。

- **不在家也能连（2.0.0）**：首页「外网通道」卡片点「开启」，系统授权一次 VPN，手机就进了家里的虚拟网。4G、公司网、别人家 Wi-Fi 下，`192.168.0.x:8899` 和连自家 Wi-Fi 时一样用
- 首页「扫描同一 Wi-Fi」会直接列出这个网络里开着「雲远程」的电脑（最近版本号、是否允许手机访问一起带出来），点一下填地址，补六位访问码就能连
- 也可以「粘贴电脑上的链接」：把桌面端「概览 → 手机访问」那行 `http://192.168.0.60:8899/?k=271828` 复制过来，地址和访问码自动拆好
- 设备会记住，卡片上有「在线 / 不在线」小字，长按可以删
- 点进控制页是全屏沉浸、屏幕常亮，返回键先退页面再退出
- 「设置」里能选跟随系统 / 浅色 / 深色，关于页有版本、作者、GitHub 仓库与协议

**② 不装 App**

手机浏览器打开桌面端「概览 → 手机访问」给的地址（带访问码），可加到主屏当 PWA 用。

> 手机端要能连，电脑端必须打开「设置 → 允许手机访问」并记下六位访问码；没打开时 App 里会显示「未开手机访问」。局域网发现走 `GET /api/ping`，这个接口只回应用名、版本、设备名和开关状态，不含识别码与令牌。

## 外网访问（2.0.0：手机端内置组网）

### 为什么以前不行

家里宽带就算有公网地址，上游网关往往把常用端口全挡了。实测这台家宽（湖北电信）的 `8088 / 21115 / 21116 / 21117` 从公网访问一律返回 `503 server: envoy`，`80 / 443 / 8080` 直接超时——也就是说，把 `hub` 和穿透出口都放在家里的老架构，出门就必然连不上，做端口映射也没用。

### 现在怎么做的

不再依赖任何入站端口，改成**反向组网**：

```
手机（4G / 任何网络）          公网公共节点（打洞 / 中继）        家里
   │                                  │                        NAS: easytier-core
   └──── EasyTier 虚拟网 10.144.144.0/24 ──────────────────────► TUN 10.144.144.1
                                         宣告 192.168.0.0/24 子网
                                                                  │
                                                          192.168.0.60:8899
                                                          （家里的 Windows）
```

- NAS 上的组网内核连 4 个社区公共节点，和手机客户端在同一个虚拟网里互相找到
- NAS 把 `192.168.0.0/24` 作为**子网代理**宣告出去，虚拟网里的成员访问 `192.168.0.x` 时，包会被送到 NAS，再由 NAS 转进家庭局域网
- 打洞成功就走 P2P 直连；打不通会自动降级到公共节点中继，不会卡死
- 桌面端**不建 TUN、不要管理员权限**，组网只跑在 NAS 上

### 手机上怎么用（2.0.0 起：一个 App 就够）

1. 装好 App，打开首页，中间那张「外网通道」卡片点「开启」
2. 第一次会弹系统的 VPN 授权（App 要建 TUN 接口），允许一次，以后不再问
3. 卡片状态变成「已连接 · 10.144.144.xxx」就说明进了虚拟网。此时手机在 4G、公司 Wi-Fi 还是别人的热点都一样，设备卡里的 `192.168.0.x` 地址可以直接连
4. 不想用就点「关闭」，虚拟网退出，手机恢复走原来的网络

要点：

- 这个通道**只接管两个网段**（`10.144.144.0/24` 与 `192.168.0.0/24`），不接管全局流量、不改 DNS，开着照常上网
- 组网内核已经编进 App（`lib/arm64-v8a/libeasytier_android_jni.so`），不用再另装客户端
- 网络名、密码、公共节点、本机虚拟 IP（按设备指纹固定）都在 App 里备好了，不用手抄
- 前台会有一条常驻通知，这是 Android 对 VPN 类服务的硬性要求；在系统里划掉 App，通道就断

> 2.0.0 之前要先单独装 EasyTier 官方客户端，把面板 `/api/mesh` 给的三样（`network_name` / `secret` / `peers`）手抄进去、虚拟 IP 留空让它自己分配。这套老办法现在仍然能用，只是没必要了。

### NAS 上怎么核对

```bash
T=$(sudo cat /vol3/@appdata/yunremote/token.txt)
curl -s -H "X-Token: $T" http://127.0.0.1:8088/api/mesh | python3 -m json.tool
```

要看到 `running=true`、`net_ready=true`、`net_helper=true`，`net_checked` 是最近一次自检的时间；`last_error` 为空。再看 `ip -br addr show tun0` 应该是 `10.144.144.1/24`，`sudo iptables -S INPUT | grep tun0` 应该有一条 `-d 10.144.144.0/24 -i tun0 -j ACCEPT`。

### 边界说明

- 只放行 `-i tun0 -d 10.144.144.0/24`：虚拟网成员能访问 NAS 的虚拟 IP（8088 面板），但**访问不到** NAS 局域网 IP 上的 SSH(22)、飞牛面板(5666)
- 公共节点是社区公益节点，不是本项目自建，长期稳定性无保证；面板支持 `/api/mesh/rotate` 换一批节点
- 组网凭据等同于家里内网的钥匙，`data/mesh.json` 是 0600 权限，别外传

## 第一次用的顺序

1. 「登录页」填账号口令（没有账号点「注册新账号」，忘了口令点「用恢复码找回」）；账号服务地址默认 `http://192.168.0.21:8090`，可在登录页右下角「改地址」里换成 `https://你的域名`
2. 进去是「设备列表」：中栏是账号下的设备，右栏未选设备时是一张设备表格（设备名 / 识别码 / 状态 / 最近在线）
3. 点一台设备，右栏换成它的识别码、访问码、状态与三个入口（桌面控制 / 桌面远程观看 / 远程文件），下面跟本机操作记录
4. 想让别人连本机：「设置 → 本机被控」打开「允许别人连进来」；要能操作就再打开「允许看画面」「允许操作鼠标键盘」
5. 「账户」里能改口令、重新生成恢复码、退出登录；「设置 → 后台服务」能看版本 / 账号 / 通道状态、重启服务端、翻最近日志

### 飞牛上挂域名（账号库放 NAS 的推荐姿势）

账号服务是 NAS 上一个独立进程（`:8090`），库就是 `/vol3/@appdata/yunremote/data/account.db` 一个文件。要让外面用域名访问，在飞牛上跑一条命令：

```bash
sudo bash tools/fnos-account-proxy.sh yun.example.com 8090
```

它会写 `/etc/nginx/conf.d/yun-account.conf`（只反代 `/api/`，带 `X-Forwarded-For`、8m 上传上限、60s 超时），`nginx -t` 通过才 reload，失败自动回滚；证书在飞牛面板「安全 → 证书」申请后把脚本里注释掉的两行 `ssl_certificate` 指过去即可。反代好之后，桌面端「账号服务地址」填 `https://yun.example.com` 就行，路径不用改。

> 别把 `/api/register` 直接放公网：公开注册默认关闭，用管理员建号更稳。

### 双击之后会发生什么

双击 **雲远程** 直接出主界面，不会弹黑框控制台，也不会因为多双击几次报端口冲突：

- 程序是 GUI 子系统，没有控制台窗口；日志写到 `%LOCALAPPDATA%\YunRemote\logs\desktop.log`（超 2 MB 自动滚一份 `.1`）
- 已有实例在跑时，再双击只会把现有窗口调到前面，不会再起第二套服务
- 窗口没出来先看上面那份日志；也可以用浏览器直接开 `http://127.0.0.1:8899/` 核对内核是否活着

卸载不删 `%LOCALAPPDATA%\YunRemote\identity.dat` —— 识别码是设备凭据，不随安装目录走。

## 功能现状

| 模块 | 状态 |
|---|---|
| 身份 M1 | 机器码 → 8 位识别码（7 位主体 + Luhn 校验，展示成 `8021 9132`）、AES-GCM 与机器绑定落盘、X25519 密钥对，见 `docs/04-身份模块.md` |
| 通道 M2 | UDP 打洞直连 + TCP 中继兜底，数据面 QUIC（加密、可靠、多路复用），见 `docs/05-通道.md` |
| 内网 M3 | SOCKS5 代理 + 端口转发，用户态，不装虚拟网卡、不要管理员，见 `docs/06-客户端与内网.md` |
| 远控 M4 | **自研**画面 + 输入：被控端 GDI 截屏 → 缩放 → JPEG 顺着同一条 QUIC 通道推给主控端，主控端把鼠标键盘事件回送注入，见 `docs/07-远控.md` |
| 文件 M10 | 在对端机器上翻目录、下载、上传，`xfer` 模块自己守边界（只许在用户目录与各磁盘内，系统目录拒绝写入），见 `docs/09-文件传输.md` |
| 剪贴板 M11 | 纯文本互传（单次 1 MB），`clip` 模块用 user32 老接口直接读写，见 `docs/10-剪贴板.md` |
| 直连 M12 | 连线码直连：两边各问 STUN 拿公网映射，把 34 字符的码互相发过去，同时打洞建立 QUIC，不经过会合服务器，见 `docs/11-连线码直连.md` |
| 多显示器 M13 | 被控端枚举所有屏幕（`EnumDisplayMonitors`），主控端下拉选第几块 |
| 设备簿 M5 / 体检 M6 / 更新 M7 | 识别码即设备 ID；六项体检定位卡点；版本检查读 GitHub Release |
| 账号 M15 | 独立进程 `account/`（Go + 纯 Go SQLite）：注册登录、设备绑定码、按人按设备授权（view / control / file / shell，可设到期天数）、会话列表与踢下线、改口令、审计与统计，见 `docs/13-账号服务.md` |
| 登录 / 授权 | 桌面端「账号」页登录注册，令牌仅存本机；设备列走账号设备簿；连接前判 `view` / `control`，无权限直接拦，见 `docs/13-账号服务.md` |
| 节点管理台 | 浏览器打开 `http://<节点>:8090/`（外网 `https://nas00.cn:8443/`）就是管理界面：成员、设备、授权、会话、审计、备份、口令；同一份代码可装成主节点（数据本机）或成员节点（只转发），见 `docs/14-节点管理台.md` |
| 自适应画质 | 每帧测耗时，四档阶梯自动升降（宽度 / 质量 / 帧率同调），见 `docs/07-远控.md` |
| 界面 M8 | 4.0 三栏主控端：打开先过登录门，进去左导航 / 中设备列表 / 右属性面板；**远程协助、设备列表保留三栏，账户与设置两页不切右栏、点项在原位展开表单**；Apple HIG 风格、深浅色跟随系统、无任何运营广告位 |
| 桌面壳 | `yunremote-desktop.exe`（被控 + 主控 + 远控，有界面）+ `ui\YunRemote.UI.exe` 原生 Win32 窗体（WebView2）；GUI 子系统，启动不弹黑色控制台，单实例，重复双击只把窗口叫到前面 |
| 飞牛壳 | 应用包 `yunremote.fpk`：`hub`（会合 / 中继 / 面板）+ `node`（穿透出口）+ 组网内核，静默无界面，应用中心托管启停与自启 |
| 外网组网 M14 | 内嵌 EasyTier 内核 + 社区公共节点；NAS 把 `192.168.0.0/24` 作为子网代理宣告，`hub` 每 30s 自检虚拟网放行规则；手机/异地电脑加入虚拟网就能访问家里内网，不依赖公网 IP 与端口映射，见 `docs/12-外网组网.md` |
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
tar -xzf yunremote-4.0.1.fpk -C /tmp/ypkg
fnpack build -d /tmp/ypkg --nosign          # 出 /tmp/yunremote.fpk
sudo appcenter-cli install-fpk /tmp/yunremote.fpk -v 3
```

## 版本变化

- **4.0.1**：**管理台改角色真落库 + 桌面端账户/设置改原位展开**。① 修「成员页点提为管理员没反应」：`PATCH /api/users/{id}` 原来只处理 `status` 与 `password`，`role` 被静默忽略却照回 `{"ok":true}`，所以界面提示已改、库里角色没动；现在校验角色只能是 `admin` / `user`、禁止把自己降为成员、调 `SetUserRole` 真写库并记一条 `user_role` 审计。实测飞牛 4.0.1 上点按钮：`yun` 点「降为成员」→ 库里变 `user`，再点「提为管理员」→ 库里变 `admin`；admin 点自己的「降为成员」被拒。② 桌面端**账户**与**设置**两页不再切右栏：`.col3` 整列隐藏、网格从 `212px + 336px + 1fr` 变 `212px + 1fr`，菜单点开就在下面原位展开对应表单（修改口令 / 恢复码 / 退出登录 / 软件更新 / 关于 / 后台服务 / 被控权限），再点一次收起；只有**远程协助**与**设备列表**保留三栏式。③ 版本常量（`account/main.go`、`hub/main.go`、`app/internal/core/config.go`）与 `VERSION` 同步到 4.0.1，新增单测 `TestPatchUserRole`（改角色 / 非法角色 / 禁止自降 / 审计四条），`account` 模块 `go test ./...` 全绿。④ 飞牛主节点版已换装 4.0.1（`/api/health` → `{"mode":"master","version":"4.0.1"}`），桌面安装包、安卓 APK、成员版 fpk 一并出 4.0.1。提示：节点重装（先 `uninstall` 再 `install`）后账号库里设备表是空的，设备列表会显示 0 台，用 6 位绑定码重新绑一次本机即可恢复
- **4.0.0**：**账号三端可自助 + 桌面端按「点进去才显示」重做**。① 账号侧新增恢复码：注册即发一串 16 位恢复码（4 组 4 位，字母表去掉 `0/O/1/I/L`，形如 `7K3M-9Q2W-XB4T-Y6HN`），库里只存 argon2id 哈希、明文只回一次并在首次 bootstrap / 命令行重置时写到账号库同级的 `account-recovery.txt`；新增 `POST /api/recover`（账号 + 恢复码 + 新口令 → 重置口令、吊销全部会话、发新码，与登录共用 8 次/60 秒限速）、`POST /api/recovery/rotate`（已登录换码）、`POST /api/admin/users/{id}/recovery`（管理员补发）、`GET /api/signup`（自助注册开关 + 已有人数）。`POST /api/register` 语义变三档：库空 → 首个管理员；库非空且 `allow_signup` 开 → 普通成员；关闭 → 403「这个节点没有开放自助注册，请联系管理员建号」。库结构升 v3（users 加 `recovery_hash / recovery_set_at`，老库启动时自动补列）。② 桌面端界面重做成**三栏主控端**：打开先过登录门（登录 / 注册 / 用恢复码找回 / 恢复码只显示一次的落地页），进去是左导航（品牌 + 账号卡 + 远程协助 / 设备列表 / 账户 / 设置 + 底部本机识别码）、中列表（搜索框 + 刷新/添加快捷图标 + 最近 / 全部 / 识别码三个标签 + 账号下的设备）、右属性面板（顶部一条工具条 + 没选设备时是一张设备表格：设备名 / 识别码 / 状态 / 最近在线；点一台才换成它的识别码、访问码、在线状态 + 桌面控制 / 桌面远程观看 / 远程文件三个入口 + 下方本机操作记录）；剪贴板、内网穿透、直连码、独立服务端页、诊断页入口全部去掉，各级菜单/开关都在右栏原位展开，不跳页。③ 设置页只留软件更新（读 GitHub 最新 Release）、关于（八大能力逐条写明）、后台服务（版本 / 账号 / 通道 / 被控 / 文件 / 手机访问六类状态 + 重启服务端 + 最近日志）、本机被控权限四开关；账户页做改口令、重新生成恢复码、退出登录。④ 新增 `GET /api/service/status`、`POST /api/service/restart`、`GET /api/records`（落在配置目录 `records.jsonl`，0600、最多 500 条），登录 / 连接 / 观看 / 传文件 / 绑定 / 改密 / 后台都会记一条；新增 `peer_codes` 配置，把每台设备的访问码记在本机，设备详情里能看能改。⑤ 安卓端补账号页（登录、注册、改密、恢复码找回、换码、退出，只存节点地址与令牌，不存口令），设置页新增「账号」入口；飞牛管理台登录页加「忘记口令？用恢复码找回」，成员页每行加「补发恢复码」，设置页加自助注册开关。⑥ 启动体验：桌面端拉起的 `hub / taskkill / netstat` 与硬件指纹的 `powershell / wmic` 全部走 `CREATE_NO_WINDOW`，不再先闪一块黑色控制台窗口；外壳窗口先隐身，等 WebView2 首帧画完才亮出来（4 秒兜底），崩溃会写 `%LOCALAPPDATA%\YunRemote\logs\ui.log` 而不是一声不响地消失。⑦ 实测：账号服务 4.0.0 接口全绿（注册发码 → 错码 401 → 正确码重置 → 旧口令 401 / 新口令 200 → 管理员补发 → 关闭自助注册后注册 403）；桌面端 4.0.0 运行后登录门、设备目录、设备详情、设置、账户四页截图确认，桌面控制页实拉到 1280×720 画面帧（验证时临时开了本机被控与键鼠，验完已还原）；安卓与飞牛管理台的改动一并打进 4.0.0 的安装包。⑧ 识别码从 10 位缩到 **8 位**（7 位主体 + Luhn 校验，展示成 `8021 9132`），老身份文件读到时按同一硬件指纹自动重算并回写，签名密钥与设备名不变；界面左上品牌区放大（58px 标志、`作者：雲晔`、GitHub 仓库做成胶囊按钮，点开交给系统浏览器），桌面图标 / 窗口图标 / 界面徽标 / README 横版标志全部改用同一套几何（`tools/make_icon.py` 一次生成），安装包会重建桌面快捷方式并刷新 Windows 图标缓存
- **3.2.2**：**口令下限放到 6 位**（原来是 8 位，`995577` 这种六位数字口令建不出来）。`account/password.go` 的 `ErrWeakPassword` 与校验、管理台两处提示（建号/重置/改自己口令）同步改成 6 位。实测：飞牛主节点 3.2.2 下把 admin 口令改成 `995577`，`POST /api/admin/password` 返回 `{"ok":true}`，新口令登录成功，桌面端重新登录也正常
- **3.2.1**：**管理台搬进飞牛应用窗口里**。不再要求手输网址开网页：安装包新增 `ui/` 目录（`ui/config` 描述入口、`ui/images/icon_{64,256}.png` 放图标），`manifest` 加 `desktop_uidir = ui`，装完后飞牛桌面直接出现「雲远程 管理台」图标，双击在飞牛窗口里内嵌打开管理台（`type=iframe`、`port=8090`、`url=/`），账号、成员、设备、授权、会话、审计、数据、设置八个页签照旧，数据仍在本机。坑：`ui/` 必须放包的 `app/` 下，放包根目录时 `fnpack build` 报 `lstat .../app/ui: no such file`。实测飞牛 192.168.0.21：桌面图标出现、双击即进管理台，登录后概览显示 `主节点 / v3.2.1 / 账号 1 / 设备 1 / 会话 6 / 审计 12`、库 88 KB
- **3.2.0**：**节点管理台 + 主/成员两种节点**。① 账号服务自带网页管理台（`GET /` 就是页面，内嵌 CSS/JS，深浅色跟随系统），八个页签：概览（角色/版本/运行时长/成员设备授权会话审计计数/监听端口/账号库路径与大小）、成员（建号、提降权、停用启用、重置口令）、设备（全量设备簿 + 解绑）、授权（选设备给账号、四档权限、有效期、撤销）、会话（全量登录、单条踢下线）、审计（最近 200 条）、数据（`VACUUM INTO` 一致性备份、备份列表与下载、清理过期数据）、设置（节点名、审计保留条数、管理员改口令 + 命令行兜底说明）。② 同一份代码两种角色：`-mode master` 自己存账号库（成员/设备/授权/会话/审计都在这台机器）；`-mode member` 本机不落用户数据，`/api/*` 全部反向代理给主节点，只在本地 `settings` 表留主节点地址与节点名，管理台只画概览与设置两页，判定依据是本地应答的 `GET /api/health`（`{"mode":"member"}`）。③ 新增库表 `settings`(k,v,updated_at) 与接口 `/api/admin/{overview,devices,sessions,grants,settings,password,purge,backups}`、`/api/member/{overview,settings}`；`-reset-admin 用户名:新口令` 作忘记口令的逃生门（只换哈希并吊销该账号会话）。④ 安装包按版本分两份：`python tools/gen_fpk.py`（节点版，随 GitHub 发布）与 `--edition master`（主节点版，产物落 `dist-private/`，已 gitignore，**不发布**），包名同为 `yunremote`，同机只能装一个；包内 `cmd/main` 用 `YUNREMOTE_ACCOUNT_MODE` / `YUNREMOTE_TLS_PORT` / `YUNREMOTE_TLS_DOMAIN` 可覆盖。⑤ 修掉 `VACUUM INTO ?` 在 Linux 上崩溃的问题（SQLite 不允许占位符，改成转义后的字符串路径）。⑥ 实测：本机双进程互测（master 8094 + member 8095）——成员的 /api/health 回 member、登录与 `/api/users` 经代理拿到主节点数据、未带令牌访问 `/api/member/overview` 401；飞牛上装主节点版后 `http://192.168.0.21:8090/` 与 `https://nas00.cn:8443/` 都能打开管理台，概览显示 3.2.0 / master / 库 88 KB / 设备 1 台，立刻备份产出 `account-20261229-*.db` 并可下载
- **3.1.2**：**外网那一路改成账号服务自己开 HTTPS 端口**。飞牛自带 nginx 把 `conf.d/*.conf` 包含在默认 server 块内部（只能放 `location`），且它管的配置文件会被面板自愈改写，所以放弃往飞牛 nginx 塞 vhost。账号服务新增 `-tls-listen / -tls-cert / -tls-key`：同进程、同库再监听一条 TLS 端口（默认 `8443`），接口与局域网那条完全一致；飞牛应用启动脚本自动从 `/usr/trim/var/trim_connect/ssls/<域名>/` 取面板已签发的证书（默认 `nas00.cn`，`YUNREMOTE_TLS_DOMAIN` / `YUNREMOTE_TLS_PORT` 可改）拷到 `@appdata/yunremote/data/tls/` 并 600 收好私钥，找不到证书就只开局域网那条、不阻塞启动。证书是 90 天 Let's Encrypt，面板续期后应用重启即换新。实测：`curl -k https://127.0.0.1:8443/api/health` 与 `curl --resolve nas00.cn:8443:192.168.0.21 https://nas00.cn:8443/api/health` 均返回 `{"ok":true,...,"version":"3.1.2"}`，`openssl s_client -servername nas00.cn` 证书 CN/SAN 均为 `nas00.cn`；外网只需在路由器做一条 `WAN 8443 → 192.168.0.21:8443` 映射，443 继续留给路由器面板
- **3.1.1**：**内网优先、外网兜底**。桌面端账号服务支持两个地址：`account_url`（内网 `http://192.168.0.21:8090`）+ `account_url_wan`（反代出来的子域名，如 `https://yun.nas00.cn:8443`）。每次请求前在 30 秒缓存内先探内网 `/api/health`（2 秒超时），通就走内网，不通自动切外网，两条都不通时回到内网地址并把真实原因透出来。「账号」页拆成「内网地址 / 外网地址（子域名）」两个输入框，并在下方一行写明「当前走：内网 / 外网 + 具体地址」
- **3.1.0**：**账号闭环 + 自适应画质**。① 账号服务库结构升 v2（users 加 `password_changed_at`、devices 加 `last_ip`、grants 加 `expires_at`、sessions 加 `client`），老 v1 库启动时逐列 `ALTER` 原地升级，不用删库；新增 `/api/password`（自己改口令并吊销其它会话）、`/api/sessions` + `/api/sessions/{id}`（会话列表与单独踢下线）、`/api/devices/{id}/authz`（按人按设备判权）、`/api/devices/heartbeat`（心跳 + 记来源 IP）、`/api/stats`（人数 / 在线设备 / 授权 / 会话 / 审计），授权接口支持 `days`（0 = 永久，上限 3650 天）并返回 `expires_at`。② 桌面端新增「账号」页五张卡：登录账号（服务地址 / 账号 / 口令，可建第一个管理员、可只保存地址）、我的账号（账号 / 角色 / 令牌到期 + 退出 / 绑本机 / 改口令）、设备授权（选设备 → 给账号 → 四档权限 → 有效天数 → 加 / 更新 / 读名单）、登录会话（哪台客户端、什么时候登、还剩多久、单独踢下线）、成员（管理员建号 / 停用 / 改角色 / 重置口令）；令牌只存本机配置、`/api/state` 输出前屏蔽，口令不落桌面端。③ 设备列改由账号设备簿驱动：登录后「我的设备」= 账号里 `owner` 是我的，「共享给我」= 别人授权给我的；账号服务连不上自动回落本地识别码，离线照样能直连。④ 连接前判权：开流前校 `view`、键鼠前校 `control`，命中但没权限直接中文拦下（「账号里只给了「看画面」，不能操作键鼠」），对端不在设备簿则不拦，避免把陌生人挡在外面。⑤ 远控编码改自适应：每帧量截屏 + 编码 + 发送耗时，连续 3 帧超 1.3× 目标间隔降一档、连续 45 帧低于 0.5× 升一档，四档阶梯同时调宽度、质量、帧率，切换时重置计时并在日志里写明「链路跟不上/有余量，降到第 N 档」。**H.264 这一版没做**：走 Windows Media Foundation 要 cgo，本机没有 C 工具链（`CGO_ENABLED=0`），所以数据面仍是 QUIC 上的 JPEG 帧流，接口已经按「换编码器只改一处」预留。⑥ 飞牛侧新增 `tools/fnos-account-proxy.sh`：一条命令给账号服务挂域名反代（写 `/etc/nginx/conf.d/yun-account.conf` → `nginx -t` → 通过才 reload，失败自动回滚），账号库继续是 NAS 上的一个 SQLite 文件
- **3.0.1**：**三栏外壳**——顶栏（品牌 + 版本 + 设备搜索 + 深浅色切换 + 账号区 + 服务器/通道状态点）、左导轨、中列常驻设备簿（我的设备 / 共享给我 分段、在线绿点、点设备直接填识别码跳远控）、右侧设备详情（名称 + 状态 + 重命名/发起远控 + 识别码/访问密码/状态三项的属性卡 + 六宫格 + 无人值守四开关）。旧页面条与重复的识别码大卡删除，运营位继续不保留；core/config.go 与 hub/main.go 的版本常量从 2.0.0 对齐到 3.0.1（之前界面和 /api/ping 显示的还是 2.0.0）
- **3.0.0**：**账号体系 + 三栏式外壳 + 品牌重做**。① 新增独立账号服务 `account/`（Go + `modernc.org/sqlite` 纯 Go SQLite，无 cgo）：`users / devices / bind_codes / sessions / grants / audit_log` 六张表，argon2id（m=64MiB, t=3, p=4）存密码、令牌只存 SHA-256（30 天）、设备绑定码 6 位 5 分钟一次性、权限词 `view / control / file / space / shell`、登录失败 8 次/60s 限速、每小时清理过期会话；随飞牛应用包一起安装并随机启动（`start_account()` 健康检查 40×0.5s，起不来只记日志不卡安装），首次启动用 `-bootstrap-admin 用户名:密码` 或安装时写入的管理员口令建第一个账号。② 桌面端界面按主流远控的信息层级重排：左侧 84px 窄导轨（图标 + 小字，全部功能一级可见），概览页顶部加「这台设备能做什么」六宫格（桌面控制 / 桌面观看 / 远程文件 / 剪贴板同步 / 直连码 / 内网穿透），点方块直达对应页；主界面横幅、带宽升级弹窗、广告位开关、企业版引导、「绑定厂商账号」那类运营位一律没有。③ 标志重做：主云一条三次贝塞尔闭合轮廓（不是圆拼的，16px 也不糊）+ 右上角 0.62 倍远处小云，靠大小与同一渐变拉纵深，不画连线；品牌色 Apple 系统色（`#54B8FF → #0A6BE8 → #0A56C4`），桌面图标 / 窗口图标 / 侧栏 / PWA / 安卓图标同一几何，由 `tools/make_icon.py` 一次生成。④ 说明：**编码换代（Media Foundation H.264 + 三档自适应）不在这一版**，3.0.0 的远控数据面仍是 QUIC 上的 JPEG 帧流（[`docs/07-远控.md`](docs/07-远控.md)），H.264 排到 3.1，因为要用 cgo 走 MF 且需要单独验证硬编兼容性
- **2.0.0**：**手机端内置组网内核**——把 EasyTier 编译成 `libeasytier_android_jni.so` 打进 APK，手机只装一个 App 就能进出家门（以前要另装 EasyTier 客户端）。首页新增「外网通道」卡片：点「开启」→ 系统授权一次 VPN → App 起 `VpnService` 建 TUN，只加 `10.144.144.0/24` 与 `192.168.0.0/24` 两条路由（**不接管全局流量、不改 DNS**），把 fd 交给内核后由它维持长连接；网络名/密码/公共节点/本机虚拟 IP 全部内置并按设备指纹固定，不用手抄面板凭据；关闭即退出虚拟网。`EasyTierJNI` 门面按官方 11 个 native 方法对齐（`setTunFd / parseConfig / runNetworkInstance / retainNetworkInstance / deleteNetworkInstance / collectNetworkInfos / listInstances / callJsonRpc / getLastError`），配置用扁平 TOML（`instance_name` + 嵌套 `[network_identity]` + `[[peer]]`），`no_tun=false` 失败时自动退 `no_tun=true` 并把原因写进偏好；APK 增开 `FOREGROUND_SERVICE` / `SPECIAL_USE` 权限与 `BIND_VPN_SERVICE` 服务声明，打包脚本同步把 `lib/<abi>/*.so` 按 `ZIP_STORED` 塞进 APK
- **1.0.0**：**外网直通**——NAS 端内嵌 EasyTier 组网内核，把家里 `192.168.0.0/24` 作为子网代理宣告，手机在 4G / 异网 / 公司网加入虚拟网就能直接访问家里内网，不再依赖公网 IP 与端口映射（家宽实测 `8088` 等端口被上游 `503` 拦截，老架构出门必不通）；`hub` 新增 `GET /api/mesh` 与每 30s 的放行自检（`net_ready / net_helper / net_checked`），组网凭据可 `toggle / rotate`；桌面端概览页新增「外网通道」卡片；应用包改用 `config/privilege` 声明 `run-as: root`，安装时自动给组网内核授 TUN 能力、写 sudoers、链放行脚本；修掉启停三处硬伤（子进程继承生命周期锁导致「停止」失效、组网内核残留导致 `11010` 端口冲突、按路径 `pkill` 匹配不到真实进程）
- **0.9.4**：新增**安卓控制端 App**（`dist/YunRemote-0.9.4-android.apk`，194KB，原生外壳 + 内置控制页，全中文、Apple 风格、跟随系统深浅；局域网发现、设备记忆、在线状态、粘贴链接自动拆分）；桌面端新增无鉴权的 `GET /api/ping`（只回应用名/版本/设备名/开关，供同一 Wi-Fi 发现）；手机端底部标签栏改为单行不换行
- **0.9.3**：标志改回云朵（更细的体积渐层与柔和投影，桌面/任务栏/侧栏/PWA 图标同一朵）；窗口标题栏跟随系统深浅色（DwmSetWindowAttribute，切主题实时生效）；侧栏节奏收紧，1080p 默认窗口下页脚完整可见；日志区滚动条改成细的深色条；新增 tools\no_shortcut_arrow.ps1 去掉快捷方式左下角小箭头（可 -Restore 还原）
- **0.9.2**：修小窗口下侧栏页脚被窗口底边裁切（侧栏可自行滚动）、内容区滚动条可见；飞牛端升级需先停应用再重装（`appcenter-cli` 不支持同包原地升级）
- **0.9.1**：飞牛应用包（应用中心手动安装 / CLI 安装都能用，带令牌与识别码迁移）；桌面图标换成图形标志并与界面一致；侧栏显示作者与仓库链接；导航图标改为矢量；摄像头模块整体移除
- **0.8.3**：图标按路径缓存导致的旧图标问题修复；`ExtractAssociatedIcon` 白底占位修复
- **0.8.1**：双击不再弹控制台、重复双击不抢端口

## 许可证与来源

以 **AGPL-3.0** 发布，全文见 `LICENCE`。通道、远控、身份、文件、账号服务都是本仓库自研实现（Go + 纯 Go SQLite + WebView2 外壳），不含也不依赖任何第三方远控客户端；第三方 Go 依赖的许可证随 `go.sum` 一起分发。

