// Package core 是「雲远程」三个壳共用的逻辑：身份、配置、通道客户端、设备簿、诊断、更新。
//
// 壳（Windows 桌面 / 飞牛服务 / 以后的安卓）只负责界面与调用，不重复实现这些。
package core

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Version 当前版本，发版时改这里与 VERSION。
const Version = "5.3.0"

// Forward 一条端口转发：本机 listen → 对方内网 target。
type Forward struct {
	Listen  string `json:"listen"`
	Target  string `json:"target"`
	Enabled bool   `json:"enabled"`
	Label   string `json:"label,omitempty"`
}

// Config 桌面端与节点端的配置。
type Config struct {
	Hub        string    `json:"hub"`         // 会合服务器，如 http://192.168.0.21:8088
	Token      string    `json:"token"`       // 面板令牌
	DeviceName string    `json:"device_name"` // 本机显示名
	PeerCode   string    `json:"peer_code"`   // 要连的那台机器的识别码（留空=连本机，用于自测）
	UDPAddr    string    `json:"udp_addr"`    // 被控端 UDP 监听，默认 :43000
	ServeOn    bool      `json:"serve_on"`    // 是否允许别人连进来（被控）
	SocksOn    bool      `json:"socks_on"`    // 是否开 SOCKS5 代理
	SocksAddr  string    `json:"socks_addr"`  // 默认 127.0.0.1:1080
	Forwards   []Forward `json:"forwards"`
	Allow      []string  `json:"allow"`      // 允许访问的网段，空则默认私有网段
	AutoStart  bool      `json:"auto_start"` // 开机自启

	// 远控（本机被别人操作）
	RdOn      bool `json:"rd_on"`      // 允许对方看本机画面
	RdInput   bool `json:"rd_input"`   // 允许对方操作鼠标键盘
	RdWidth   int  `json:"rd_width"`   // 推流分辨率宽度
	RdFPS     int  `json:"rd_fps"`     // 目标帧率
	RdQuality int  `json:"rd_quality"` // JPEG 质量

	// 手机访问（同一局域网）
	LanOn      bool   `json:"lan_on"`      // 界面监听 0.0.0.0，手机能打开
	AccessCode string `json:"access_code"` // 手机访问码，进界面要带它

	// 文件与剪贴板（本机被对方操作时允许的范围）
	XferOn    bool     `json:"xfer_on"`              // 允许对方浏览/下载/上传文件
	ClipOn    bool     `json:"clip_on"`              // 允许对方读写本机剪贴板
	TermOn    bool     `json:"term_on"`              // 5.2：允许对方在本机开终端（命令行）
	XferRoots []string `json:"xfer_roots,omitempty"` // 允许访问的根目录，空则用默认（用户目录 + 各数据盘）

	// 连线码直连（不经过会合服务器，两边人工交换连码）
	LinkListen string `json:"link_listen,omitempty"` // 本机直连端口，默认 :43100
	LinkCode   string `json:"link_code,omitempty"`   // 上次填的对方连码，只为省得每次重填

	// 账号服务（3.1）：登录、设备簿、授权、会话都在这台机器上
	AccountURL   string `json:"account_url,omitempty"`   // 账号服务地址（内网），默认飞牛上的 :8090
	AccountURLWAN string `json:"account_url_wan,omitempty"` // 账号服务外网地址（子域名反代），内网连不上时自动改走这条
	AccountToken string `json:"account_token,omitempty"` // 登录换来的令牌（只存令牌，不存口令）
	AccountUser  string `json:"account_user,omitempty"`  // 登录的账号名
	AccountRole  string `json:"account_role,omitempty"`  // admin / user
	AccountExp   int64  `json:"account_exp,omitempty"`   // 令牌到期时间（Unix 秒）

	// 4.0：设备详情里给人看的「访问码」，按设备识别码记在本机（对端的六位访问码由用户自己填一次）
	PeerCodes map[string]string `json:"peer_codes,omitempty"`

	// 5.0：核心模块（EasyTier 组网）。本机入网后，远控/文件/代理优先走这张网。
	// 不带 omitempty：关掉之后必须留在文件里，否则下次启动又被默认值改回「开」。
	MeshOn  bool   `json:"mesh_on"`            // 本机是否以核心模块身份入网
	MeshVIP string `json:"mesh_vip,omitempty"` // 账号服务分配的虚拟 IP（缓存，便于界面显示）

	// 5.2：设备分组（识别码 → 组名）。分组用来做「多设备一屏预览」和「一次发一批机器」，
	// 只存在本机，不上传账号服务。
	Groups map[string]string `json:"groups,omitempty"`
}

// DialCode 主控端要连的识别码：填了「对方识别码」就按它连，没填就连自己（自测/单机待命）。
func (c Config) DialCode(own string) string {
	s := strings.TrimSpace(c.PeerCode)
	if s == "" {
		return own
	}
	// 允许用户按显示的样子输入（"548 268 218-3"），内部只用数字
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return own
	}
	return b.String()
}

// Default 出厂默认值：指向家里那台 NAS。
func Default() Config {
	return Config{
		Hub:       "http://192.168.0.21:8088",
		UDPAddr:   ":43000",
		ServeOn:   true,
		SocksOn:   false,
		SocksAddr: "127.0.0.1:1080",
		RdWidth:   1280,
		RdFPS:     12,
		RdQuality: 55,
		XferOn:    true,
		ClipOn:    true,
		TermOn:    true,
		LinkListen: ":43100",
		DeviceName: hostName(),
		AccountURL: "http://192.168.0.21:8090",
		// 5.0 默认入网：装上组网服务后建 TUN 不需要管理员，默认开着才是「装上就能用」。
		// 配置里已有 mesh_on 字段时以文件为准（关过的不会被改回来）。
		MeshOn: true,
		// 5.2：默认开机自启。被控机器重启后没人帮你点开图标，这条不开等于远控失效。
		AutoStart: true,
		Forwards: []Forward{
			{Listen: "127.0.0.1:15666", Target: "192.168.0.21:5666", Enabled: false, Label: "飞牛面板"},
		},
	}
}

// NewAccessCode 六位数字访问码，手机进界面时要带上，避免同网段谁都能点开。
func NewAccessCode() string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "123456"
	}
	n := int(b[0])<<16 | int(b[1])<<8 | int(b[2])
	return fmt.Sprintf("%06d", n%1000000)
}

func hostName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "我的电脑"
	}
	return h
}

// Dir 配置与数据目录：Windows 在 %LOCALAPPDATA%\YunRemote，Linux 在 ~/.config/yunremote。
func Dir() (string, error) {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return "", fmt.Errorf("拿不到 LOCALAPPDATA")
		}
		return filepath.Join(base, "YunRemote"), nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "yunremote"), nil
}

// ConfigPath 配置文件位置。
func ConfigPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

// Load 读配置；没有就写一份默认值。
func Load() (Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return Default(), err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		c := Default()
		_ = c.Save()
		return c, nil
	}
	c := Default()
	if err := json.Unmarshal(raw, &c); err != nil {
		return Default(), fmt.Errorf("配置文件解析失败: %w", err)
	}
	if c.Hub == "" {
		c.Hub = Default().Hub
	}
	if c.UDPAddr == "" {
		c.UDPAddr = ":43000"
	}
	if c.SocksAddr == "" {
		c.SocksAddr = "127.0.0.1:1080"
	}
	if c.DeviceName == "" {
		c.DeviceName = hostName()
	}
	if c.RdWidth <= 0 {
		c.RdWidth = 1280
	}
	if c.RdFPS <= 0 {
		c.RdFPS = 12
	}
	if c.RdQuality <= 0 {
		c.RdQuality = 55
	}
	if c.AccessCode == "" {
		c.AccessCode = NewAccessCode()
		_ = c.Save()
	}
	if c.LinkListen == "" {
		c.LinkListen = ":43100"
	}
	if c.AccountURL == "" {
		c.AccountURL = Default().AccountURL
	}
	return c, nil
}

// Save 落盘（0600，里面有令牌）。
func (c Config) Save() error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(raw, '\n'), 0o600)
}
