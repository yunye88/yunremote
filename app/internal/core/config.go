// Package core 是「雲远程」三个壳共用的逻辑：身份、配置、通道客户端、设备簿、诊断、更新。
//
// 壳（Windows 桌面 / 飞牛服务 / 以后的安卓）只负责界面与调用，不重复实现这些。
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"runtime"
)

// Version 当前版本，发版时改这里与 VERSION。
const Version = "0.5.0"

// Forward 一条端口转发：本机 listen → 对方内网 target。
type Forward struct {
	Listen  string `json:"listen"`
	Target  string `json:"target"`
	Enabled bool   `json:"enabled"`
	Label   string `json:"label,omitempty"`
}

// Config 桌面端与节点端的配置。
type Config struct {
	Hub        string    `json:"hub"`          // 会合服务器，如 http://192.168.0.21:8088
	Token      string    `json:"token"`        // 面板令牌
	DeviceName string    `json:"device_name"`  // 本机显示名
	PeerCode   string    `json:"peer_code"`    // 要连的那台机器的识别码（留空=连本机，用于自测）
	UDPAddr    string    `json:"udp_addr"`     // 被控端 UDP 监听，默认 :43000
	ServeOn    bool      `json:"serve_on"`     // 是否允许别人连进来（被控）
	SocksOn    bool      `json:"socks_on"`     // 是否开 SOCKS5 代理
	SocksAddr  string    `json:"socks_addr"`   // 默认 127.0.0.1:1080
	Forwards   []Forward `json:"forwards"`
	Allow      []string  `json:"allow"`       // 允许访问的网段，空则默认私有网段
	AutoStart  bool      `json:"auto_start"`  // 开机自启
	RemotePath string    `json:"remote_path,omitempty"`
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
		Hub:        "http://192.168.0.21:8088",
		UDPAddr:    ":43000",
		ServeOn:    true,
		SocksOn:    false,
		SocksAddr:  "127.0.0.1:1080",
		DeviceName: hostName(),
		Forwards: []Forward{
			{Listen: "127.0.0.1:15666", Target: "192.168.0.21:5666", Enabled: false, Label: "飞牛面板"},
		},
	}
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
