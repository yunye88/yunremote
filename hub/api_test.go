package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testIDPubkey = "TESTSERVERPUBKEY0000000000000000000000000000="

func newTestAPI(t *testing.T, token string) (*httptest.Server, func()) {
	t.Helper()
	dir := t.TempDir()
	cfg = Config{Listen: ":0", DataDir: dir, LANCIDR: "192.168.0.0/24", WGEndpoint: "vps.example.com:51820", IDServer: "vps.example.com:21116", Relay: "vps.example.com:21117", Token: token}
	store = NewStore(dir)
	keys, err := newWGKeys()
	if err != nil {
		t.Fatalf("生成服务端 WG 密钥失败: %v", err)
	}
	wg = keys
	cfg.PublicKey = testIDPubkey
	srv := httptest.NewServer(newMux())
	return srv, srv.Close
}

func doJSON(t *testing.T, method, url, token string, body any, out any) int {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = strings.NewReader(string(raw))
	}
	req, _ := http.NewRequest(method, url, rdr)
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s 请求失败: %v", method, url, err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestConfigSetPublicKey(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()

	if code := doJSON(t, "POST", srv.URL+"/api/config", "", map[string]any{
		"id_server": "1.2.3.4:21116", "relay": "1.2.3.4:21117", "public_key": "FROMPANEL=", "wg_endpoint": "1.2.3.4:51820",
	}, nil); code != http.StatusOK {
		t.Fatalf("保存配置失败: %d", code)
	}

	var safe Config
	doJSON(t, "GET", srv.URL+"/api/config", "", nil, &safe)
	if safe.PublicKey != "FROMPANEL=" || safe.IDServer != "1.2.3.4:21116" {
		t.Fatalf("配置未生效: %+v", safe)
	}

	var pc PairCode
	doJSON(t, "POST", srv.URL+"/api/pair", "", nil, &pc)
	out := map[string]any{}
	if code := doJSON(t, "POST", srv.URL+"/api/pair/verify", "", map[string]any{"code": pc.Code}, &out); code != http.StatusOK {
		t.Fatalf("填了公钥后配对应成功，实际 %d", code)
	}
	if out["public_key"] != "FROMPANEL=" {
		t.Fatalf("配对返回公钥不对: %+v", out)
	}
}

func TestPairRejectsWithoutServerKey(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()
	cfg.PublicKey = ""
	var pc PairCode
	doJSON(t, "POST", srv.URL+"/api/pair", "", nil, &pc)
	if code := doJSON(t, "POST", srv.URL+"/api/pair/verify", "", map[string]any{"code": pc.Code}, nil); code != http.StatusServiceUnavailable {
		t.Fatalf("缺 hbbs 公钥应 503，实际 %d", code)
	}
}

func TestStatusAndAuth(t *testing.T) {
	srv, stop := newTestAPI(t, "secret")
	defer stop()

	if code := doJSON(t, "GET", srv.URL+"/api/status", "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("无 token 应 401，实际 %d", code)
	}
	var st Status
	if code := doJSON(t, "GET", srv.URL+"/api/status", "secret", nil, &st); code != http.StatusOK {
		t.Fatalf("带 token 应 200，实际 %d", code)
	}
	if st.Version == "" || st.IDServer == "" {
		t.Fatalf("状态字段缺失: %+v", st)
	}

	var safe Config
	doJSON(t, "GET", srv.URL+"/api/config", "secret", nil, &safe)
	if safe.Token != "" {
		t.Fatal("配置接口不应回传 token")
	}
	if safe.LANCIDR == "" {
		t.Fatal("配置接口缺少 LANCIDR")
	}
}

func TestPairFlow(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()

	var pc PairCode
	if code := doJSON(t, "POST", srv.URL+"/api/pair", "", nil, &pc); code != http.StatusOK || pc.Code == "" {
		t.Fatalf("生成配对码失败: code=%d pc=%+v", code, pc)
	}

	out := map[string]any{}
	code := doJSON(t, "POST", srv.URL+"/api/pair/verify", "", map[string]any{
		"code":   pc.Code,
		"device": map[string]any{"id": "7001", "name": "小米手机", "platform": "Android"},
	}, &out)
	if code != http.StatusOK {
		t.Fatalf("首配对应成功，实际 %d", code)
	}
	if out["id_server"] != cfg.IDServer || out["public_key"] != testIDPubkey {
		t.Fatalf("配对返回参数不对: %+v", out)
	}

	if code := doJSON(t, "POST", srv.URL+"/api/pair/verify", "", map[string]any{"code": pc.Code}, nil); code != http.StatusForbidden {
		t.Fatalf("配对码复用应 403，实际 %d", code)
	}

	var devices []Device
	doJSON(t, "GET", srv.URL+"/api/devices", "", nil, &devices)
	if len(devices) != 1 || devices[0].ID != "7001" {
		t.Fatalf("配对后设备应落库: %+v", devices)
	}
}

func TestDeviceCRUD(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()

	var d Device
	if code := doJSON(t, "POST", srv.URL+"/api/devices", "", map[string]any{"id": "9001", "name": "办公室", "platform": "Windows"}, &d); code != http.StatusOK {
		t.Fatalf("新增设备失败: %d", code)
	}
	if code := doJSON(t, "POST", srv.URL+"/api/devices", "", map[string]any{"name": "缺ID"}, nil); code != http.StatusBadRequest {
		t.Fatalf("缺少 ID 应 400，实际 %d", code)
	}
	if code := doJSON(t, "DELETE", srv.URL+"/api/devices/9001", "", nil, nil); code != http.StatusOK {
		t.Fatalf("删除设备失败: %d", code)
	}
	if code := doJSON(t, "DELETE", srv.URL+"/api/devices/9001", "", nil, nil); code != http.StatusNotFound {
		t.Fatalf("重复删除应 404，实际 %d", code)
	}
}

func TestWireGuardEndpoints(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()

	var client struct {
		Config       string `json:"config"`
		ClientPubkey string `json:"client_pubkey"`
	}
	if code := doJSON(t, "GET", srv.URL+"/api/wg/client", "", nil, &client); code != http.StatusOK {
		t.Fatalf("取客户端配置失败: %d", code)
	}
	for _, want := range []string{"[Interface]", "Address = 10.66.0.2/24", "Endpoint = vps.example.com:51820", "PublicKey = " + wg.Public, "AllowedIPs = 192.168.0.0/24"} {
		if !strings.Contains(client.Config, want) {
			t.Fatalf("客户端配置缺少 %q:\n%s", want, client.Config)
		}
	}
	if client.ClientPubkey == "" || client.ClientPubkey == wg.Public {
		t.Fatal("客户端公钥应每次新生成且不等于服务端公钥")
	}

	var server struct {
		Config string `json:"config"`
	}
	if code := doJSON(t, "GET", srv.URL+"/api/wg/server", "", nil, &server); code != http.StatusOK {
		t.Fatalf("取服务端配置失败: %d", code)
	}
	if !strings.Contains(server.Config, "PrivateKey = "+wg.Private) {
		t.Fatal("服务端配置未包含私钥")
	}
}

func TestWebConsole(t *testing.T) {
	srv, stop := newTestAPI(t, "")
	defer stop()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("控制台请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("控制台应 200，实际 %d", resp.StatusCode)
	}
	for _, want := range []string{"雲远程", "/api/pair"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("页面缺少 %q", want)
		}
	}
	if resp, _ := http.Get(srv.URL + "/nope"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知路径应 404，实际 %d", resp.StatusCode)
	}
}
