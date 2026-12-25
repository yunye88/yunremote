package main

// 会合（rendezvous）与中继（relay）——M2 通道的服务端部分。
//
// 会合：设备把「我在这个 UDP 端口」登记上来，服务器连同 HTTP 来源 IP 一起记 60 秒；
// 另一台设备用识别码查到这条记录，就往那个地址打洞。
// 中继：两个客户端各自连一条 TCP 到 /relay?session=&role=，服务器把两条接起来当管子用，
// 打洞失败（对称 NAT、企业防火墙）时靠它兜底。

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

const rvTTL = 60 * time.Second

type rvEntry struct {
	Code    string    `json:"code"`
	IP      string    `json:"ip"`
	Port    int       `json:"port"`
	Updated time.Time `json:"updated"`
}

type rendezvous struct {
	mu      sync.Mutex
	entries map[string]rvEntry
	ttl     time.Duration
}

func newRendezvous() *rendezvous {
	return &rendezvous{entries: map[string]rvEntry{}, ttl: rvTTL}
}

func (rv *rendezvous) announce(code, ip string, port int) rvEntry {
	rv.mu.Lock()
	defer rv.mu.Unlock()
	e := rvEntry{Code: code, IP: ip, Port: port, Updated: time.Now()}
	rv.entries[code] = e
	return e
}

// find 返回登记记录并顺手清掉过期的，避免长期占内存。
func (rv *rendezvous) find(code string) (rvEntry, bool) {
	rv.mu.Lock()
	defer rv.mu.Unlock()
	e, ok := rv.entries[code]
	if !ok {
		return rvEntry{}, false
	}
	if time.Since(e.Updated) > rv.ttl {
		delete(rv.entries, code)
		return rvEntry{}, false
	}
	return e, true
}

// relaySlot 一个会话的两个等待端。两边都到齐就把它们接起来。
type relaySlot struct {
	listen  net.Conn
	connect net.Conn
}

type relayRegistry struct {
	mu    sync.Mutex
	slots map[string]*relaySlot
}

func newRelayRegistry() *relayRegistry {
	return &relayRegistry{slots: map[string]*relaySlot{}}
}

// pair 登记一条中继连接；如果配对成功返回要接起来的另一条连接。
//
// 关键：槽里躺着的那条连接可能早就断了（对端进程被关掉/重启，TCP 已是 EOF），
// 直接拿它跟新来的人配对，双方握手会一直挂着直到超时，界面上就是「连接中…」不动。
// 所以配对前先做一次毫秒级探活，死的直接丢掉继续等。
func (rr *relayRegistry) pair(session, role string, conn net.Conn) net.Conn {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	slot := rr.slots[session]
	if slot == nil {
		slot = &relaySlot{}
		rr.slots[session] = slot
	}
	var other net.Conn
	if role == "listen" {
		if slot.connect != nil {
			other = slot.connect
		}
		if slot.listen != nil && slot.listen != conn {
			_ = slot.listen.Close() // 上一轮残留
		}
		slot.listen = conn
	} else {
		if slot.listen != nil {
			other = slot.listen
		}
		if slot.connect != nil && slot.connect != conn {
			_ = slot.connect.Close()
		}
		slot.connect = conn
	}
	if other != nil {
		if !connAlive(other) {
			// 对面那条已经死了：清掉它，自己留在槽里等下一个真人
			if role == "listen" {
				slot.connect = nil
			} else {
				slot.listen = nil
			}
			if slot.listen == nil && slot.connect == nil {
				delete(rr.slots, session)
			}
			return nil
		}
		delete(rr.slots, session)
	}
	return other
}

// connAlive 用「短到不会误伤数据的读超时」判断一条 TCP 是否还活着。
// 握手前两端都不会发数据，所以这条探测不会吃掉有效字节；活着的连接读超时，死的立刻 EOF。
func connAlive(c net.Conn) bool {
	if c == nil {
		return false
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Millisecond))
	var b [1]byte
	n, err := c.Read(b[:])
	_ = c.SetReadDeadline(time.Time{})
	if n > 0 {
		return true // 居然有数据在等，按活着处理
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return true
	}
	return false
}

// pipe 双向搬运，任意一侧断开就两边都关。
func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

// registerRV 把会合与中继接口挂到面板 mux 上。
func registerRV(mux *http.ServeMux, rv *rendezvous, rr *relayRegistry) {
	mux.HandleFunc("POST /api/rv/announce", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
			Port int    `json:"port"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Code == "" || in.Port <= 0 || in.Port > 65535 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 code 或 port 不合法"})
			return
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "拿不到来源地址"})
			return
		}
		e := rv.announce(in.Code, ip, in.Port)
		writeJSON(w, http.StatusOK, map[string]any{
			"code": e.Code, "ip": e.IP, "port": e.Port,
			"ttl_seconds": int(rv.ttl.Seconds()),
		})
	}))

	mux.HandleFunc("GET /api/rv/find", guard(func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		if code == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 code"})
			return
		}
		e, ok := rv.find(code)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "对方不在线或登记已过期"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"code": e.Code, "ip": e.IP, "port": e.Port,
			"age_seconds": int(time.Since(e.Updated).Seconds()),
		})
	}))

	mux.HandleFunc("GET /relay", guard(serveRelay(rr)))
}

func serveRelay(rr *relayRegistry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sessionHex := r.URL.Query().Get("session")
		role := r.URL.Query().Get("role")
		if role != "listen" && role != "connect" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role 只能是 listen 或 connect"})
			return
		}
		raw, err := hex.DecodeString(sessionHex)
		if err != nil || len(raw) != 8 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session 必须是 16 位十六进制"})
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "当前服务器不支持升级连接"})
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		if _, err := conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n\r\n")); err != nil {
			_ = conn.Close()
			return
		}
		other := rr.pair(sessionHex, role, conn)
		if other == nil {
			// 对面还没来：这条连接先挂着等它。带上限，防止幽灵连接一直占着。
			_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
			log.Printf("中继会话 %s 的 %s 端已就位，等对端", sessionHex, role)
			return
		}
		_ = conn.SetDeadline(time.Time{})
		_ = other.SetDeadline(time.Time{})
		log.Printf("中继会话 %s 已配对，开始转发", sessionHex)
		pipe(conn, other)
	}
}
