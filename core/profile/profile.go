// Package profile 是「雲远程」核心模块的凭据层：
// 一张虚拟网的网名、密钥、公共节点、本机虚拟 IP 与要宣告的局域网段。
//
// 5.0 起这份凭据是「核心模块」的唯一配置来源，三端共用同一个结构：
//   - 飞牛端（主节点）自己生成并持有，是网络的权威副本；
//   - Windows 端 / Android 端登录后向账号服务领取，缓存到本机 data 目录。
//
// 它不再散落在各端各自的 mesh.json 里，也不再和各端的业务配置混在一起。
package profile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultPeers 社区公共节点池：任意一个可用即可，多个并存由内核自动选优。
var DefaultPeers = []string{
	"tcp://183.230.36.171:11010",
	"tcp://net.vpspersonxu.xyz:11010",
	"tcp://easytier.weiai.org.cn:11010",
	"tcp://et1.fuis.top:11010",
}

// 网格内部约定的虚拟网段与主节点地址。
const (
	VirtualCIDR = "10.144.144.0/24"
	MasterIP    = "10.144.144.1"
)

// Profile 一张网的完整凭据。
type Profile struct {
	Enabled       bool      `json:"enabled"`
	NetworkName   string    `json:"network_name"`
	NetworkSecret string    `json:"network_secret"`
	IPv4          string    `json:"ipv4"`        // 本机虚拟 IP
	ExportCIDR    string    `json:"export_cidr"` // 宣告给别人的局域网段，空=不宣告
	Peers         []string  `json:"peers"`
	CorePath      string    `json:"core_path,omitempty"`
	Role          string    `json:"role,omitempty"`        // master / member
	DeviceCode    string    `json:"device_code,omitempty"` // 领取它的设备识别码
	Source        string    `json:"source,omitempty"`      // local / account
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Normalize 补齐空字段，让外部写入的半份凭据也能用。
func (p *Profile) Normalize(exportCIDR string) {
	if p.IPv4 == "" {
		p.IPv4 = MasterIP
	}
	if len(p.Peers) == 0 {
		p.Peers = DefaultPeers
	}
	if p.ExportCIDR == "" {
		p.ExportCIDR = exportCIDR
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	p.UpdatedAt = time.Now()
}

// Path 凭据文件位置：<dataDir>/mesh.json（沿用 4.x 文件名，升级不丢网）。
func Path(dataDir string) string { return filepath.Join(dataDir, "mesh.json") }

// Load 读凭据。文件不存在时返回 false 与空值，由调用方决定生成还是去账号服务领。
func Load(dataDir string) (Profile, bool) {
	raw, err := os.ReadFile(Path(dataDir))
	if err != nil {
		return Profile{}, false
	}
	var p Profile
	if json.Unmarshal(raw, &p) != nil || p.NetworkName == "" {
		return Profile{}, false
	}
	return p, true
}

// Save 落盘（0600，里面有密钥）。
func Save(dataDir string, p Profile) error {
	p.UpdatedAt = time.Now()
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(Path(dataDir), raw, 0o600)
}

// Generate 首次运行生成一套只属于这个用户的凭据（主节点用）。
func Generate(exportCIDR string) Profile {
	p := Profile{
		Enabled:       true,
		NetworkName:   "yunremote-" + randHex(4),
		NetworkSecret: randHex(16),
		IPv4:          MasterIP,
		ExportCIDR:    exportCIDR,
		Peers:         DefaultPeers,
		Role:          "master",
		Source:        "local",
		CreatedAt:     time.Now(),
	}
	p.Normalize(exportCIDR)
	return p
}

// Rotate 换一套凭据（怀疑泄露时用）。已入网的其他端会掉线，需要重新领取。
func (p Profile) Rotate(exportCIDR string) Profile {
	p.NetworkName = "yunremote-" + randHex(4)
	p.NetworkSecret = randHex(16)
	p.Normalize(exportCIDR)
	return p
}

// VIPFor 按设备识别码分配虚拟 IP：固定 .1 留给飞牛主节点，其余落在 .2~.254。
// 同一识别码永远得到同一个地址，各端不用互相协商。
func VIPFor(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	var sum uint32 = 7
	for _, r := range code {
		sum = sum*131 + uint32(r)
	}
	return fmt.Sprintf("10.144.144.%d", 2+sum%253)
}

// TOML 给别的 EasyTier 客户端导入用的原生配置（排障、临时加一台设备时用）。
func (p Profile) TOML(hostname string) string {
	if hostname == "" {
		hostname = "yunremote-client"
	}
	var b strings.Builder
	b.WriteString("# 雲远程 · 组网凭据\n")
	b.WriteString("# 用法：导入 EasyTier 客户端，或在本软件的「组网」页里直接使用。\n")
	b.WriteString("# 加入后可直接用局域网地址访问家里电脑。\n\n")
	b.WriteString(fmt.Sprintf("instance_name = %q\n", "yunremote-"+randHex(3)))
	b.WriteString(fmt.Sprintf("hostname = %q\n\n", hostname))
	b.WriteString("[network_identity]\n")
	b.WriteString(fmt.Sprintf("network_name = %q\n", p.NetworkName))
	b.WriteString(fmt.Sprintf("network_secret = %q\n\n", p.NetworkSecret))
	for _, peer := range p.Peers {
		b.WriteString("[[peer]]\n")
		b.WriteString(fmt.Sprintf("uri = %q\n\n", peer))
	}
	b.WriteString("[flags]\n")
	b.WriteString("default_protocol = \"tcp\"\n")
	b.WriteString("enable_encryption = true\n")
	b.WriteString("mtu = 1380\n")
	return b.String()
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
