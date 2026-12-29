package main

// 本机服务端（面板）的起停：把原来「雲远程 服务端面板」那个独立快捷方式做的事收进主程序里，
// 桌面上只留一个图标。面板本身还是 hub 那套页面，这里只是替用户把它拉起来、停下去，
// 再把页面用 iframe 嵌进来（同机不同端口，hub 没设 X-Frame-Options，可以嵌）。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type localHub struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	up     bool // 面板在跑（可能是这次拉起来的，也可能是上次没退、已经在监听）
	port   int
	token  string
	cfgDir string
	last   string // 最近一次启动失败的原因
}

func newLocalHub() *localHub { return &localHub{port: 8088} }

// dir 面板配置与数据放这里：装到程序目录下的 server\，整目录能搬走。
func (h *localHub) dir() string {
	if h.cfgDir != "" {
		return h.cfgDir
	}
	self, err := os.Executable()
	if err != nil {
		h.cfgDir = "server"
		return h.cfgDir
	}
	h.cfgDir = filepath.Join(filepath.Dir(self), "server")
	return h.cfgDir
}

// exe 找同目录的 yunremote-hub.exe。
func (h *localHub) exe() string {
	self, err := os.Executable()
	if err != nil {
		return "yunremote-hub.exe"
	}
	return filepath.Join(filepath.Dir(self), "yunremote-hub.exe")
}

func (h *localHub) running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd != nil && h.cmd.Process != nil {
		return true
	}
	return h.up
}

func (h *localHub) start() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd != nil && h.cmd.Process != nil {
		return nil
	}
	exe := h.exe()
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("没找到 yunremote-hub.exe，请重新安装完整版本")
	}
	dir := h.dir()
	_ = os.MkdirAll(dir, 0o755)
	cfgPath := filepath.Join(dir, "config.json")
	ensureToken(cfgPath)

	// 已经有人占着 8088（比如上一轮没退干净的），先当成已运行处理
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", h.port), 400*time.Millisecond); err == nil {
		_ = c.Close()
		h.token = readToken(cfgPath)
		h.up = true
		return nil
	}

	cmd := exec.Command(exe, "-config", "config.json")
	cmd.Dir = dir
	noConsole(cmd)
	if err := cmd.Start(); err != nil {
		h.last = err.Error()
		return fmt.Errorf("启动面板失败：%w", err)
	}
	h.cmd = cmd
	h.token = readToken(cfgPath)
	go func(c *exec.Cmd) { _ = c.Wait() }(cmd)

	// 等它把端口挂上，最多 3 秒
	for i := 0; i < 30; i++ {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", h.port), 200*time.Millisecond); err == nil {
			_ = c.Close()
			h.up = true
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.last = "面板启动了但端口没起来"
	return fmt.Errorf("%s", h.last)
}

func (h *localHub) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
		h.cmd = nil
	} else if h.up {
		// 不是这次拉起来的（上次没退干净）：按端口找出来收掉，免得一直占着 8088
		if pid := pidOnPort(h.port); pid > 0 {
			k := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/F")
			noConsole(k)
			_ = k.Run()
		}
	}
	h.up = false
}

// pidOnPort 从 netstat 里找监听该端口的进程号。
func pidOnPort(port int) int {
	ns := exec.Command("netstat", "-ano")
	noConsole(ns)
	out, err := ns.Output()
	if err != nil {
		return 0
	}
	needle := fmt.Sprintf(":%d", port)
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.Contains(f[1], needle) {
			continue
		}
		if !strings.EqualFold(f[len(f)-2], "LISTENING") {
			continue
		}
		if pid, err := strconv.Atoi(f[len(f)-1]); err == nil {
			return pid
		}
	}
	return 0
}

// ensureToken 保证面板配置里有令牌和监听端口：没令牌任何人都能调面板接口，第一次启动时补一个。
func ensureToken(path string) {
	m := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	changed := false
	if s, _ := m["token"].(string); s == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		m["token"] = hex.EncodeToString(b)
		changed = true
	}
	if s, _ := m["listen"].(string); s == "" {
		m["listen"] = ":8088"
		changed = true
	}
	if s, _ := m["data_dir"].(string); s == "" {
		m["data_dir"] = "./data"
		changed = true
	}
	if s, _ := m["lan_cidr"].(string); s == "" {
		m["lan_cidr"] = "192.168.0.0/24"
		changed = true
	}
	if !changed {
		return
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	_ = os.WriteFile(path, raw, 0o600)
}

// readToken 读面板配置里的令牌，前端拿它去请求 iframe 里的接口。
func readToken(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var c struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	return c.Token
}

func (a *App) registerLocalHub(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hub/local", func(w http.ResponseWriter, r *http.Request) {
		up := a.localHub.running()
		url := ""
		if up {
			url = fmt.Sprintf("http://127.0.0.1:%d/", a.localHub.port)
			if a.localHub.token != "" {
				url += "?token=" + a.localHub.token
			}
		}
		writeJSON(w, 200, map[string]any{
			"ok":      true,
			"running": up,
			"port":    a.localHub.port,
			"url":     url,
			"error":   a.localHub.last,
		})
	})

	mux.HandleFunc("POST /api/hub/local", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch in.Action {
		case "start":
			if err := a.localHub.start(); err != nil {
				a.logf("本机面板没能启动：%v", err)
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			a.logf("本机面板已启动（127.0.0.1:%d）", a.localHub.port)
		case "stop":
			a.localHub.stop()
			a.logf("本机面板已停止")
		default:
			writeJSON(w, 400, map[string]any{"ok": false, "error": "action 只能是 start 或 stop"})
			return
		}
		up := a.localHub.running()
		url := ""
		if up {
			url = fmt.Sprintf("http://127.0.0.1:%d/", a.localHub.port)
			if a.localHub.token != "" {
				url += "?token=" + a.localHub.token
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "running": up, "port": a.localHub.port, "url": url})
	})
}
