package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"yunremote/app/internal/core"
	"yunremote/app/internal/ui"
	"yunremote/gateway"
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
	a := &App{cfg: cfg, dev: dev}
	a.client = core.NewClient(cfg.Hub, cfg.Token, cfg.DialCode(dev.Code), a.logf)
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
}

// Start 按配置把待命、代理、转发都挂起来。返回时后台任务已在跑。
func (a *App) Start(ctx context.Context) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	a.applyServe(ctx, cfg, cfg.ServeOn)
	a.applySocks(ctx, cfg, cfg.SocksOn)
	a.applyForwards(ctx, cfg)
	// 顺手把自己登记进设备簿，别人在面板上能看到这台机器
	go func() {
		if err := core.RegisterDevice(ctx, cfg.Hub, cfg.Token, a.dev.Code, cfg.DeviceName, runtime.GOOS); err != nil {
			a.logf("登记到设备簿失败：%v", err)
		}
	}()
}

func (a *App) applyServe(ctx context.Context, cfg core.Config, on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.serveCancel != nil {
		a.serveCancel()
		a.serveCancel = nil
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

	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		a.writeState(w)
	})

	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in core.Config
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		in.DeviceName = strings.TrimSpace(in.DeviceName)
		a.mu.Lock()
		a.cfg = in
		a.mu.Unlock()
		if err := in.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		a.client = core.NewClient(in.Hub, in.Token, in.DialCode(a.dev.Code), a.logf)
		ctx := context.Background()
		a.applyServe(ctx, in, in.ServeOn)
		a.applySocks(ctx, in, in.SocksOn)
		a.applyForwards(ctx, in)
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

	mux.HandleFunc("POST /api/remote/launch", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		path := a.cfg.RemotePath
		a.mu.Unlock()
		if err := launchRemote(path); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("已启动远控客户端")
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/window", func(w http.ResponseWriter, r *http.Request) {
		url := "http://127.0.0.1" + portSuffix
		go openWindow(url)
		writeJSON(w, 200, map[string]string{"result": "ok"})
	})

	mux.HandleFunc("GET /api/logs", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		logs := append([]string(nil), a.logs...)
		a.mu.Unlock()
		writeJSON(w, 200, logs)
	})

	mux.Handle("/", http.FileServer(http.FS(ui.FS)))
	return mux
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
	writeJSON(w, 200, map[string]any{
		"version":    core.Version,
		"code":       dev.Code,
		"public_key": dev.PublicKey,
		"platform":   runtime.GOOS,
		"config":     cfg,
		"serve_on":   serveOn,
		"socks_on":   socksOn,
		"kind":       kind,
		"hub_ok":     hubOK,
		"hub_error":  errString(err),
		"hub":        st,
		"logs":       logs,
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func freePort(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
