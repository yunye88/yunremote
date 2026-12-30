package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"yunremote/app/internal/core"
	"yunremote/app/internal/ui"
	"yunremote/gateway"
	"yunremote/rd"
)

// App 桌面端的内存状态：配置、身份、后台任务，以及给界面看的一切。
type App struct {
	mu   sync.Mutex
	cfg  core.Config
	dev  core.Device
	logs []string

	serveCancel context.CancelFunc
	socksCancel context.CancelFunc
	fwdCancels  []context.CancelFunc
	serveOn     bool
	socksOn     bool
	client      *core.Client
	lastKind    string
	localHub    *localHub
	link        *linkMgr
	net         *netCore   // 5.0：核心模块（组网），承载远控与数据传输
	startAt     time.Time // 4.0：进程启动时刻，「后台服务」里显示运行时长
	lastErr     string    // 4.0：最近一次失败原因，设置页直接给人看

	// 5.2：远程终端会话 + 按识别码各存一条通道（多设备预览/批量操作要用）
	termMu  sync.Mutex
	terms   map[string]*termSession
	peerMu  sync.Mutex
	peerCli map[string]*core.Client
}

func NewApp() *App {
	cfg, err := core.Load()
	if err != nil {
		fmt.Println("读取配置失败：", err)
	}
	dev, derr := core.LoadDevice()
	if derr != nil {
		fmt.Println("身份初始化失败：", derr)
	}
	a := &App{cfg: cfg, dev: dev, localHub: newLocalHub(), link: newLinkMgr(), startAt: time.Now(),
		terms: map[string]*termSession{}, peerCli: map[string]*core.Client{}}
	a.client = core.NewClient(cfg.Hub, cfg.Token, cfg.DialCode(dev.Code), a.logf)
	a.net = newNetCore(a.logf)
	a.client.SetMeshRunning(a.net.Running)
	// 进程一起来就把「允许操作」同步给 rd 包：否则 /api/rd/info 先被问到时会报 false，
	// 界面标成「只看画面」，人一进来点屏幕就完全没反应。
	rd.SetInputAllowed(cfg.RdInput)
	return a
}

func (a *App) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05 ") + fmt.Sprintf(format, args...)
	a.mu.Lock()
	a.logs = append(a.logs, line)
	if len(a.logs) > 300 {
		a.logs = a.logs[len(a.logs)-300:]
	}
	a.mu.Unlock()
	fmt.Println(line)
	appendLogFile(line)
}

// Start 按配置把待命、代理、转发都挂起来。返回时后台任务已在跑。
func (a *App) Start(ctx context.Context) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	a.applyServe(ctx, cfg, cfg.ServeOn)
	a.applySocks(ctx, cfg, cfg.SocksOn)
	a.applyForwards(ctx, cfg)
	// 顺手把自己登记进设备簿，别人在面板上能看到这台机器。
	// 只有真正配对过节点（有 token）才登记；没配对时 hub 会回 400，别往日志里倒垃圾。
	go func() {
		if cfg.Token == "" {
			return
		}
		if err := core.RegisterDevice(ctx, cfg.Hub, cfg.Token, a.dev.Code, cfg.DeviceName, runtime.GOOS); err != nil {
			a.logf("登记到设备簿失败：%v", err)
		}
	}()
	// 3.1：已登录账号时定期报在线，设备列表里的绿点靠它
	go a.accountHeartbeat(ctx)
	// 5.0：核心模块。登录过就向账号服务登记并领取组网凭据；
	// 配置里开了「本机入网」才拉内核（Windows 创建虚拟网卡需要管理员权限）。
	go a.bootstrapMesh(ctx, cfg)
}

// bootstrapMesh 核心模块的启动流程：领取凭据 → 按配置入网。
// 任何一步失败都只记日志，不影响本地界面与中继通道（功能有兜底）。
func (a *App) bootstrapMesh(ctx context.Context, cfg core.Config) {
	if a.net == nil || strings.TrimSpace(cfg.AccountToken) == "" {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	base, _ := a.acctBase()
	p, err := a.net.Enroll(cctx, base, cfg.AccountToken, a.dev.Code, cfg.DeviceName, runtime.GOOS)
	if err != nil {
		a.logf("组网凭据领取失败：%v（远控仍可走中继）", err)
	} else {
		a.mu.Lock()
		a.cfg.MeshVIP = p.IPv4
		meshOn := a.cfg.MeshOn
		a.mu.Unlock()
		_ = a.cfg.Save()
		a.logf("已领取组网凭据：本机虚拟 IP %s", p.IPv4)
		if !meshOn {
			return
		}
		if err := a.net.SetEnabled(true); err != nil {
			a.logf("组网没有起来：%v（远控仍可走中继，可在组网页里重试）", err)
			return
		}
		a.logf("组网内核已启动，远控与文件将优先走这张网")
	}
}

func (a *App) applyServe(ctx context.Context, cfg core.Config, on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.serveCancel != nil {
		a.serveCancel()
		a.serveCancel = nil
		settle()
	}
	a.serveOn = false
	if !on {
		return
	}
	cctx, cancel := context.WithCancel(ctx)
	a.serveCancel = cancel
	a.serveOn = true
	go func() {
		if err := core.NewServer(cfg, a.dev.Code, a.logf).Run(cctx); err != nil && cctx.Err() == nil {
			a.logf("待命失败：%v", err)
		}
	}()
}

func (a *App) applySocks(ctx context.Context, cfg core.Config, on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.socksCancel != nil {
		a.socksCancel()
		a.socksCancel = nil
		settle()
	}
	a.socksOn = false
	if !on {
		return
	}
	cctx, cancel := context.WithCancel(ctx)
	a.socksCancel = cancel
	a.socksOn = true
	gw := core.NewGateway(cfg, a.dev.Code, a.logf)
	go func() {
		if err := gateway.ServeSOCKS5(cctx, cfg.SocksAddr, gw.Dialer(), a.logf); err != nil && cctx.Err() == nil {
			a.logf("代理失败：%v", err)
		}
	}()
}

func (a *App) applyForwards(ctx context.Context, cfg core.Config) {
	a.mu.Lock()
	for _, c := range a.fwdCancels {
		c()
	}
	a.fwdCancels = nil
	a.mu.Unlock()
	settle()

	gw := core.NewGateway(cfg, a.dev.Code, a.logf)
	for _, f := range cfg.Forwards {
		if !f.Enabled {
			continue
		}
		cctx, cancel := context.WithCancel(ctx)
		a.mu.Lock()
		a.fwdCancels = append(a.fwdCancels, cancel)
		a.mu.Unlock()
		f := f
		go func() {
			if err := gateway.Forward(cctx, f.Listen, f.Target, gw.Dialer(), a.logf); err != nil && cctx.Err() == nil {
				a.logf("转发 %s 失败：%v", f.Listen, err)
			}
		}()
	}
}

// Routes 装配全部接口与页面。
func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()

	// 手机 App 在同一 Wi-Fi 里找电脑时用：只回「我是雲远程、什么版本、能不能连」，
	// 不含识别码/令牌/目录，所以放行在访问码之前；扫描端拿到它就不必猜端口。
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		name := cfg.DeviceName
		lan := cfg.LanOn
		a.mu.Unlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		writeJSON(w, 200, map[string]any{
			"app": "yunremote", "kind": "desktop", "version": core.Version,
			"name": name, "lan": lan,
		})
	})

	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		a.writeState(w)
	})

	// 1.0.0：外网通道。组网内核在 NAS 上跑，这里只把「手机怎么连」的凭据取回来。
	mux.HandleFunc("GET /api/mesh", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		writeJSON(w, 200, a.meshInfo(ctx))
	})

	mux.HandleFunc("POST /api/mesh/toggle", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Enabled == nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		a.mu.Lock()
		a.cfg.MeshOn = *in.Enabled
		cfg := a.cfg
		a.mu.Unlock()
		if err := cfg.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		if *in.Enabled {
			if err := a.net.SetEnabled(true); err != nil {
				// 没开起来就不算开启：把「开机自动入网」的标记也退回去，免得每次启动都失败一次
				a.mu.Lock()
				a.cfg.MeshOn = false
				back := a.cfg
				a.mu.Unlock()
				_ = back.Save()
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			a.logf("组网已开启：本机以核心模块身份入网")
		} else {
			_ = a.net.SetEnabled(false)
			a.net.Stop()
			a.logf("组网已关闭：远控回落到中继通道")
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": a.net.State()})
	})

	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in core.Config
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		in.DeviceName = strings.TrimSpace(in.DeviceName)
		a.mu.Lock()
		prev := a.cfg
		a.mu.Unlock()
		// 账号登录态只由 /api/account/* 管，保存设置不能把令牌冲掉
		in.AccountToken = prev.AccountToken
		in.AccountUser = prev.AccountUser
		in.AccountRole = prev.AccountRole
		in.AccountExp = prev.AccountExp
		// 5.0：组网开关只走 /api/mesh/toggle，界面保存设置不会误关核心模块
		in.MeshOn = prev.MeshOn
		in.MeshVIP = prev.MeshVIP
		if strings.TrimSpace(in.AccountURL) == "" {
			in.AccountURL = prev.AccountURL
		}
		a.mu.Lock()
		a.cfg = in
		a.mu.Unlock()
		// 「允许操作」开关一改就即时生效，别等下一次画面流建立才同步
		rd.SetInputAllowed(in.RdInput)
		if err := in.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		a.client = core.NewClient(in.Hub, in.Token, in.DialCode(a.dev.Code), a.logf)
		ctx := context.Background()
		// 只重启变了的部件：保存一次设置就把代理、转发全掐了太粗暴
		if prev.ServeOn != in.ServeOn || prev.UDPAddr != in.UDPAddr || prev.PeerCode != in.PeerCode ||
			prev.RdOn != in.RdOn || prev.RdInput != in.RdInput || prev.RdWidth != in.RdWidth ||
			prev.RdFPS != in.RdFPS || prev.RdQuality != in.RdQuality || !sameJSON(prev.Allow, in.Allow) ||
			prev.XferOn != in.XferOn || prev.ClipOn != in.ClipOn || !sameJSON(prev.XferRoots, in.XferRoots) {
			a.applyServe(ctx, in, in.ServeOn)
		}
		if prev.SocksOn != in.SocksOn || prev.SocksAddr != in.SocksAddr {
			a.applySocks(ctx, in, in.SocksOn)
		}
		if !sameJSON(prev.Forwards, in.Forwards) {
			a.applyForwards(ctx, in)
		}
		if prev.AutoStart != in.AutoStart {
			if err := applyAutoStart(in.AutoStart); err != nil {
				a.logf("开机自启设置失败：%v", err)
			} else if in.AutoStart {
				a.logf("开机自启：已写入（登录后自动进托盘）")
			} else {
				a.logf("开机自启：已取消")
			}
		}
		a.logf("设置已保存")
		a.writeState(w)
	})

	mux.HandleFunc("POST /api/connect", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		start := time.Now()
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		t, err := a.client.Tunnel(ctx)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.lastKind = t.Kind()
		writeJSON(w, 200, map[string]any{
			"ok": true, "kind": t.Kind(), "elapsed_ms": time.Since(start).Milliseconds(),
		})
		a.logf("通道已建立：%s（%s）", t.Kind(), time.Since(start).Round(time.Millisecond))
		a.addRecord("通道", a.dev.Code, "", "成功", t.Kind())
		_ = cfg
	})

	mux.HandleFunc("POST /api/diag", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 70*time.Second)
		defer cancel()
		writeJSON(w, 200, core.Diagnose(ctx, cfg, a.dev.Code))
	})

	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		list, err := core.GetDevices(ctx, cfg.Hub, cfg.Token)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "devices": list, "self": a.dev.Code})
	})

	mux.HandleFunc("POST /api/update", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		info, err := core.CheckUpdate(ctx)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "current": core.Version})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "info": info})
	})

	mux.HandleFunc("POST /api/window", func(w http.ResponseWriter, r *http.Request) {
		url := "http://127.0.0.1" + portSuffix
		go openWindow(url)
		writeJSON(w, 200, map[string]string{"result": "ok"})
	})

	// 外壳（托盘 → 退出程序）会打这个接口，把后台服务一起收掉，不留幽灵进程
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
		a.logf("收到退出请求，正在关闭")
		a.localHub.stop()
		closeWindow()
		go func() {
			time.Sleep(200 * time.Millisecond)
			os.Exit(0)
		}()
	})

	mux.HandleFunc("GET /api/logs", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		logs := append([]string(nil), a.logs...)
		a.mu.Unlock()
		writeJSON(w, 200, logs)
	})

	// 设置 → 存储 → 清理日志：只删日志文件与内存里这一轮的日志，
	// 账号令牌、设备目录、远控记录都不碰。
	mux.HandleFunc("POST /api/logs/clear", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.logs = nil
		a.mu.Unlock()
		_ = os.Remove(logPath())
		_ = os.Remove(logPath() + ".1")
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// 手机「添加到主屏」用的清单，MIME 得对，不能靠 FileServer 猜
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		raw, err := ui.FS.Open("manifest.webmanifest")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer raw.Close()
		w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		_, _ = io.Copy(w, raw)
	})

	// 界面是本机一次性页面，别让 WebView2 把旧版 HTML 缓存下来（升级后看到老界面就是它干的）
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		http.FileServer(http.FS(ui.FS)).ServeHTTP(w, r)
	}))

	a.registerRD(mux)
	a.registerMedia(mux) // 5.1：高清画面（H.265/H.264/AV1 硬编）
	a.registerTerm(mux)  // 5.2：远程终端（ConPTY，拿不到就降级管道）
	a.registerAccount(mux)
	a.registerXfer(mux)
	a.registerLocalFiles(mux) // 5.2：文件页左半（本机盘）+ 双栏直传
	a.registerMulti(mux)      // 5.2：多设备预览/分组/分组输入/批量分发
	a.registerClip(mux)
	a.registerLink(mux)
	a.registerLocalHub(mux)
	a.registerService(mux) // 4.0：后台服务状态/重启 + 操作记录
	a.registerDeviceRoutes(mux)
	return a.gateLAN(mux)
}

// gateLAN 手机/别的设备从局域网进来时要求访问码；本机（127.0.0.1）永远直通。
// 只在本机用的人感觉不到这层，打开「允许手机访问」才需要输六位数。
func (a *App) gateLAN(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ping" {
			next.ServeHTTP(w, r)
			return
		}
		if isLoopback(r.RemoteAddr) {
			next.ServeHTTP(w, r)
			return
		}
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		if !cfg.LanOn {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, accessPage("这台电脑没打开「允许手机访问」。<br>请在桌面端「设置」里打开后重试。"))
			return
		}
		code := strings.TrimSpace(cfg.AccessCode)
		if code == "" {
			next.ServeHTTP(w, r)
			return
		}
		if v := r.URL.Query().Get("k"); v == code {
			http.SetCookie(w, &http.Cookie{Name: "yrk", Value: code, Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			// 带着 k 的那次请求直接放行，省一次跳转
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie("yrk"); err == nil && c.Value == code {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, accessPage("请输入桌面端「设置 → 手机访问」里显示的六位访问码。"))
	})
}

func isLoopback(remote string) bool {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

// accessPage 一个极简输入页，苹果风留白，输对了写 cookie 再跳回首页。
func accessPage(msg string) string {
	return `<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<title>雲远程 · 需要访问码</title>
<style>
:root{color-scheme:light dark}
body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.5 -apple-system,"SF Pro Text","PingFang SC","Microsoft YaHei",sans-serif;
background:radial-gradient(120% 120% at 20% 0%,#eaf1ff 0%,#f6f7fb 45%,#eef0f5 100%);color:#11131a;padding:24px}
@media (prefers-color-scheme:dark){body{background:radial-gradient(120% 120% at 20% 0%,#1b2233 0%,#0f1218 55%,#0b0d12 100%);color:#f2f4f8}}
.card{width:min(420px,100%);padding:28px;border-radius:24px;background:rgba(255,255,255,.72);backdrop-filter:blur(24px) saturate(180%);
box-shadow:0 20px 60px rgba(20,30,60,.16),inset 0 1px 0 rgba(255,255,255,.6);border:1px solid rgba(255,255,255,.6)}
@media (prefers-color-scheme:dark){.card{background:rgba(28,32,42,.66);border-color:rgba(255,255,255,.08);box-shadow:0 20px 60px rgba(0,0,0,.5)}}
h1{font-size:21px;margin:0 0 6px;letter-spacing:-.2px}
p{color:#5b6270;margin:0 0 18px;font-size:14px}
@media (prefers-color-scheme:dark){p{color:#9aa3b2}}
input{width:100%;box-sizing:border-box;font:600 28px/1 -apple-system,"SF Mono",monospace;letter-spacing:8px;text-align:center;
padding:16px;border-radius:16px;border:1px solid rgba(120,130,150,.3);background:rgba(255,255,255,.7);color:inherit;outline:none}
@media (prefers-color-scheme:dark){input{background:rgba(255,255,255,.06);border-color:rgba(255,255,255,.12)}}
input:focus{border-color:#0a84ff;box-shadow:0 0 0 4px rgba(10,132,255,.18)}
button{margin-top:14px;width:100%;padding:14px;border:0;border-radius:16px;font-size:16px;font-weight:600;color:#fff;
background:linear-gradient(180deg,#3b9bff,#0a6bff);box-shadow:0 10px 24px rgba(10,107,255,.32)}
</style>
<div class=card>
<h1>雲远程</h1>
<p>` + msg + `</p>
<form method=get onsubmit="location='/?k='+encodeURIComponent(this.code.value.trim());return false">
<input name=code inputmode=numeric autocomplete=one-time-code maxlength=6 placeholder="——————" autofocus>
<button>进入</button>
</form>
</div></html>`
}

func (a *App) writeState(w http.ResponseWriter) {
	a.mu.Lock()
	cfg := a.cfg
	dev := a.dev
	logs := append([]string(nil), a.logs...)
	serveOn, socksOn := a.serveOn, a.socksOn
	kind := a.lastKind
	if a.client != nil {
		if k := a.client.Kind(); k != "" {
			kind = k
		}
	}
	a.mu.Unlock()

	// 服务器状态顺带查一下，查不到不影响界面
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := core.GetStatus(ctx, cfg.Hub, cfg.Token)
	hubOK := err == nil

	if len(logs) > 120 {
		logs = logs[len(logs)-120:]
	}
	// 令牌不进界面：只说「有没有登录」，界面要操作就走 /api/account/*
	acctSet := cfg.AccountToken != ""
	acctBaseActive, acctBaseWAN := a.acctBase()
	cfg.AccountToken = ""
	writeJSON(w, 200, map[string]any{
		"version":    core.Version,
		"code":       dev.Code,
		"public_key": dev.PublicKey,
		"platform":   runtime.GOOS,
		"config":     cfg,
		"account": map[string]any{
			"url": cfg.AccountURL, "url_wan": cfg.AccountURLWAN,
			"active": acctBaseActive, "active_wan": acctBaseWAN,
			"user": cfg.AccountUser, "role": cfg.AccountRole,
			"expires_at": cfg.AccountExp, "logged_in": acctSet,
		},
		"serve_on":   serveOn,
		"socks_on":   socksOn,
		"kind":       kind,
		"hub_ok":     hubOK,
		"hub_error":  errString(err),
		"hub":        st,
		"logs":       logs,
		"lan_url":    lanURL(cfg, "127.0.0.1"+portSuffix, cfg.LanOn),
		"rd_input_ok": rd.InputAllowed(),
		"xfer_roots":  a.xferRoots(),
		"link":        a.linkState(),
	})
}

// lanURL 拼手机能打开的本机地址；允许外部访问时用本机内网 IP。
func lanURL(cfg core.Config, local string, lanOn bool) string {
	if !lanOn {
		return ""
	}
	ip := outboundIP()
	if ip == "" {
		return ""
	}
	_, port, err := net.SplitHostPort(local)
	if err != nil {
		port = "8899"
	}
	return "http://" + net.JoinHostPort(ip, port) + "/?k=" + cfg.AccessCode
}

// outboundIP 找一个私有网段的本机 IPv4（不走真正发包，UDP dial 只为拿路由结果）。
func outboundIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return a.IP.String()
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// sameJSON 比两段配置是否等价，用来判断某个部件要不要重启。
func sameJSON(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return string(x) == string(y)
}

// settle 监听器是异步关闭的，掐完立刻重开必然撞端口，给它一点时间落地。
func settle() { time.Sleep(300 * time.Millisecond) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func freePort(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
