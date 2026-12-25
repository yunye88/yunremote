// Package gateway 是「进家里内网」这一层：把本机的 TCP 连接，顺着已建立的通道
// 送到家里那台机器上，由它在内网里真正发起连接。
//
// 为什么不用 WireGuard 开虚拟网卡：那需要管理员权限、装驱动、改路由表，
// 在 Windows 上还会和别的 VPN 打架。而绝大多数真实需求（看 NAS 面板、连家里电脑的 3389、
// 看摄像头 RTSP、SMB 拷文件）只要能「把某个端口接到家里」就够了。
// 所以这里做两件更好用的事：SOCKS5 代理 + 端口转发，全部用户态，普通权限就能跑。
package gateway

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"yunremote/channel"
)

// 流内协议（每条 QUIC 流 = 一条 TCP 连接）：
//
//	[1B 版本=1][1B 命令=1 连接][2B 目标长度][目标 "host:port"]
//	← [1B 状态]（0 成功 / 1 不允许 / 2 连不上）[2B 消息长度][消息]
//	之后就是裸字节双向拷贝。
const (
	protoVer   byte = 1
	cmdConnect byte = 1

	statusOK      byte = 0
	statusDenied  byte = 1
	statusDialErr byte = 2
)

// Policy 服务端允许访问的范围。
type Policy struct {
	Allow   []string // 允许的 CIDR，如 192.168.0.0/24；为空则只允许私有网段
	DenyAll bool     // 全禁（值为空时的兜底不会用到它，留着做开关）
}

func (p Policy) allowed(host string) error {
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("解析 %s 失败", host)
	}
	cidrs := p.Allow
	if len(cidrs) == 0 {
		cidrs = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10"}
	}
	var nets []*net.IPNet
	for _, c := range cidrs {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
			nets = append(nets, n)
		}
	}
	for _, ip := range ips {
		for _, n := range nets {
			if n.Contains(ip) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s 不在允许访问的网段内", host)
}

// DialVia 通过通道连到对方内网里的 target（"host:port"）。
func DialVia(ctx context.Context, tun *channel.Tunnel, target string) (net.Conn, error) {
	dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	st, err := tun.OpenStream(dctx)
	if err != nil {
		return nil, fmt.Errorf("开通道流失败: %w", err)
	}
	hdr := []byte{protoVer, cmdConnect, 0, 0}
	binary.BigEndian.PutUint16(hdr[2:4], uint16(len(target)))
	if _, err := st.Write(append(hdr, target...)); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发送目标失败: %w", err)
	}
	var status [1]byte
	if _, err := io.ReadFull(st, status[:]); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("读对方应答失败: %w", err)
	}
	if status[0] != statusOK {
		msg := readMsg(st)
		_ = st.Close()
		if msg == "" {
			msg = "对方拒绝或连不上"
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return &streamConn{st: st, local: "yunremote", remote: target}, nil
}

func readMsg(r io.Reader) string {
	var l [2]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return ""
	}
	n := binary.BigEndian.Uint16(l[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return ""
	}
	return string(buf)
}

func writeMsg(w io.Writer, s string) {
	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(s)))
	_, _ = w.Write(append(l[:], s...))
}

// Extra 非「连内网」类的流（远控画面、输入、以后的文件传输等）的接管钩子。
// 返回 true 表示这条流已经交给它，gateway 不再关闭它。
type Extra func(cmd byte, st io.ReadWriteCloser) bool

// Serve 服务端：在一条通道上不停接收对方开来的流，在内网里替它连。
func Serve(ctx context.Context, tun *channel.Tunnel, pol Policy, log func(string, ...any)) {
	ServeWith(ctx, tun, pol, nil, log)
}

// ServeWith 同 Serve，但把不认识命令字的流交给 extra 处理。
func ServeWith(ctx context.Context, tun *channel.Tunnel, pol Policy, extra Extra, log func(string, ...any)) {
	if log == nil {
		log = func(string, ...any) {}
	}
	for {
		st, err := tun.AcceptStream(ctx)
		if err != nil {
			log("通道关闭：%v", err)
			return
		}
		go dispatch(ctx, st, pol, extra, log)
	}
}

// dispatch 先看前两个字节（版本 + 命令），再决定这条流归谁。
func dispatch(ctx context.Context, st io.ReadWriteCloser, pol Policy, extra Extra, log func(string, ...any)) {
	_ = setDeadline(st, 15*time.Second)
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(st, hdr); err != nil {
		_ = st.Close()
		return
	}
	if hdr[0] != protoVer {
		_ = st.Close()
		return
	}
	if hdr[1] == cmdConnect {
		connectBody(st, pol, log)
		return
	}
	if extra != nil {
		// 远控画面流是长连接，先摘掉握手超时再交出去
		_ = setDeadline(st, 0)
		if extra(hdr[1], st) {
			return // 由它负责关
		}
	}
	_ = st.Close()
}

func connectBody(st io.ReadWriteCloser, pol Policy, log func(string, ...any)) {
	defer st.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(st, hdr); err != nil {
		return
	}
	n := binary.BigEndian.Uint16(hdr[0:2])
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return
	}
	target := string(buf)
	if err := pol.allowed(hostOf(target)); err != nil {
		_, _ = st.Write([]byte{statusDenied})
		writeMsg(st, err.Error())
		log("拒绝 %s：%v", target, err)
		return
	}
	conn, err := net.DialTimeout("tcp", target, 8*time.Second)
	if err != nil {
		_, _ = st.Write([]byte{statusDialErr})
		writeMsg(st, "连不上 "+target)
		log("连不上 %s：%v", target, err)
		return
	}
	defer conn.Close()
	if _, err := st.Write([]byte{statusOK}); err != nil {
		return
	}
	_ = setDeadline(st, 0)
	log("已接通 %s", target)
	pipe(conn, st)
}

func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// setDeadline 只对带 SetDeadline 的实现生效（quic.Stream 有）。
func setDeadline(v any, d time.Duration) error {
	type deadliner interface{ SetDeadline(time.Time) error }
	if dl, ok := v.(deadliner); ok {
		if d == 0 {
			return dl.SetDeadline(time.Time{})
		}
		return dl.SetDeadline(time.Now().Add(d))
	}
	return nil
}

// pipe 双向拷贝，任一方向结束就收摊。
func pipe(a, b io.ReadWriteCloser) {
	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			_ = a.Close()
			_ = b.Close()
		})
	}
	go func() { _, _ = io.Copy(a, b); closeBoth() }()
	_, _ = io.Copy(b, a)
	closeBoth()
}

// streamConn 把一条通道流包装成 net.Conn，方便塞进 http.Transport 之类的接口。
type streamConn struct {
	st     io.ReadWriteCloser
	local  string
	remote string
}

func (c *streamConn) Read(b []byte) (int, error)  { return c.st.Read(b) }
func (c *streamConn) Write(b []byte) (int, error) { return c.st.Write(b) }
func (c *streamConn) Close() error                { return c.st.Close() }
func (c *streamConn) LocalAddr() net.Addr         { return fakeAddr(c.local) }
func (c *streamConn) RemoteAddr() net.Addr        { return fakeAddr(c.remote) }
func (c *streamConn) SetDeadline(t time.Time) error {
	return setDeadline(c.st, time.Until(t))
}
func (c *streamConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *streamConn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }

type fakeAddr string

func (a fakeAddr) Network() string { return "yunremote" }
func (a fakeAddr) String() string  { return string(a) }
