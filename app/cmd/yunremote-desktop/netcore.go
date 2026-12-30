package main

// netcore.go —— 桌面端的「核心模块」装配（5.0 新增）
//
// 5.0 的分层：
//
//	UI 层（本机内嵌页面 / 原生外壳）
//	     ↓ 只发指令、只读状态
//	核心模块（core/mesh + core/route + 账号准入）
//	     ↓
//	功能模块（feature：远控 / 文件 / 剪贴板）
//
// 桌面端在这里把核心模块装起来：登录后向飞牛端的账号服务登记本机、领取同一张网的
// 凭据与属于自己的虚拟 IP；按配置决定是否在本机拉起组网内核（Windows 上创建虚拟网卡
// 需要管理员权限，所以默认不自动开，只把状态与原因如实报给界面）。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"yunremote/app/internal/core"
	coremesh "yunremote/core/mesh"
	"yunremote/core/profile"
)

// netCore 一台桌面机上的核心模块实例。
// svc 非空表示组网交给本机服务托管（不需要管理员权限就能入网）。
type netCore struct {
	m   *coremesh.Manager
	svc *meshSvc
	log func(string, ...any)
}

// newNetCore 按本机数据目录构造（凭据沿用 mesh.json，升级不换网）。
// 若本机装了组网服务，则优先交给服务托管。
func newNetCore(logf func(string, ...any)) *netCore {
	dir, err := core.Dir()
	if err != nil || dir == "" {
		dir = "."
	}
	host, _ := os.Hostname()
	m := coremesh.New(coremesh.Options{
		DataDir:  dir,
		Mode:     coremesh.ModeProcess,
		Hostname: "yunremote-" + shortHost(host),
		Logf:     logf,
		Hook:     coremesh.DefaultHook(logf),
	})
	n := &netCore{m: m, log: logf}
	if s := detectMeshSvc(); s != nil {
		n.svc = s
		logf("组网由本机服务托管，开启组网不再需要管理员身份")
	}
	return n
}

// Enroll 向账号服务登记本机并领取组网凭据。成功即把凭据写进核心模块。
func (n *netCore) Enroll(ctx context.Context, base, token, code, name, platform string) (profile.Profile, error) {
	if strings.TrimSpace(token) == "" {
		return profile.Profile{}, errors.New("还没登录账号")
	}
	if strings.TrimSpace(base) == "" {
		return profile.Profile{}, errors.New("还没设置账号服务地址")
	}
	body, _ := json.Marshal(map[string]string{
		"code":     code,
		"name":     name,
		"platform": platform,
	})
	req, err := http.NewRequestWithContext(ctx, "POST",
		strings.TrimRight(base, "/")+"/api/net/enroll", bytes.NewReader(body))
	if err != nil {
		return profile.Profile{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Client", "桌面端 "+core.Version)

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return profile.Profile{}, fmt.Errorf("连不上账号服务：%w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return profile.Profile{}, errors.New("登录已失效，请重新登录")
	}
	if resp.StatusCode != http.StatusOK {
		return profile.Profile{}, fmt.Errorf("账号服务返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		NetworkName   string   `json:"network_name"`
		NetworkSecret string   `json:"network_secret"`
		VIP           string   `json:"vip"`
		IPv4          string   `json:"ipv4"`
		ExportCIDR    string   `json:"export_cidr"`
		Peers         []string `json:"peers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return profile.Profile{}, fmt.Errorf("账号服务返回的凭据解析失败：%w", err)
	}
	if out.NetworkName == "" {
		return profile.Profile{}, errors.New("账号服务没有返回网名")
	}
	ip := firstStr(out.VIP, out.IPv4)
	p := profile.Profile{
		Enabled:       true,
		NetworkName:   out.NetworkName,
		NetworkSecret: out.NetworkSecret,
		IPv4:          ip,
		ExportCIDR:    out.ExportCIDR,
		Peers:         out.Peers,
		Role:          "member",
		Source:        "account",
	}
	n.Apply(p)
	return p, nil
}

// Profile 当前凭据（服务托管时以服务那份为准）。
func (n *netCore) Profile() profile.Profile {
	if n.svc != nil {
		if st, err := n.svc.status(); err == nil {
			return st.Profile
		}
	}
	return n.m.Profile()
}

// Apply 换凭据（服务托管时交给服务写，保证两边只有一份权威）。
func (n *netCore) Apply(p profile.Profile) bool {
	if n.svc != nil {
		changed, err := n.svc.apply(p)
		if err == nil {
			return changed
		}
		n.log("把凭据交给本机服务失败：%v（改为本进程保管）", err)
	}
	return n.m.Apply(p)
}

// Start 拉起内核（幂等）。
func (n *netCore) Start() error {
	if n.svc != nil {
		return n.svc.set(true)
	}
	return n.m.Start()
}

// Stop 停内核。
func (n *netCore) Stop() {
	if n.svc != nil {
		_ = n.svc.set(false)
		return
	}
	n.m.Stop()
}

// Running 是否在跑。
func (n *netCore) Running() bool {
	if n.svc != nil {
		if st, err := n.svc.status(); err == nil {
			return st.State.Running
		}
		return false
	}
	return n.m.Running()
}

// State 核心模块状态快照。
func (n *netCore) State() coremesh.State {
	if n.svc != nil {
		if st, err := n.svc.status(); err == nil {
			return st.State
		}
	}
	return n.m.State()
}

// SetEnabled 开关组网：既改「要不要入网」的标记，也立即起停内核。
// 界面上的开关必须走这里，否则凭据里 enabled 仍为 true，状态会自相矛盾。
// 起不来（常见原因：没有管理员权限创建不了虚拟网卡）就回滚成关闭，
// 免得每次开机都去重试同一个必然失败的动作。
func (n *netCore) SetEnabled(on bool) error {
	if n.svc != nil {
		return n.svc.set(on)
	}
	if !on {
		return n.m.SetEnabled(false)
	}
	if err := n.m.SetEnabled(true); err != nil {
		_ = n.m.SetEnabled(false)
		return err
	}
	// 进程起得来不等于入网成功：Windows 上非管理员身份创建不了虚拟网卡，
	// 内核会在创建 TUN 时立刻退出。等一下再看，把真实原因交给界面。
	time.Sleep(1200 * time.Millisecond)
	if n.m.Running() {
		return nil
	}
	st := n.m.State()
	_ = n.m.SetEnabled(false)
	msg := strings.TrimSpace(st.LastError)
	hint := meshLogHint()
	if hint != "" {
		msg = hint
	} else if msg == "" {
		msg = "组网内核没能起来"
	}
	switch {
	case strings.Contains(msg, "虚拟网卡"), strings.Contains(msg, "Failed to create adapter"), strings.Contains(msg, "TUN"):
		return fmt.Errorf("%s（请安装本机组网服务，或以管理员身份运行本程序）", msg)
	}
	return fmt.Errorf("%s", msg)
}

// meshLogHint 从组网内核日志尾部找一条能看懂的原因。
// 内核退出时我们只能拿到 exit status，真正的原因（例如创建虚拟网卡失败）在日志里。
func meshLogHint() string {
	dir, err := core.Dir()
	if err != nil || dir == "" {
		return ""
	}
	p := filepath.Join(dir, "mesh.log")
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 8192
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		_, _ = f.Seek(st.Size()-tail, io.SeekStart)
	}
	raw, _ := io.ReadAll(io.LimitReader(f, tail))
	lines := strings.Split(string(raw), "\n")
	lastErr := ""
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-60; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		if strings.Contains(l, "Failed to create adapter") {
			return "创建虚拟网卡失败：内核没能建立 TUN 适配器"
		}
		if lastErr == "" && strings.Contains(l, "ERROR") {
			lastErr = l
		}
	}
	return lastErr
}

// VIP 本机虚拟 IP（未领取时为空）。
func (n *netCore) VIP() string {
	p := n.Profile()
	if p.Source == "" && p.NetworkName == "" {
		return ""
	}
	return p.IPv4
}

// HasProfile 是否已经有可用凭据。
func (n *netCore) HasProfile() bool {
	p := n.Profile()
	return strings.TrimSpace(p.NetworkName) != ""
}

// shortHost 内核里的主机名尽量短、只留安全字符。
func shortHost(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return "desktop"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "desktop"
	}
	s := b.String()
	if len(s) > 24 {
		s = s[:24]
	}
	return s
}

func firstStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

var _ = runtime.GOOS
