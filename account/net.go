package main

// net.go —— 组网凭据与准入（5.0 新增）
//
// 5.0 的架构把「组网」提为核心模块，凭据的权威副本放在飞牛端的账号服务里：
//   - 账号服务自己生成并持有这张网的网名/密钥；
//   - 任何一台设备要入网，先登录，再向这里要凭据，同时领到属于自己的虚拟 IP；
//   - 准入按设备簿判定：设备必须在某个账号名下，才发凭据。
//
// 这样「谁有资格入网、哪台设备挂哪个虚拟 IP」就统一由账号管理，而不是各端各存一份。

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"yunremote/core/profile"
)

// Net 组网凭据的权威副本。
type Net struct {
	mu   sync.Mutex
	dir  string
	cidr string
	prof profile.Profile
}

// NewNet 打开（必要时生成）这份凭据。
func NewNet(dir, exportCIDR string) *Net {
	p, ok := profile.Load(dir)
	if !ok {
		p = profile.Generate(exportCIDR)
		p.IPv4 = profile.MasterIP
		p.Role = "master"
		p.Source = "local"
		_ = profile.Save(dir, p)
	}
	p.Normalize(exportCIDR)
	// 主节点自己的地址固定 .1，避免旧文件里残留别的值
	p.IPv4 = profile.MasterIP
	return &Net{dir: dir, cidr: exportCIDR, prof: p}
}

// Profile 当前凭据副本。
func (n *Net) Profile() profile.Profile {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.prof
}

// VIP 给某台设备分配虚拟 IP。空识别码返回主节点地址。
func (n *Net) VIP(code string) string {
	if strings.TrimSpace(code) == "" {
		return profile.MasterIP
	}
	return profile.VIPFor(code)
}

// netPayload 发给客户端的凭据体（与 hub 的 /api/mesh/client 字段兼容）。
func (n *Net) netPayload(code, hostname string) map[string]any {
	p := n.Profile()
	return map[string]any{
		"network_name":   p.NetworkName,
		"network_secret": p.NetworkSecret,
		"ipv4":           n.VIP(code),
		"export_cidr":    p.ExportCIDR,
		"peers":          p.Peers,
		"toml":           p.TOML(hostname),
		"admit":          true,
	}
}

// GET /api/net/profile?code=xxx
// 已登录设备领取组网凭据（含本机虚拟 IP）。凭据里带密钥，所以必须走 auth。
func (s *Server) netProfile(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	writeJSON(w, http.StatusOK, n(s).netPayload(code, host))
}

// POST /api/net/enroll  {code,name,platform}
// 设备入网登记：设备必须在本人名下（或本人是管理员），然后发凭据 + 虚拟 IP。
func (s *Server) netEnroll(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var in struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		fail(w, http.StatusBadRequest, "缺少设备识别码")
		return
	}
	dev, err := s.st.DeviceByCode(code)
	if err != nil {
		fail(w, http.StatusForbidden, "这台设备还没绑定到账号，请先在设备页里绑定")
		return
	}
	if dev.OwnerID != u.ID && u.Role != "admin" {
		fail(w, http.StatusForbidden, "这台设备属于其他账号，不能加入你的网络")
		return
	}
	_ = s.st.TouchDevice(code)
	if in.Name != "" || in.Platform != "" {
		_, _ = s.st.BindDevice(dev.OwnerID, code, firstNonEmptyStr(in.Name, dev.Name), firstNonEmptyStr(in.Platform, dev.Platform), dev.Pubkey)
	}
	out := n(s).netPayload(code, dev.Name)
	out["ok"] = true
	out["device_id"] = dev.ID
	out["vip"] = n(s).VIP(code)
	out["owner"] = dev.OwnerID
	s.st.Audit(u.ID, "net_enroll", code, clientIP(r), in.Platform)
	writeJSON(w, http.StatusOK, out)
}

// GET /api/net/admit?code=xxx
// 准入判断：设备在设备簿里且属于本人（或管理员）才允许入网。
func (s *Server) netAdmit(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		fail(w, http.StatusBadRequest, "缺少设备识别码")
		return
	}
	dev, err := s.st.DeviceByCode(code)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "设备未绑定", "vip": ""})
		return
	}
	if dev.OwnerID != u.ID && u.Role != "admin" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "设备属于其他账号", "vip": ""})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vip": n(s).VIP(code), "device_id": dev.ID})
}

// GET /api/net/state
// 组网概览：网名、网段、已登记设备的虚拟 IP。不返回密钥。
func (s *Server) netState(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	p := n(s).Profile()
	devs, _ := s.st.ListDevicesForUser(u.ID)
	members := make([]map[string]any, 0, len(devs)+1)
	members = append(members, map[string]any{
		"name": "飞牛主节点", "vip": profile.MasterIP, "role": "master", "online": true,
	})
	for _, d := range devs {
		members = append(members, map[string]any{
			"name": firstNonEmptyStr(d.Name, d.DeviceCode), "vip": n(s).VIP(d.DeviceCode),
			"role": "member", "platform": d.Platform, "code": d.DeviceCode,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"network_name": p.NetworkName,
		"export_cidr":  p.ExportCIDR,
		"virtual_cidr": profile.VirtualCIDR,
		"peers":        len(p.Peers),
		"members":      members,
		"created_at":   p.CreatedAt.Format("2006-01-02 15:04"),
	})
}

func n(s *Server) *Net {
	if s.net == nil {
		s.net = NewNet(".", "192.168.0.0/24")
	}
	return s.net
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
