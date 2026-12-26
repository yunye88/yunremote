// 雲远程 服务端管理面板
//
// 职责：显示运行状态、分发客户端连接参数、登记设备、生成配对码与内网访问配置。
// 不参与音视频转发（那是 hbbs/hbbr 的职责），所以本面板崩溃不影响已建立的远控会话。
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

type Config struct {
	Listen       string `json:"listen"`
	DataDir      string `json:"data_dir"`
	IDServer     string `json:"id_server"`
	Relay        string `json:"relay"`
	PublicKey    string `json:"public_key"`
	WGPubkey     string `json:"wg_public_key"`
	WGEndpoint   string `json:"wg_endpoint"`
	LANCIDR      string `json:"lan_cidr"`
	Token        string `json:"token"`
}

type Status struct {
	Version   string    `json:"version"`
	Uptime    string    `json:"uptime"`
	IDServer  string    `json:"id_server"`
	Relay     string    `json:"relay"`
	PublicKey string    `json:"public_key"`
	Devices   int       `json:"devices"`
	Time      time.Time `json:"time"`
}

var (
	startedAt = time.Now()
	version   = "1.0.0"
	cfgPath   = flag.String("config", "config.json", "配置文件路径")
	openAfter = flag.Bool("open", false, "启动后自动打开浏览器面板")
	cfg       Config
	store     *Store
	wg        WGKeys
	// M2 通道的两个服务端组件：会合表与中继配对表
	sharedRV    = newRendezvous()
	sharedRelay = newRelayRegistry()
	// 1.0.0 外网组网内核（EasyTier），懒加载
	sharedMesh *Mesh
)

func loadConfig(path string) Config {
	c := Config{Listen: ":8088", DataDir: "./data", LANCIDR: "192.168.0.0/24", WGEndpoint: ""}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &c); err != nil {
			log.Fatalf("配置解析失败: %v", err)
		}
	} else {
		log.Printf("未找到配置，使用默认值并写入 %s", path)
		saveConfig(path, c)
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.LANCIDR == "" {
		c.LANCIDR = "192.168.0.0/24"
	}
	return c
}

func saveConfig(path string, c Config) {
	raw, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		log.Printf("写入配置失败: %v", err)
	}
}

// readServerKey 读取 hbbs 生成的公钥，客户端配置需要它。
func readServerKey(dataDir string) string {
	for _, name := range []string{"id_ed25519.pub", "key.pub"} {
		if raw, err := os.ReadFile(filepath.Join(dataDir, name)); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

func loadWG(dataDir string) WGKeys {
	path := filepath.Join(dataDir, "wg.json")
	if raw, err := os.ReadFile(path); err == nil {
		var k WGKeys
		if json.Unmarshal(raw, &k) == nil && k.Private != "" {
			return k
		}
	}
	k, err := newWGKeys()
	if err != nil {
		log.Printf("生成 WireGuard 密钥失败: %v", err)
		return WGKeys{}
	}
	if raw, err := json.MarshalIndent(k, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0o600)
	}
	return k
}

func authorized(r *http.Request) bool {
	if cfg.Token == "" {
		return true
	}
	return r.Header.Get("X-Token") == cfg.Token || r.URL.Query().Get("token") == cfg.Token
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func main() {
	setupConsole()
	flag.Parse()
	cfg = loadConfig(*cfgPath)
	if cfg.PublicKey == "" {
		cfg.PublicKey = readServerKey(cfg.DataDir)
	}
	store = NewStore(cfg.DataDir)
	wg = loadWG(cfg.DataDir)
	if cfg.WGPubkey == "" && wg.Public != "" {
		cfg.WGPubkey = wg.Public
		saveConfig(*cfgPath, cfg)
	}

	// 1.0.0：拉起外网组网内核。失败不影响面板本身，前端会显示原因。
	sharedMesh = newMesh(cfg.DataDir, cfg.LANCIDR)
	if err := sharedMesh.Start(); err != nil {
		log.Printf("外网组网未启动：%v", err)
	}

	serve(newMux())
}

// newMux 装配全部路由；单独抽出来，测试里可以直接用 httptest 打接口。
func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	registerRV(mux, sharedRV, sharedRelay)
	if sharedMesh != nil {
		registerMesh(mux, sharedMesh)
	}

	mux.HandleFunc("GET /api/status", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, Status{
			Version:   version,
			Uptime:    time.Since(startedAt).Truncate(time.Second).String(),
			IDServer:  cfg.IDServer,
			Relay:     cfg.Relay,
			PublicKey: cfg.PublicKey,
			Devices:   len(store.ListDevices()),
			Time:      time.Now(),
		})
	}))

	mux.HandleFunc("GET /api/config", guard(func(w http.ResponseWriter, r *http.Request) {
		safe := cfg
		safe.Token = ""
		writeJSON(w, http.StatusOK, safe)
	}))

	mux.HandleFunc("POST /api/config", guard(func(w http.ResponseWriter, r *http.Request) {
		var in Config
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "参数错误"})
			return
		}
		if in.IDServer != "" {
			cfg.IDServer = in.IDServer
		}
		if in.Relay != "" {
			cfg.Relay = in.Relay
		}
		if in.WGEndpoint != "" {
			cfg.WGEndpoint = in.WGEndpoint
		}
		if in.PublicKey != "" {
			cfg.PublicKey = in.PublicKey
		}
		if in.LANCIDR != "" {
			cfg.LANCIDR = in.LANCIDR
		}
		saveConfig(*cfgPath, cfg)
		writeJSON(w, http.StatusOK, map[string]string{"result": "ok"})
	}))

	mux.HandleFunc("GET /api/devices", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.ListDevices())
	}))

	mux.HandleFunc("POST /api/devices", guard(func(w http.ResponseWriter, r *http.Request) {
		var d Device
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil || d.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少设备 ID"})
			return
		}
		writeJSON(w, http.StatusOK, store.UpsertDevice(d))
	}))

	mux.HandleFunc("DELETE /api/devices/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		if store.RemoveDevice(r.PathValue("id")) {
			writeJSON(w, http.StatusOK, map[string]string{"result": "ok"})
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "设备不存在"})
	}))

	mux.HandleFunc("POST /api/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		code := store.NewPairCode(5 * time.Minute)
		writeJSON(w, http.StatusOK, code)
	}))

	// 客户端扫码/输码换取连接参数；用掉即失效。
	mux.HandleFunc("POST /api/pair/verify", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code   string `json:"code"`
			Device Device `json:"device"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "参数错误"})
			return
		}
		if !store.ConsumePairCode(in.Code) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "配对码无效或已过期"})
			return
		}
		if in.Device.ID != "" {
			store.UpsertDevice(in.Device)
		}
		if cfg.PublicKey == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "服务端尚未配置 hbbs 公钥"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id_server":  cfg.IDServer,
			"relay":      cfg.Relay,
			"public_key": cfg.PublicKey,
		})
	})

	mux.HandleFunc("GET /api/wg/client", guard(func(w http.ResponseWriter, r *http.Request) {
		clientPriv, _ := newWGKeys()
		text := RenderClientConfig(wg, cfg.WGEndpoint, clientPriv.Private, "10.66.0.2/24", cfg.LANCIDR)
		writeJSON(w, http.StatusOK, map[string]string{
			"config":       text,
			"client_pubkey": clientPriv.Public,
		})
	}))

	mux.HandleFunc("GET /api/wg/server", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"config": fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s\nListenPort = %d\n\n# 客户端公钥从 /api/wg/client 获取后追加到此处\n",
				wg.Private, wg.Address, wg.Port),
		})
	}))

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		page, err := webFS.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, "页面缺失", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})

	return mux
}

func serve(mux *http.ServeMux) {
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	url := panelURL(cfg.Listen)
	log.Printf("雲远程管理面板已启动：%s（版本 %s）", url, version)
	log.Printf("关闭本窗口即停止服务。")
	if *openAfter {
		go func() {
			time.Sleep(400 * time.Millisecond)
			if err := openBrowser(url); err != nil {
				log.Printf("没能自动打开浏览器，请手动访问 %s：%v", url, err)
			}
		}()
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("面板启动失败：%v", err)
	}
}

// panelURL 把监听地址变成可点的本机地址，例如 ":8088" → "http://127.0.0.1:8088/"。
func panelURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://" + listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// openBrowser 用系统默认浏览器打开面板（Windows 走 rundll32，Linux 走 xdg-open）。
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
