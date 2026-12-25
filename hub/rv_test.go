package main

import (
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Post- 会合登记与查询：IP 取 HTTP 来源地址，端口取请求体。
func TestRVAnnounceAndFind(t *testing.T) {
	sharedRV = newRendezvous()
	sharedRelay = newRelayRegistry()
	srv, done := newTestAPI(t, "tok")
	defer done()

	code := 0
	code = doJSON(t, "POST", srv.URL+"/api/rv/announce", "", map[string]any{"code": "ABC", "port": 43000}, nil)
	if code != 401 {
		t.Fatalf("没带令牌应 401，实际 %d", code)
	}

	var ann struct {
		Code string `json:"code"`
		IP   string `json:"ip"`
		Port int    `json:"port"`
	}
	code = doJSON(t, "POST", srv.URL+"/api/rv/announce", "tok", map[string]any{"code": "ABC", "port": 43000}, &ann)
	if code != 200 {
		t.Fatalf("登记应 200，实际 %d", code)
	}
	if ann.Code != "ABC" || ann.Port != 43000 {
		t.Fatalf("登记回显不对: %+v", ann)
	}
	if ann.IP != "127.0.0.1" {
		t.Fatalf("来源 IP 应是 127.0.0.1，实际 %s", ann.IP)
	}

	var found struct {
		Code string `json:"code"`
		IP   string `json:"ip"`
		Port int    `json:"port"`
		Age  int    `json:"age_seconds"`
	}
	if code = doJSON(t, "GET", srv.URL+"/api/rv/find?code=ABC", "tok", nil, &found); code != 200 {
		t.Fatalf("查在线设备应 200，实际 %d", code)
	}
	if found.Port != 43000 || found.IP != "127.0.0.1" {
		t.Fatalf("查到的地址不对: %+v", found)
	}

	if code = doJSON(t, "GET", srv.URL+"/api/rv/find?code=NOPE", "tok", nil, nil); code != 404 {
		t.Fatalf("查不存在的码应 404，实际 %d", code)
	}
	if code = doJSON(t, "POST", srv.URL+"/api/rv/announce", "tok", map[string]any{"code": "X", "port": 0}, nil); code != 400 {
		t.Fatalf("端口非法应 400，实际 %d", code)
	}
}

// relayConn 用裸 TCP 拼一个 /relay 请求，返回 200 之后的裸管道。
func relayConn(t *testing.T, addr, session, role string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("连中继失败: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	req := "GET /relay?session=" + session + "&role=" + role + " HTTP/1.1\r\nHost: test\r\nX-Token: tok\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("发中继请求失败: %v", err)
	}
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	for !strings.HasSuffix(string(buf), "\r\n\r\n") {
		if _, err := conn.Read(one); err != nil {
			t.Fatalf("读中继响应头失败: %v", err)
		}
		buf = append(buf, one[0])
		if len(buf) > 512 {
			t.Fatalf("中继响应头太长: %q", buf)
		}
	}
	if !strings.Contains(string(buf), "200") {
		t.Fatalf("中继没给 200: %q", buf)
	}
	return conn
}

// TestRelayPair 两端同一个会话号，一端 listen 一端 connect，服务器把管子接起来。
func TestRelayPair(t *testing.T) {
	sharedRV = newRendezvous()
	sharedRelay = newRelayRegistry()
	srv, done := newTestAPI(t, "tok")
	defer done()
	addr := strings.TrimPrefix(srv.URL, "http://")
	sess := "0102030405060708"

	listenConn := relayConn(t, addr, sess, "listen")
	defer listenConn.Close()
	time.Sleep(200 * time.Millisecond) // 让 listen 先就位
	connectConn := relayConn(t, addr, sess, "connect")
	defer connectConn.Close()

	if _, err := connectConn.Write([]byte("ping-from-connect")); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	got := make([]byte, len("ping-from-connect"))
	if _, err := listenConn.Read(got); err != nil {
		t.Fatalf("listen 侧收不到数据: %v", err)
	}
	if string(got) != "ping-from-connect" {
		t.Fatalf("数据不一致: %q", got)
	}

	if _, err := listenConn.Write([]byte("pong-from-listen")); err != nil {
		t.Fatalf("回写失败: %v", err)
	}
	back := make([]byte, len("pong-from-listen"))
	if _, err := connectConn.Read(back); err != nil {
		t.Fatalf("connect 侧收不到回包: %v", err)
	}
	if string(back) != "pong-from-listen" {
		t.Fatalf("回包不一致: %q", back)
	}
}

func TestRelayRejectsBadRequest(t *testing.T) {
	sharedRV = newRendezvous()
	sharedRelay = newRelayRegistry()
	srv, done := newTestAPI(t, "tok")
	defer done()
	if code := doJSON(t, "GET", srv.URL+"/relay?session=zz&role=listen", "tok", nil, nil); code != 400 {
		t.Fatalf("会话号非法应 400，实际 %d", code)
	}
	if code := doJSON(t, "GET", srv.URL+"/relay?session=0102030405060708&role=xxx", "tok", nil, nil); code != 400 {
		t.Fatalf("role 非法应 400，实际 %d", code)
	}
}

var _ = httptest.NewServer
