// Package mesh 是「雲远程」核心模块的组网层：负责 EasyTier 内核的凭据、起停与状态。
//
// 5.0 的架构里，组网是第一等的传输底座，而不是旁路：
//   - 飞牛端（master）自己生成凭据、拉起内核、宣告局域网段；
//   - Windows 端与 Android 端（member）从账号服务领取同一份凭据后入网；
//   - 上层功能（远程控制、文件、剪贴板、代理）统一通过 core/route 走这张网。
//
// 本包不关心「怎么放行防火墙」「内核放在哪」这类平台差异，那些交给 Hook。
package mesh

import (
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"yunremote/core/profile"
)

// Mode 内核运行方式。
type Mode string

const (
	// ModeProcess：由本进程拉起 easytier-core（飞牛端、Windows 端）。
	ModeProcess Mode = "process"
	// ModeExternal：内核在别处（Android 的 JNI/VpnService），这里只维护状态与凭据。
	ModeExternal Mode = "external"
)

// Options 构造参数。
type Options struct {
	DataDir    string     // 凭据与日志目录
	ExportCIDR string     // 默认宣告的局域网段（主节点用）
	CorePath   string     // 显式指定内核可执行文件
	Mode       Mode       // 默认 ModeProcess
	Hostname   string     // 内核里的主机名
	Logf       func(string, ...any)
	Hook       Hook // 平台钩子，可为 nil
	// NoGenerate 没有凭据时不自动生成一套：服务宿主只认账号服务下发的凭据，
	// 自己造一张网会让机器各挂各的，看着入网了其实谁也连不上。
	NoGenerate bool
}

// Manager 组网内核的运行时管理者。
type Manager struct {
	mu    sync.Mutex
	opt   Options
	prof  profile.Profile
	pfile string
	hook  Hook

	proc     *exec.Cmd
	started  time.Time
	lastErr  string
	restarts int
	netOK    bool
	netAt    time.Time
}

// New 打开（必要时生成）凭据并返回管理者。此时不启动内核。
func New(opt Options) *Manager {
	if opt.Mode == "" {
		opt.Mode = ModeProcess
	}
	if opt.Logf == nil {
		opt.Logf = func(string, ...any) {}
	}
	m := &Manager{opt: opt, pfile: profile.Path(opt.DataDir), hook: opt.Hook}
	if m.hook == nil {
		m.hook = NopHook{}
	}
	p, ok := profile.Load(opt.DataDir)
	if !ok && opt.NoGenerate {
		// 空凭据：等账号下发，先不落盘
		p = profile.Profile{}
	} else if !ok {
		p = profile.Generate(opt.ExportCIDR)
		p.Source = "local"
		if err := profile.Save(opt.DataDir, p); err != nil {
			opt.Logf("组网凭据写入失败：%v", err)
		}
	} else {
		p.Normalize(opt.ExportCIDR)
		// 服务宿主只认账号下发的凭据：本机自造的那份（source=local）一律忽略，
		// 免得升级后带着一张孤立网「假装入网」。
		if opt.NoGenerate && p.Source != "account" {
			p = profile.Profile{}
		}
	}
	m.prof = p
	return m
}

// Profile 当前凭据副本。
func (m *Manager) Profile() profile.Profile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prof
}

// Apply 用外部（账号服务）领到的凭据覆盖本地，并按需重启内核。
// 返回是否真的换了网。
func (m *Manager) Apply(p profile.Profile) bool {
	if p.NetworkName == "" {
		return false
	}
	m.mu.Lock()
	changed := p.NetworkName != m.prof.NetworkName || p.NetworkSecret != m.prof.NetworkSecret
	p.Source = "account"
	p.Normalize(m.opt.ExportCIDR)
	m.prof = p
	m.mu.Unlock()
	_ = profile.Save(m.opt.DataDir, p)
	if changed && m.Running() {
		m.Stop()
		_ = m.Start()
	}
	return changed
}

func (m *Manager) save() {
	m.mu.Lock()
	p := m.prof
	m.mu.Unlock()
	_ = profile.Save(m.opt.DataDir, p)
}

// CoreBin 找内核可执行文件：显式配置 > 程序同目录 > 数据目录。
func (m *Manager) CoreBin() string {
	name := "easytier-core"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	m.mu.Lock()
	explicit := m.prof.CorePath
	m.mu.Unlock()
	if explicit == "" {
		explicit = m.opt.CorePath
	}
	cands := []string{}
	if explicit != "" {
		cands = append(cands, explicit)
	}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), name))
	}
	cands = append(cands, filepath.Join(m.opt.DataDir, name))
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// args 拼启动参数。注意 -p 是多值参数，必须放最后。
func (m *Manager) args() []string {
	m.mu.Lock()
	p := m.prof
	m.mu.Unlock()
	host := strings.TrimSpace(m.opt.Hostname)
	if host == "" {
		host = "yunremote-node"
	}
	a := []string{
		"--network-name", p.NetworkName,
		"--network-secret", p.NetworkSecret,
		"-i", p.IPv4,
		"-l", "tcp://0.0.0.0:11010",
		"--hostname", host,
		"--instance-name", "yunremote",
		"-r", "127.0.0.1:15888",
	}
	if cidr := strings.TrimSpace(p.ExportCIDR); cidr != "" {
		a = append(a, "-n", cidr)
	}
	if len(p.Peers) > 0 {
		a = append(a, "-p")
		a = append(a, p.Peers...)
	}
	return a
}

// Start 拉起内核。幂等：已在跑就返回。
//
// 注意：这里不能「持着 m.mu 去调 CoreBin()/args()」——那两个方法自己会加锁，
// sync.Mutex 不可重入，会当场死锁（5.0 首版在桌面端点开组网就整块卡住的根因）。
// 所以先在锁内只看一眼状态、拷出凭据，出锁后再取路径与参数。
func (m *Manager) Start() error {
	if m.opt.Mode == ModeExternal {
		m.mu.Lock()
		if !m.prof.Enabled {
			m.mu.Unlock()
			return errors.New("组网未启用")
		}
		m.started = time.Now()
		m.lastErr = ""
		m.mu.Unlock()
		return nil
	}

	m.mu.Lock()
	if m.proc != nil && m.proc.Process != nil {
		m.mu.Unlock()
		return nil
	}
	enabled := m.prof.Enabled
	hasNet := strings.TrimSpace(m.prof.NetworkName) != ""
	m.mu.Unlock()
	if !enabled {
		return errors.New("组网未启用")
	}
	// 没有凭据就不要凭空造一张网：服务版只认账号服务下发的网名，
	// 自己乱生成会让每台机器各挂一张孤立网，看起来「入网成功」却谁也连不上。
	if !hasNet {
		m.mu.Lock()
		m.lastErr = "还没有组网凭据，请先在界面登录账号领取"
		m.mu.Unlock()
		return errors.New("还没有组网凭据，请先在界面登录账号领取")
	}

	bin := m.CoreBin()
	if bin == "" {
		m.mu.Lock()
		m.lastErr = "找不到组网内核 easytier-core，请把它放到程序同目录或数据目录"
		m.mu.Unlock()
		return errors.New("找不到组网内核 easytier-core，请把它放到程序同目录或数据目录")
	}
	logPath := filepath.Join(m.opt.DataDir, "mesh.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		m.mu.Lock()
		m.lastErr = "打不开组网日志: " + err.Error()
		m.mu.Unlock()
		return err
	}
	cmd := exec.Command(bin, m.args()...)
	cmd.Dir = filepath.Dir(bin)
	cmd.Stdout = f
	cmd.Stderr = f

	// 抢一次：并发两次点开关时，只让第一个真正起进程
	m.mu.Lock()
	if m.proc != nil && m.proc.Process != nil {
		m.mu.Unlock()
		_ = f.Close()
		return nil
	}
	if err := cmd.Start(); err != nil {
		m.lastErr = "拉起组网内核失败: " + err.Error()
		m.mu.Unlock()
		_ = f.Close()
		return err
	}
	m.proc = cmd
	m.started = time.Now()
	m.lastErr = ""
	net := m.prof.NetworkName
	ip := m.prof.IPv4
	cidr := m.prof.ExportCIDR
	m.mu.Unlock()

	m.opt.Logf("组网内核已启动：网名 %s，本机 %s，代理 %s", net, ip, cidr)

	go func() {
		time.Sleep(2 * time.Second)
		if err := m.hook.Ensure(m.virtualCIDR()); err != nil {
			m.opt.Logf("组网放行：%v", err)
		}
		m.markNetChecked()
		m.watchPeerAccess()
	}()

	go func(c *exec.Cmd, file *os.File) {
		err := c.Wait()
		_ = file.Close()
		m.mu.Lock()
		if m.proc == c {
			m.proc = nil
			if err != nil {
				m.lastErr = "组网内核退出: " + err.Error()
			}
		}
		m.mu.Unlock()
		if err != nil {
			m.opt.Logf("组网内核退出：%v", err)
		}
	}(cmd, f)
	return nil
}

// Stop 停内核。
func (m *Manager) Stop() {
	m.mu.Lock()
	c := m.proc
	m.proc = nil
	m.mu.Unlock()
	if c != nil && c.Process != nil {
		_ = c.Process.Kill()
	}
	m.hook.Remove(m.virtualCIDR())
}

// Running 是否在跑。
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc != nil && m.proc.Process != nil
}

// SetEnabled 开关组网，并立即生效。
func (m *Manager) SetEnabled(on bool) error {
	m.mu.Lock()
	m.prof.Enabled = on
	m.mu.Unlock()
	m.save()
	if on {
		return m.Start()
	}
	m.Stop()
	return nil
}

// Rotate 换凭据并重启。已入网的其他端需要重新领取。
func (m *Manager) Rotate() error {
	m.Stop()
	m.mu.Lock()
	m.prof = m.prof.Rotate(m.opt.ExportCIDR)
	m.mu.Unlock()
	m.save()
	return m.Start()
}

// State 给面板和客户端看的快照（字段与 4.x 的 /api/mesh 完全兼容）。
type State struct {
	Enabled     bool     `json:"enabled"`
	Running     bool     `json:"running"`
	NetworkName string   `json:"network_name"`
	IPv4        string   `json:"ipv4"`
	ExportCIDR  string   `json:"export_cidr"`
	Peers       []string `json:"peers"`
	Uptime      string   `json:"uptime"`
	LastError   string   `json:"last_error"`
	CoreReady   bool     `json:"core_ready"`
	Reachable   bool     `json:"reachable"`
	NetReady    bool     `json:"net_ready"`
	NetHelper   bool     `json:"net_helper"`
	NetChecked  string   `json:"net_checked"`
	CreatedAt   string   `json:"created_at"`
	Mode        string   `json:"mode"`
}

// State 当前状态。
func (m *Manager) State() State {
	m.mu.Lock()
	p := m.prof
	run := (m.proc != nil && m.proc.Process != nil) || (m.opt.Mode == ModeExternal && !m.started.IsZero())
	started := m.started
	lastErr := m.lastErr
	netOK := m.netOK
	netAt := m.netAt
	m.mu.Unlock()

	s := State{
		Enabled:     p.Enabled,
		Running:     run,
		NetworkName: p.NetworkName,
		IPv4:        p.IPv4,
		ExportCIDR:  p.ExportCIDR,
		Peers:       p.Peers,
		LastError:   lastErr,
		CoreReady:   m.opt.Mode == ModeExternal || m.CoreBin() != "",
		NetReady:    netOK,
		NetHelper:   m.hook.Ready(),
		CreatedAt:   p.CreatedAt.Format("2006-01-02 15:04"),
		Mode:        string(m.opt.Mode),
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

// TOML 导出给别人导入的原生配置。
func (m *Manager) TOML(hostname string) string { return m.Profile().TOML(hostname) }

func (m *Manager) virtualCIDR() string {
	m.mu.Lock()
	ipStr := m.prof.IPv4
	m.mu.Unlock()
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil || ip.To4() == nil {
		return profile.VirtualCIDR
	}
	return (&net.IPNet{IP: ip.To4().Mask(net.CIDRMask(24, 32)), Mask: net.CIDRMask(24, 32)}).String()
}

func (m *Manager) markNetChecked() {
	ok := m.hook.Check(m.virtualCIDR())
	m.mu.Lock()
	m.netOK = ok
	m.netAt = time.Now()
	m.mu.Unlock()
}

func (m *Manager) watchPeerAccess() {
	m.mu.Lock()
	watch := m.opt.Mode == ModeProcess && runtime.GOOS == "linux"
	m.mu.Unlock()
	if !watch {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		if !m.Running() {
			return
		}
		if err := m.hook.Ensure(m.virtualCIDR()); err != nil {
			m.opt.Logf("组网放行自检：%v", err)
		}
		m.markNetChecked()
	}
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

func init() {
	log.SetFlags(log.LstdFlags)
}
