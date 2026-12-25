package channel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Announce 向会合服务器登记「我在这台机器的这个 UDP 端口上等人来打洞」。
//
// 注意：登记的是公网映射端口。服务器只记录 UDP 端口，IP 取 HTTP 请求的来源地址，
// 这样客户端不用自己知道公网 IP（省掉一个 STUN 依赖），代价是要求 NAT 映射与目标无关。
func Announce(hub, token, code string, udpPort int, timeout time.Duration) (string, error) {
	body, _ := json.Marshal(map[string]any{"code": code, "port": udpPort})
	req, err := http.NewRequest(http.MethodPost, trimSlash(hub)+"/api/rv/announce", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	cl := &http.Client{Timeout: orDefault(timeout, 8*time.Second)}
	resp, err := cl.Do(req)
	if err != nil {
		return "", fmt.Errorf("登记到会合服务器失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("会合服务器返回 %d", resp.StatusCode)
	}
	var out struct {
		IP string `json:"ip"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.IP, nil
}

// Endpoint 对方的公网地址。
type Endpoint struct {
	Code string `json:"code"`
	IP   string `json:"ip"`
	Port int    `json:"port"`
	Age  int    `json:"age_seconds"`
}

// Find 查对方登记的地址。
func Find(hub, token, code string, timeout time.Duration) (Endpoint, error) {
	cl := &http.Client{Timeout: orDefault(timeout, 8*time.Second)}
	req, err := http.NewRequest(http.MethodGet, trimSlash(hub)+"/api/rv/find?code="+code, nil)
	if err != nil {
		return Endpoint{}, err
	}
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	resp, err := cl.Do(req)
	if err != nil {
		return Endpoint{}, fmt.Errorf("查询对方地址失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Endpoint{}, fmt.Errorf("对方还没上线（或已超过登记有效期），先让对方运行 serve")
	}
	if resp.StatusCode != http.StatusOK {
		return Endpoint{}, fmt.Errorf("会合服务器返回 %d", resp.StatusCode)
	}
	var ep Endpoint
	if err := json.NewDecoder(resp.Body).Decode(&ep); err != nil {
		return Endpoint{}, fmt.Errorf("解析对方地址失败: %w", err)
	}
	if ep.IP == "" || ep.Port == 0 {
		return Endpoint{}, fmt.Errorf("会合服务器返回的地址不完整")
	}
	return ep, nil
}

// ResolveUDP 把 Endpoint 变成 net.UDPAddr。
func (e Endpoint) ResolveUDP() (*net.UDPAddr, error) {
	return net.ResolveUDPAddr("udp", net.JoinHostPort(e.IP, fmt.Sprint(e.Port)))
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}
