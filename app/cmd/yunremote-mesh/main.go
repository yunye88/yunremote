// 雲远程 组网内核宿主（Windows 服务）
//
// 背景：Windows 上创建虚拟网卡（TUN）需要管理员权限。让用户每次去右键
// 「以管理员身份运行」很别扭，弹 UAC 又会打断正在进行的远控会话。
// 所以把组网内核交给一个随安装注册、开机自启的本机服务托管：
//   - 安装时提权一次（注册服务），之后完全没有 UAC；
//   - 桌面端只通过本机回环 HTTP 指挥它（起停、换凭据、读状态）；
//   - 服务以 SYSTEM 身份运行，能正常建 TUN；退出时把子进程一起收掉。
//
// 子命令：
//
//	yunremote-mesh -install     注册并启动服务（安装器调用）
//	yunremote-mesh -uninstall   停止并删除服务（卸载器调用）
//	yunremote-mesh -console     前台运行 + 打印日志（调试用）
//	yunremote-mesh -run         SCM 启动入口（服务里配置的命令行）
//
// 数据目录固定为 %PROGRAMDATA%\YunRemote：服务跑在 Session 0，读不到
// 某个普通用户的 %LOCALAPPDATA%，凭据与控制令牌都放这份公共目录里，
// 安装器会把这个目录设成 Users 可改（桌面端要能读到令牌与凭据）。
//
//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"yunremote/app/internal/core"
	coremesh "yunremote/core/mesh"
	"yunremote/core/profile"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	svcName  = "YunRemoteMesh"
	svcTitle = "雲远程组网内核"
	apiAddr  = "127.0.0.1:18667"
)

// dataDir 公共数据目录（用户可读、服务可写）。
func dataDir() string {
	base := os.Getenv("PROGRAMDATA")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "YunRemote")
}

// tokenPath 本机控制令牌文件。
func tokenPath() string { return filepath.Join(dataDir(), "mesh-token.txt") }

// loadToken 读令牌，没有就生成一个。
func loadToken() string {
	if raw, err := os.ReadFile(tokenPath()); err == nil {
		if t := strings.TrimSpace(string(raw)); t != "" {
			return t
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	t := hex.EncodeToString(buf)
	_ = os.MkdirAll(dataDir(), 0o755)
	_ = os.WriteFile(tokenPath(), []byte(t+"\n"), 0o644)
	return t
}

// host 服务里真正干活的东西：一个组网内核管理者 + 一圈本机 HTTP 接口。
type host struct {
	m     *coremesh.Manager
	token string
	srv   *http.Server
	logf  func(string, ...any)
	mu    sync.Mutex
}

func newHost(logf func(string, ...any)) *host {
	dir := dataDir()
	_ = os.MkdirAll(dir, 0o755)
	m := coremesh.New(coremesh.Options{
		DataDir:    dir,
		Mode:       coremesh.ModeProcess,
		Hostname:   "yunremote-" + shortHost(),
		Logf:       logf,
		Hook:       coremesh.DefaultHook(logf),
		NoGenerate: true,
	})
	return &host{m: m, token: loadToken(), logf: logf}
}

func shortHost() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "win"
	}
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if s == "" {
		return "win"
	}
	if len(s) > 24 {
		s = s[:24]
	}
	return s
}

// start 起 HTTP 服务（不自动拉起内核；内核由桌面端按需开关）。
func (h *host) start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", h.guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "service": svcName, "version": core.Version})
	}))
	mux.HandleFunc("GET /api/status", h.guard(func(w http.ResponseWriter, r *http.Request) {
		p := h.m.Profile()
		writeJSON(w, 200, map[string]any{
			"state":   h.m.State(),
			"profile": p,
			"toml":    p.TOML("我的设备"),
		})
	}))
	mux.HandleFunc("POST /api/apply", h.guard(func(w http.ResponseWriter, r *http.Request) {
		var p profile.Profile
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, 400, map[string]string{"error": "凭据格式不对"})
			return
		}
		changed := h.m.Apply(p)
		writeJSON(w, 200, map[string]any{"ok": true, "changed": changed, "state": h.m.State()})
	}))
	mux.HandleFunc("POST /api/set", h.guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Enabled == nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		if err := h.m.SetEnabled(*in.Enabled); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "state": h.m.State()})
			return
		}
		// 起得来不等于入网成功：等一秒看内核还在不在
		if *in.Enabled {
			time.Sleep(1200 * time.Millisecond)
			if !h.m.Running() {
				st := h.m.State()
				_ = h.m.SetEnabled(false)
				msg := strings.TrimSpace(st.LastError)
				if msg == "" {
					msg = "组网内核没能起来"
				}
				writeJSON(w, 200, map[string]any{"ok": false, "error": msg, "state": h.m.State()})
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": h.m.State()})
	}))

	ln, err := net.Listen("tcp", apiAddr)
	if err != nil {
		return fmt.Errorf("本机接口监听失败：%w", err)
	}
	h.srv = &http.Server{Handler: mux}
	go func() {
		if err := h.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			h.logf("本机接口退出：%v", err)
		}
	}()
	h.logf("组网宿主就绪：%s，数据目录 %s", apiAddr, dataDir())
	return nil
}

// guard 本机接口也要令牌：回环端口虽然只对本机开放，
// 但同机任何进程都能访问，不能让人随便把人踢下线或换网。
func (h *host) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if t := strings.TrimSpace(r.Header.Get("X-Token")); t == "" || t != h.token {
			writeJSON(w, 403, map[string]string{"error": "令牌不对"})
			return
		}
		next(w, r)
	}
}

func (h *host) stop() {
	if h.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = h.srv.Shutdown(ctx)
		cancel()
	}
	h.m.Stop()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ---------- 服务外壳 ----------

type program struct {
	h    *host
	done chan struct{}
}

func (p *program) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	if err := p.h.start(); err != nil {
		log.Printf("启动失败：%v", err)
		changes <- svc.Status{State: svc.Stopped}
		return false, 1
	}
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range r {
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			p.h.stop()
			changes <- svc.Status{State: svc.Stopped}
			return false, 0
		}
	}
	return false, 0
}

func exePath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

func install() error {
	exe := exePath()
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连不上服务管理器（需要管理员权限）：%w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(svcName); err == nil {
		// 已存在：先把旧实例停掉并删掉，再按新二进制重开
		_, _ = s.Control(svc.Stop)
		time.Sleep(1500 * time.Millisecond)
		_ = s.Delete()
		s.Close()
		time.Sleep(500 * time.Millisecond)
	}
	s, err := m.CreateService(svcName, exe, mgr.Config{
		DisplayName: svcTitle,
		Description: "雲远程的组网内核宿主：负责入网、建虚拟网卡，供桌面端随时开关",
		StartType:   mgr.StartAutomatic,
	}, "-run")
	if err != nil {
		return fmt.Errorf("注册服务失败：%w", err)
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		return fmt.Errorf("启动服务失败：%w", err)
	}
	fmt.Println("服务已注册并启动：", svcName)
	return nil
}

func uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连不上服务管理器（需要管理员权限）：%w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		return nil // 本来就没装
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	time.Sleep(1200 * time.Millisecond)
	if err := s.Delete(); err != nil {
		return fmt.Errorf("删除服务失败：%w", err)
	}
	fmt.Println("服务已删除：", svcName)
	return nil
}

func main() {
	var (
		doInstall   = flag.Bool("install", false, "注册并启动服务")
		doUninstall = flag.Bool("uninstall", false, "停止并删除服务")
		doConsole   = flag.Bool("console", false, "前台运行（调试）")
		doRun       = flag.Bool("run", false, "SCM 启动入口")
	)
	flag.Parse()

	// 服务模式没有控制台，日志写文件
	logf := func(format string, a ...any) {
		line := fmt.Sprintf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
		if f, err := os.OpenFile(filepath.Join(dataDir(), "meshsvc.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.WriteString(line)
			_ = f.Close()
		}
	}

	switch {
	case *doInstall:
		if err := install(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	case *doUninstall:
		if err := uninstall(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	case *doConsole:
		h := newHost(func(format string, a ...any) {
			logf(format, a...)
			log.Printf(format, a...)
		})
		if err := h.start(); err != nil {
			log.Fatal(err)
		}
		select {}
	case *doRun:
		// 走 SCM
	default:
		// 没参数也从 SCM 入口尝试（服务配置里写的是 -run）
	}

	isSvc, err := svc.IsWindowsService()
	if err != nil {
		log.Fatal(err)
	}
	if !isSvc {
		fmt.Println("这是给 Windows 服务用的程序。调试请加 -console；安装请加 -install（管理员）。")
		return
	}
	p := &program{h: newHost(logf)}
	if err := svc.Run(svcName, p); err != nil {
		log.Printf("服务运行失败：%v", err)
	}
}
