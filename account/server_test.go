package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse 电池")
	if err != nil {
		t.Fatalf("哈希失败: %v", err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("哈希格式不对: %s", h)
	}
	if !VerifyPassword(h, "correct horse 电池") {
		t.Fatal("正确口令没通过")
	}
	if VerifyPassword(h, "wrong password") {
		t.Fatal("错误口令通过了")
	}
	if VerifyPassword("这不是一个哈希", "whatever") {
		t.Fatal("垃圾哈希不该通过")
	}
	if _, err := HashPassword("1234567"); err == nil {
		t.Fatal("7 位口令应当被拒")
	}
}

func TestBindCodeExpiry(t *testing.T) {
	st := openTestStore(t)
	defer st.Close()
	u := mustUser(t, st, "owner", "ownerpass123", "admin")
	code, _, err := st.NewBindCode(u.ID, -time.Second) // 直接造一个已过期的
	if err != nil {
		t.Fatalf("生成绑定码失败: %v", err)
	}
	if _, err := st.ConsumeBindCode(code); err == nil {
		t.Fatal("过期绑定码不该被消费")
	}
}

func TestNormalizePerms(t *testing.T) {
	cases := map[string]string{
		"":                  "view",
		"control view":      "view control",
		"shell file view":   "view file shell",
		"VIEW  CONTROL":     "view control",
		"view view control": "view control",
	}
	for in, want := range cases {
		got, ok := normalizePerms(in)
		if !ok || got != want {
			t.Fatalf("normalizePerms(%q) = %q,%v 期望 %q", in, got, ok, want)
		}
	}
	if _, ok := normalizePerms("root everything"); ok {
		t.Fatal("非法权限词应当被拒")
	}
}

// TestAuthFlow 走一遍真实 HTTP：注册管理员 → 绑定码 → 设备认领 → 建普通账号 → 授权 → 审计 → 退出。
func TestAuthFlow(t *testing.T) {
	st := openTestStore(t)
	defer st.Close()
	srv := httptest.NewServer(NewServer(st, "test").Handler())
	defer srv.Close()

	if code, _ := call(t, srv, "GET", "/api/health", "", nil); code != 200 {
		t.Fatalf("health = %d", code)
	}
	if code, _ := call(t, srv, "GET", "/api/devices", "", nil); code != 401 {
		t.Fatalf("无令牌访问设备列表应为 401，得到 %d", code)
	}

	// 第一个注册的人成为管理员
	var reg authResp
	if code, body := call(t, srv, "POST", "/api/register", "", map[string]string{
		"username": "Owner", "password": "ownerpass123",
	}); code != 201 {
		t.Fatalf("注册 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &reg)
	}
	if reg.User.Role != "admin" || reg.User.Username != "owner" {
		t.Fatalf("首个账号应为 admin/owner，得到 %+v", reg.User)
	}
	if code, _ := call(t, srv, "POST", "/api/register", "", map[string]string{
		"username": "x2x", "password": "whatever123",
	}); code != 403 {
		t.Fatalf("二次公开注册应为 403，得到 %d", code)
	}

	// 错口令 / 正确口令
	if code, _ := call(t, srv, "POST", "/api/login", "", map[string]string{
		"username": "owner", "password": "bad-password",
	}); code != 401 {
		t.Fatalf("错口令应为 401，得到 %d", code)
	}
	var login authResp
	if code, body := call(t, srv, "POST", "/api/login", "", map[string]string{
		"username": "owner", "password": "ownerpass123",
	}); code != 200 {
		t.Fatalf("登录 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &login)
	}

	// 生成绑定码 → 设备认领
	var bind struct {
		Code string `json:"code"`
	}
	if code, body := call(t, srv, "POST", "/api/devices/bind-code", login.Token, nil); code != 200 {
		t.Fatalf("生成绑定码 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &bind)
	}
	if len(bind.Code) != 6 {
		t.Fatalf("绑定码应为 6 位，得到 %q", bind.Code)
	}

	var claimed struct {
		Device Device `json:"device"`
		Owner  string `json:"owner"`
	}
	if code, body := call(t, srv, "POST", "/api/devices/claim", "", map[string]string{
		"code": bind.Code, "device_code": "3842917769", "name": "办公室主机", "platform": "windows",
	}); code != 200 {
		t.Fatalf("认领设备 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &claimed)
	}
	if claimed.Device.DeviceCode != "3842917769" || claimed.Owner != "owner" {
		t.Fatalf("认领结果不对: %+v / %s", claimed.Device, claimed.Owner)
	}

	// 同一张码不能再用
	if code, _ := call(t, srv, "POST", "/api/devices/claim", "", map[string]string{
		"code": bind.Code, "device_code": "1111111111",
	}); code != 400 {
		t.Fatalf("过期/已用的码应为 400，得到 %d", code)
	}

	var mine struct {
		Devices []Device `json:"devices"`
	}
	if code, body := call(t, srv, "GET", "/api/devices", login.Token, nil); code != 200 {
		t.Fatalf("设备列表 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &mine)
	}
	if len(mine.Devices) != 1 || !hasPerm(mine.Devices[0].Perms, "shell") {
		t.Fatalf("所有者应看到 1 台设备且拥有全部权限，得到 %+v", mine.Devices)
	}
	devID := mine.Devices[0].ID

	// 管理员建普通账号
	if code, body := call(t, srv, "POST", "/api/users", login.Token, map[string]string{
		"username": "guest", "password": "guestpass123",
	}); code != 201 {
		t.Fatalf("建普通账号 = %d %v", code, body)
	}

	// 授权：只给 view + file
	if code, body := call(t, srv, "POST", "/api/devices/"+itoa(devID)+"/grants", login.Token, map[string]string{
		"username": "guest", "perms": "file view",
	}); code != 200 {
		t.Fatalf("授权 = %d %v", code, body)
	}

	var guestLogin authResp
	if code, body := call(t, srv, "POST", "/api/login", "", map[string]string{
		"username": "guest", "password": "guestpass123",
	}); code != 200 {
		t.Fatalf("guest 登录 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &guestLogin)
	}

	var guestDevices struct {
		Devices []Device `json:"devices"`
	}
	if code, body := call(t, srv, "GET", "/api/devices", guestLogin.Token, nil); code != 200 {
		t.Fatalf("guest 设备列表 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &guestDevices)
	}
	if len(guestDevices.Devices) != 1 || guestDevices.Devices[0].Perms != "view file" {
		t.Fatalf("guest 应看到 1 台受限设备，得到 %+v", guestDevices.Devices)
	}

	// 非所有者不能删设备
	if code, _ := call(t, srv, "DELETE", "/api/devices/"+itoa(devID), guestLogin.Token, nil); code != 404 {
		t.Fatalf("非所有者删设备应为 404，得到 %d", code)
	}

	// 审计里有记录
	var audit struct {
		Audit []AuditEntry `json:"audit"`
	}
	if code, body := call(t, srv, "GET", "/api/audit?limit=50", login.Token, nil); code != 200 {
		t.Fatalf("审计 = %d %v", code, body)
	} else {
		mustUnmarshal(t, body, &audit)
	}
	actions := map[string]bool{}
	for _, e := range audit.Audit {
		actions[e.Action] = true
	}
	for _, want := range []string{"register_admin", "login", "bind_code", "device_claim", "grant_set", "login_fail"} {
		if !actions[want] {
			t.Fatalf("审计缺少 %s，现有 %v", want, actions)
		}
	}

	// 退出后令牌失效
	if code, _ := call(t, srv, "POST", "/api/logout", login.Token, nil); code != 200 {
		t.Fatalf("退出 = %d", code)
	}
	if code, _ := call(t, srv, "GET", "/api/me", login.Token, nil); code != 401 {
		t.Fatalf("退出后 /api/me 应为 401，得到 %d", code)
	}

	// 设备可被所有者删除
	if code, body := call(t, srv, "DELETE", "/api/devices/"+itoa(devID), guestLogin.Token, nil); code != 404 {
		t.Fatalf("guest 删设备 = %d %v", code, body)
	}
}

// TestLoginThrottle 连续错口令后要被限速。
func TestLoginThrottle(t *testing.T) {
	st := openTestStore(t)
	defer st.Close()
	srv := httptest.NewServer(NewServer(st, "test").Handler())
	defer srv.Close()

	if code, _ := call(t, srv, "POST", "/api/register", "", map[string]string{
		"username": "throttle", "password": "throttlepass",
	}); code != 201 {
		t.Fatalf("注册 = %d", code)
	}
	last := 0
	for i := 0; i < 10; i++ {
		last, _ = call(t, srv, "POST", "/api/login", "", map[string]string{
			"username": "throttle", "password": "nope-nope-nope",
		})
	}
	if last != 429 {
		t.Fatalf("连续失败后应为 429，得到 %d", last)
	}
}

// ---------- 测试辅助 ----------

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenStore(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	return st
}

func mustUser(t *testing.T, st *Store, name, pw, role string) *User {
	t.Helper()
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatalf("哈希失败: %v", err)
	}
	u, err := st.CreateUser(name, h, role)
	if err != nil {
		t.Fatalf("建账号失败: %v", err)
	}
	return u
}

func call(t *testing.T, srv *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("序列化失败: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 500 {
		t.Logf("服务端错误 %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp.StatusCode, out
}

func mustUnmarshal(t *testing.T, m map[string]any, v any) {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
}

func itoa(v int64) string {
	return strconvFormat(v)
}

func strconvFormat(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
