package main

// mesh.go —— 桌面端的外网通道视图（1.0.0 新增）
//
// 桌面端本身不需要创建虚拟网卡，也就不需要管理员权限：
// 组网内核跑在 NAS（服务端）上，它把家里局域网段宣告出去；
// 手机装 EasyTier 客户端加入同一张网，就能直接连到本机 8899。
//
// 本文件负责：从 NAS 面板拉取这份「入网凭据」，并告诉界面手机该连哪个地址。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"yunremote/app/internal/core"
)

// meshView 给界面看的全部信息。
type meshView struct {
	OK            bool     `json:"ok"`
	Error         string   `json:"error,omitempty"`
	Hub           string   `json:"hub"`
	NetworkName   string   `json:"network_name"`
	NetworkSecret string   `json:"network_secret"`
	IPv4          string   `json:"ipv4"`
	ExportCIDR    string   `json:"export_cidr"`
	Peers         []string `json:"peers"`
	TOML          string   `json:"toml"`
	Hint          string   `json:"hint"`
	LanIP         string   `json:"lan_ip"`
	Port          int      `json:"port"`
	Target        string   `json:"target"`
	Reachable     bool     `json:"reachable"`
	Running       bool     `json:"running"`
	PanelOnline   bool     `json:"panel_online"`
	Local         map[string]any `json:"local,omitempty"`
}

// hubMeshClient 是 NAS 面板 /api/mesh/client 的响应。
type hubMeshClient struct {
	NetworkName   string   `json:"network_name"`
	NetworkSecret string   `json:"network_secret"`
	IPv4          string   `json:"ipv4"`
	ExportCIDR    string   `json:"export_cidr"`
	Peers         []string `json:"peers"`
	TOML          string   `json:"toml"`
	Hint          string   `json:"hint"`
}

// meshInfo 拉取组网凭据。失败不报错，返回带 Error 的空视图，界面照常可用。
func (a *App) meshInfo(ctx context.Context) meshView {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()

	v := meshView{
		Hub:   cfg.Hub,
		LanIP: localLANIP(),
		Port:  8899,
	}
	if v.LanIP != "" {
		v.Target = fmt.Sprintf("http://%s:%d", v.LanIP, v.Port)
	}

	// 5.0：本机已经是核心模块的一员时，凭据直接用本地这份（由账号服务下发），
	// 不再依赖 NAS 面板，也不再要求 NAS 与桌面端版本一致。
	if a.net != nil {
		st := a.net.State()
		v.Local = map[string]any{
			"running":    st.Running,
			"vip":        st.IPv4,
			"mode":       st.Mode,
			"core_ready": st.CoreReady,
			"last_error": st.LastError,
			"net_ready":  st.NetReady,
			"uptime":     st.Uptime,
		}
		if p := a.net.Profile(); strings.TrimSpace(p.NetworkName) != "" {
			v.OK = true
			v.NetworkName = p.NetworkName
			v.NetworkSecret = p.NetworkSecret
			v.IPv4 = p.IPv4
			v.ExportCIDR = p.ExportCIDR
			v.Peers = p.Peers
			v.TOML = p.TOML("我的设备")
			v.Hint = "本机已是核心模块的一员；远控与文件优先走这张网。"
			v.Running = st.Running
			v.PanelOnline = true
			if probeLocal(8899) {
				v.Reachable = true
			}
			return v
		}
	}

	base := strings.TrimRight(cfg.Hub, "/")
	if base == "" {
		v.Error = "还没设置会合服务器（NAS）地址"
		return v
	}

	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/mesh/client", nil)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	if cfg.Token != "" {
		req.Header.Set("X-Token", cfg.Token)
	}
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		v.Error = "连不上 NAS 面板：" + err.Error()
		return v
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		v.Error = fmt.Sprintf("NAS 面板返回 %d：%s", resp.StatusCode, snippet(body))
		return v
	}
	var hm hubMeshClient
	if err := json.Unmarshal(body, &hm); err != nil {
		v.Error = "NAS 返回的组网信息解析失败：" + err.Error()
		return v
	}
	v.PanelOnline = true
	v.OK = true
	v.NetworkName = hm.NetworkName
	v.NetworkSecret = hm.NetworkSecret
	v.IPv4 = hm.IPv4
	v.ExportCIDR = hm.ExportCIDR
	v.Peers = hm.Peers
	v.TOML = hm.TOML
	v.Hint = hm.Hint
	v.Running = strings.TrimSpace(hm.NetworkName) != ""

	// 顺带探一下本机面板是否在听（就是手机会连的那个口）
	if p := probeLocal(8899); p {
		v.Reachable = true
	}
	return v
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

// localLANIP 取本机在局域网里的 IPv4（优先 192.168/10./172.16-31）。
func localLANIP() string {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	best := ""
	for _, addr := range ifaces {
		ipnet, ok := addr.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil {
			continue
		}
		s := ip.String()
		switch {
		case strings.HasPrefix(s, "192.168."):
			return s
		case strings.HasPrefix(s, "10."):
			if best == "" {
				best = s
			}
		case strings.HasPrefix(s, "172."):
			if best == "" {
				best = s
			}
		}
	}
	return best
}

func probeLocal(port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 600*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// meshSummary 给 /api/state 用的精简信息（不包含密钥，避免任何日志泄露）。
func (a *App) meshSummary() map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v := a.meshInfo(ctx)
	out := map[string]any{
		"ok":         v.OK,
		"target":     v.Target,
		"lan_ip":     v.LanIP,
		"panel":      v.Hub,
		"error":      v.Error,
		"export":     v.ExportCIDR,
		"peers":      len(v.Peers),
		"reachable":  v.Reachable,
		"panel_on":   v.PanelOnline,
	}
	if v.OK {
		out["network"] = v.NetworkName
	}
	// 5.0：核心模块状态（组网是否在跑、本机虚拟 IP）
	if a.net != nil {
		st := a.net.State()
		out["core"] = map[string]any{
			"running":    st.Running,
			"vip":        st.IPv4,
			"mode":       st.Mode,
			"core_ready": st.CoreReady,
			"last_error": st.LastError,
			"net_ready":  st.NetReady,
		}
	}
	return out
}

var _ = core.Version
