package main

// mesh.go —— 外网组网内核（1.0.0 新增）
//
// 背景：家里的宽带出口在运营商网关后面，从公网任何端口都进不来（实测所有端口被上游 503/超时）。
// 所以「手机在 4G 下远控家里电脑」只能走「内网机器主动往公网拨」这条路。
//
// 做法：服务端（NAS）内嵌 EasyTier 内核，主动连社区公共节点组成一张虚拟网；
// 同时把家里的局域网段（默认 192.168.0.0/24）作为「子网代理」宣告出去。
// 手机装 EasyTier 客户端、用同一份凭据加入这张网，就能直接访问 192.168.0.60:8899。
//
// 关键点：全程只有出站连接，不需要端口映射、不需要 DDNS、不需要公网 IP、不需要自备 VPS。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 默认公共节点池：都是社区公益节点，任意一个可用即可，多个并存由内核自动选优。
// 顺序按实测延迟从低到高；不可用的（如 et.sumnight.top）不放进来。
var defaultMeshPeers = []string{
	"tcp://183.230.36.171:11010",
	"tcp://net.vpspersonxu.xyz:11010",
	"tcp://easytier.weiai.org.cn:11010",
	"tcp://et1.fuis.top:11010",
}

// MeshConfig 组网凭据，落盘在 data_dir/mesh.json。手机端需要这三样：网名、密钥、节点。
type MeshConfig struct {
	Enabled       bool      `json:"enabled"`
	NetworkName   string    `json:"network_name"`
	NetworkSecret string    `json:"network_secret"`
	IPv4          string    `json:"ipv4"`        // 服务端自己的虚拟 IP，固定 .1
	ExportCIDR    string    `json:"export_cidr"` // 宣告给别人的局域网段
	Peers         []string  `json:"peers"`
	CorePath      string    `json:"core_path,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// Mesh 内核进程的运行时状态。
type Mesh struct {
	mu       sync.Mutex
	cfg      MeshConfig
	path     string
	dataDir  string
	proc     *exec.Cmd
	started  time.Time
	lastErr  string
	restarts int
	netOK    bool      // 上次自检：虚拟网访问是否已放行
	netAt    time.Time // 上次自检时间
}

func newMesh(dataDir, exportCIDR string) *Mesh {
	m := &Mesh{dataDir: dataDir, path: filepath.Join(dataDir, "mesh.json")}
	raw, err := os.ReadFile(m.path)
	if err == nil {
		if json.Unmarshal(raw, &m.cfg) == nil && m.cfg.NetworkName != "" {
			if m.cfg.ExportCIDR == "" {
				m.cfg.ExportCIDR = exportCIDR
			}
			if len(m.cfg.Peers) == 0 {
				m.cfg.Peers = defaultMeshPeers
			}
			if m.cfg.IPv4 == "" {
				m.cfg.IPv4 = "10.144.144.1"
			}
			return m
		}
	}
	// 首次运行：生成一套只属于这个用户的凭据
	m.cfg = MeshConfig{
		Enabled:       true,
		NetworkName:   "yunremote-" + randHex(4),
		NetworkSecret: randHex(16),
		IPv4:          "10.144.144.1",
		ExportCIDR:    exportCIDR,
		Peers:         defaultMeshPeers,
		CreatedAt:     time.Now(),
	}
	m.save()
	return m
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (m *Mesh) save() {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := json.MarshalIndent(m.cfg, "", "  ")
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		log.Printf("组网配置目录创建失败: %v", err)
		return
	}
	if err := os.WriteFile(m.path, raw, 0o600); err != nil {
		log.Printf("组网配置写入失败: %v", err)
	}
}

// coreBin 找内核可执行文件：配置里指定 > 同目录 > 数据目录。
func (m *Mesh) coreBin() string {
	name := "easytier-core"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidates := []string{}
	if m.cfg.CorePath != "" {
		candidates = append(candidates, m.cfg.CorePath)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name))
	}
	candidates = append(candidates, filepath.Join(m.dataDir, name))
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// args 拼启动参数。注意 -p 是多值参数，必须放最后，否则会把后面的选项当成节点地址。
func (m *Mesh) args() []string {
	a := []string{
		"--network-name", m.cfg.NetworkName,
		"--network-secret", m.cfg.NetworkSecret,
		"-i", m.cfg.IPv4,
		"-l", "tcp://0.0.0.0:11010",
		"--hostname", "yunremote-nas",
		"--instance-name", "yunremote",
		"-r", "127.0.0.1:15888",
	}
	if cidr := strings.TrimSpace(m.cfg.ExportCIDR); cidr != "" {
		a = append(a, "-n", cidr)
	}
	if len(m.cfg.Peers) > 0 {
		a = append(a, "-p")
		a = append(a, m.cfg.Peers...)
	}
	return a
}

// Start 拉起内核。幂等：已在跑就返回。
func (m *Mesh) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc != nil && m.proc.Process != nil {
		return nil
	}
	if !m.cfg.Enabled {
		return fmt.Errorf("组网未启用")
	}
	bin := m.coreBin()
	if bin == "" {
		m.lastErr = "找不到组网内核 easytier-core，请把它放到数据目录或程序同目录"
		return fmt.Errorf("%s", m.lastErr)
	}
	logPath := filepath.Join(m.dataDir, "mesh.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		m.lastErr = "打不开组网日志: " + err.Error()
		return err
	}
	cmd := exec.Command(bin, m.args()...)
	cmd.Dir = filepath.Dir(bin)
	cmd.Stdout = f
	cmd.Stderr = f
	// 把 wintun.dll 所在目录放进 PATH 的同目录已由 cmd.Dir 覆盖；Windows 下 DLL 按 exe 目录查找
	if err := cmd.Start(); err != nil {
		f.Close()
		m.lastErr = "拉起组网内核失败: " + err.Error()
		return err
	}
	m.proc = cmd
	m.started = time.Now()
	m.lastErr = ""
	log.Printf("组网内核已启动：网名 %s，本机 %s，代理 %s", m.cfg.NetworkName, m.cfg.IPv4, m.cfg.ExportCIDR)

	// 等 tun 设备就绪再放行，然后进入常驻自检。
	go func() {
		time.Sleep(2 * time.Second)
		if err := m.ensurePeerAccess(); err != nil {
			log.Printf("组网放行: %v", err)
		}
		m.markNetChecked()
		m.watchPeerAccess()
	}()

	go func(c *exec.Cmd, file *os.File) {
		err := c.Wait()
		file.Close()
		m.mu.Lock()
		if m.proc == c {
			m.proc = nil
			if err != nil {
				m.lastErr = "组网内核退出: " + err.Error()
			}
		}
		m.mu.Unlock()
		if err != nil {
			log.Printf("组网内核退出: %v", err)
		}
	}(cmd, f)
	return nil
}

// Stop 停内核。
func (m *Mesh) Stop() {
	m.mu.Lock()
	c := m.proc
	m.proc = nil
	m.mu.Unlock()
	if c != nil && c.Process != nil {
		_ = c.Process.Kill()
	}
	m.removePeerAccess()
}

// Running 是否在跑。
func (m *Mesh) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc != nil && m.proc.Process != nil
}

// State 给面板和客户端看的快照。
type MeshState struct {
	Enabled     bool     `json:"enabled"`
	Running     bool     `json:"running"`
	NetworkName string   `json:"network_name"`
	IPv4        string   `json:"ipv4"`
	ExportCIDR  string   `json:"export_cidr"`
	Peers       []string `json:"peers"`
	Uptime      string   `json:"uptime"`
	LastError   string   `json:"last_error"`
	CoreReady   bool     `json:"core_ready"`
	Reachable   bool     `json:"reachable"` // 本机 11010 端口是否在听
	NetReady    bool     `json:"net_ready"` // 虚拟网访问是否已放行（防火墙）
	NetHelper   bool     `json:"net_helper"`// 放行辅助脚本是否就位
	NetChecked  string   `json:"net_checked"`
	CreatedAt   string   `json:"created_at"`
}

func (m *Mesh) State() MeshState {
	m.mu.Lock()
	cfg := m.cfg
	run := m.proc != nil && m.proc.Process != nil
	started := m.started
	lastErr := m.lastErr
	netOK := m.netOK
	netAt := m.netAt
	m.mu.Unlock()
	s := MeshState{
		Enabled:     cfg.Enabled,
		Running:     run,
		NetworkName: cfg.NetworkName,
		IPv4:        cfg.IPv4,
		ExportCIDR:  cfg.ExportCIDR,
		Peers:       cfg.Peers,
		LastError:   lastErr,
		CoreReady:   m.coreBin() != "",
		NetReady:    netOK,
		NetHelper:   netHelperReady(),
		CreatedAt:   cfg.CreatedAt.Format("2006-01-02 15:04"),
	}
	if !netAt.IsZero() {
		s.NetChecked = netAt.Format("15:04:05")
	}
	if run {
		s.Uptime = time.Since(started).Truncate(time.Second).String()
		s.Reachable = probeTCP(net.JoinHostPort("127.0.0.1", "11010"), 800*time.Millisecond) ||
			probeUDP("127.0.0.1:11010")
	}
	return s
}

func probeTCP(addr string, d time.Duration) bool {
	c, err := net.DialTimeout("tcp", addr, d)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func probeUDP(addr string) bool {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// ClientConfigTOML 给手机端 / 其它电脑导入的配置文本（EasyTier 原生 TOML）。
func (m *Mesh) ClientConfigTOML(hostname string) string {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	if hostname == "" {
		hostname = "yunremote-client"
	}
	var b strings.Builder
	b.WriteString("# 雲远程 · 外网组网配置\n")
	b.WriteString("# 用法：把本文件导入 EasyTier 客户端（或在客户端里逐项填写网名与密钥），\n")
	b.WriteString("# 加入成功后，手机就能用家里局域网地址直接连电脑，例如 http://192.168.0.60:8899\n\n")
	b.WriteString(fmt.Sprintf("instance_name = %q\n", "yunremote-"+randHex(3)))
	b.WriteString(fmt.Sprintf("hostname = %q\n\n", hostname))
	b.WriteString("[network_identity]\n")
	b.WriteString(fmt.Sprintf("network_name = %q\n", cfg.NetworkName))
	b.WriteString(fmt.Sprintf("network_secret = %q\n\n", cfg.NetworkSecret))
	for _, p := range cfg.Peers {
		b.WriteString("[[peer]]\n")
		b.WriteString(fmt.Sprintf("uri = %q\n\n", p))
	}
	b.WriteString("[flags]\n")
	b.WriteString("default_protocol = \"tcp\"\n")
	b.WriteString("enable_encryption = true\n")
	b.WriteString("mtu = 1380\n")
	return b.String()
}

// registerMesh 挂载 /api/mesh 系列路由。
func registerMesh(mux *http.ServeMux, m *Mesh) {
	mux.HandleFunc("GET /api/mesh", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.State())
	}))

	// 客户端（桌面端 App）拉取组网凭据：包含密钥，所以必须带 token。
	mux.HandleFunc("GET /api/mesh/client", guard(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		cfg := m.cfg
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"network_name":   cfg.NetworkName,
			"network_secret": cfg.NetworkSecret,
			"ipv4":           cfg.IPv4,
			"export_cidr":    cfg.ExportCIDR,
			"peers":          cfg.Peers,
			"toml":           m.ClientConfigTOML("我的设备"),
			"hint":           "装好 EasyTier 客户端导入上面的 TOML，或手工填写网名与密钥；加入后直接用家里局域网 IP 访问电脑。",
		})
	}))

	mux.HandleFunc("POST /api/mesh/toggle", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "参数错误"})
			return
		}
		m.mu.Lock()
		m.cfg.Enabled = *in.Enabled
		m.mu.Unlock()
		m.save()
		if *in.Enabled {
			if err := m.Start(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		} else {
			m.Stop()
		}
		writeJSON(w, http.StatusOK, m.State())
	}))

	// 换一套凭据（怀疑泄露时用）。会让已加入的手机全部掉线，需要重新导入。
	mux.HandleFunc("POST /api/mesh/rotate", guard(func(w http.ResponseWriter, r *http.Request) {
		m.Stop()
		m.mu.Lock()
		m.cfg.NetworkName = "yunremote-" + randHex(4)
		m.cfg.NetworkSecret = randHex(16)
		m.mu.Unlock()
		m.save()
		_ = m.Start()
		writeJSON(w, http.StatusOK, m.State())
	}))
}
