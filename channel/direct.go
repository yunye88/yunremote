package channel

// 「连线码」直连：不经过会合服务器，两台都在 NAT 后面的机器靠一段文本对上暗号，
// 各自向对方的公网映射同时发包把洞打通，再在上面跑 QUIC。
//
// 为什么要有这条路：这台飞牛只在家里内网，出门在外想连回家就得有个公网落脚点。
// 端口映射 / DDNS / 买 VPS 都被否掉了，剩下的可行办法就是
// 「各自问 STUN 拿到自己的公网映射 → 人工把连码发给对方 → 同时打洞」。
//
// 限制要写清楚：两边都是对称 NAT（部分移动网络、少数企业宽带）时打不通，
// 这时只能回到会合服务器那条路。连码是一次性的，关掉就作废。

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// LinkInfo 生成连码之后给界面看的东西。
type LinkInfo struct {
	Code   string `json:"code"`
	Public string `json:"public"`
	Local  string `json:"local"`
	STUN   string `json:"stun"`
	Note   string `json:"note"`
	Port   int    `json:"port"`
}

// LinkServer 一条待命中的直连会话：占着一个 UDP 端口，握着一个连码。
type LinkServer struct {
	raw   net.PacketConn
	code  string
	pub   *net.UDPAddr
	lan   *net.UDPAddr
	token [8]byte
	stun  string
	note  string

	mu   sync.Mutex
	pc   *PunchConn
	ln   *TunnelListener
	used bool

	closeOnce sync.Once
	log       func(string, ...any)
}

func (l *LinkServer) logf(format string, args ...any) {
	if l != nil && l.log != nil {
		l.log(format, args...)
	}
}

// NewLinkServer 绑端口、问 STUN、生成连码。
func NewLinkServer(listen string, log func(string, ...any)) (*LinkServer, error) {
	if strings.TrimSpace(listen) == "" {
		listen = ":43100"
	}
	raw, err := net.ListenPacket("udp", listen)
	if err != nil {
		return nil, fmt.Errorf("监听 UDP %s 失败: %w", listen, err)
	}
	l := &LinkServer{raw: raw, log: log}
	if _, err := rand.Read(l.token[:]); err != nil {
		raw.Close()
		return nil, err
	}
	port := 0
	if a, ok := raw.LocalAddr().(*net.UDPAddr); ok {
		port = a.Port
	}
	l.lan = &net.UDPAddr{IP: lanIP(), Port: port}

	// 依次试几个公共 STUN，谁先答就用谁
	for _, s := range DefaultSTUN {
		ip, p, err := StunMapped(raw, s, 1800*time.Millisecond)
		if err == nil && ip != nil {
			l.pub = &net.UDPAddr{IP: ip, Port: p}
			l.stun = s
			break
		}
		l.logf("连线码：%s 没回应（%v）", s, err)
	}
	if l.pub == nil {
		l.pub = l.lan
		l.note = "没问到公网地址（STUN 不通），这段连码只能在同一个局域网里用"
		l.logf("连线码：STUN 全部失败，退回内网地址 %s", l.lan)
	} else {
		l.logf("连线码：公网映射 %s（来自 %s）", l.pub, l.stun)
	}
	l.code = encodeLink(l.pub, l.lan, l.token)
	return l, nil
}

// Info 连码与地址信息。
func (l *LinkServer) Info() LinkInfo {
	note := l.note
	if note == "" {
		note = "把这段连码发给对方；对方也把它的连码发给你，两边都填上就能连"
	}
	return LinkInfo{
		Code:   l.code,
		Public: l.pub.String(),
		Local:  l.lan.String(),
		STUN:   l.stun,
		Note:   note,
		Port:   l.lan.Port,
	}
}

// Close 释放端口和监听。
func (l *LinkServer) Close() error {
	var err error
	l.closeOnce.Do(func() {
		if l.ln != nil {
			_ = l.ln.Close()
			l.ln = nil
		}
		if l.pc != nil {
			err = l.pc.Close() // 底层就是 l.raw，这里关一次就够
			return
		}
		err = l.raw.Close()
	})
	return err
}

// Connect 拿着对方的连码开始打洞。谁当听者由两段连码的字典序决定，
// 两边算出来一定相反，不会出现「都拨号、都没人听」。
func (l *LinkServer) Connect(ctx context.Context, peerCode string) (*Tunnel, error) {
	peer, err := decodeLink(peerCode)
	if err != nil {
		return nil, err
	}
	if peer.token == l.token {
		return nil, fmt.Errorf("这是本机自己的连码，请填对方的")
	}
	l.mu.Lock()
	if l.used {
		l.mu.Unlock()
		return nil, fmt.Errorf("这段连码已经用过一次了，请点「重新生成」")
	}
	l.used = true
	sess := linkSession(l.token, peer.token)
	l.pc = NewPunchConn(l.raw, sess, l.log)
	l.mu.Unlock()

	// 谁当听者只看两段随机码的大小，跟连码怎么排版无关：
	// 双方算出来必然相反，不会出现「都拨号、都没人听」。
	listener := bytes.Compare(l.token[:], peer.token[:]) < 0
	primary := peer.pub
	backup := peer.lan
	if listener {
		return l.accept(ctx, primary, backup)
	}
	return l.dial(ctx, primary, backup)
}

func (l *LinkServer) accept(ctx context.Context, primary, backup *net.UDPAddr) (*Tunnel, error) {
	ln, err := ListenTunnel(l.pc, l.pc.sess, "udp-link")
	if err != nil {
		return nil, fmt.Errorf("在连码端口上监听失败: %w", err)
	}
	l.mu.Lock()
	l.ln = ln
	l.mu.Unlock()

	// 一边等一边往外打：自己先出去，NAT 才会放对方进来
	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()
	go func() {
		l.pc.KeepPunching(pctx, primary, 30*time.Second)
		if backup != nil {
			l.pc.KeepPunching(pctx, backup, 6*time.Second)
		}
	}()
	l.logf("直连：本机当听者，等对方从 %s 打进来", primary)

	actx, acancel := context.WithTimeout(ctx, 30*time.Second)
	defer acancel()
	t, err := ln.Accept(actx)
	if err != nil {
		return nil, fmt.Errorf("对方没打进来（30 秒）：%v；若两边都在对称 NAT 后面，这条路走不通，请回到会合服务器", err)
	}
	l.logf("直连：通道已建立（对端 %s）", t.RemoteAddr())
	return t, nil
}

func (l *LinkServer) dial(ctx context.Context, primary, backup *net.UDPAddr) (*Tunnel, error) {
	// 等对面把监听挂起来再打，省一轮空放炮
	sleepCtx(ctx, 1200*time.Millisecond)

	pctx, pcancel := context.WithTimeout(ctx, 4*time.Second)
	ok := l.pc.PunchTo(pctx, primary, 12, 200*time.Millisecond)
	pcancel()
	if ok {
		l.logf("直连：双向打洞成功，对端 %s", primary)
	} else {
		l.logf("直连：单向打洞（对端还没回包），继续握手 %s", primary)
	}
	go l.pc.KeepPunching(ctx, primary, 25*time.Second)

	targets := []*net.UDPAddr{primary}
	if backup != nil && backup.String() != primary.String() {
		targets = append(targets, backup)
	}
	var lastErr error
	for _, target := range targets {
		dctx, dcancel := context.WithTimeout(ctx, 12*time.Second)
		t, err := DialTunnel(dctx, l.pc, target, l.pc.sess, "udp-link")
		dcancel()
		if err == nil {
			l.logf("直连：通道已建立（对端 %s）", target)
			return t, nil
		}
		lastErr = err
		l.logf("直连：向 %s 握手失败（%v）", target, err)
	}
	return nil, fmt.Errorf("握手没成：%v；若两边都在对称 NAT 后面，这条路走不通，请回到会合服务器", lastErr)
}

// ---- 连码编解码 ----
//
// 载荷 22 字节：[1B 版本][1B 保留][4B 公网 IP][2B 公网端口][4B 内网 IP][2B 内网端口][8B 随机码]
// 用 URL 安全的 base64 打出来，前缀 YR1- 便于人眼认出这是哪家的码。

type linkCode struct {
	pub   *net.UDPAddr
	lan   *net.UDPAddr
	token [8]byte
}

func encodeLink(pub, lan *net.UDPAddr, token [8]byte) string {
	b := make([]byte, 22)
	b[0] = 1
	putIP(b[2:6], pub.IP)
	binary.BigEndian.PutUint16(b[6:8], uint16(pub.Port))
	putIP(b[8:12], lan.IP)
	binary.BigEndian.PutUint16(b[12:14], uint16(lan.Port))
	copy(b[14:22], token[:])
	return "YR1-" + base64.RawURLEncoding.EncodeToString(b)
}

func decodeLink(s string) (linkCode, error) {
	var lc linkCode
	raw := strings.TrimSpace(s)
	raw = strings.ReplaceAll(raw, " ", "")
	raw = strings.ReplaceAll(raw, "\n", "")
	raw = strings.TrimPrefix(raw, "YR1-")
	raw = strings.TrimPrefix(raw, "yr1-")
	if raw == "" {
		return lc, fmt.Errorf("连码是空的")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "="))
	if err != nil {
		return lc, fmt.Errorf("连码格式不对，请整段复制粘贴")
	}
	if len(b) < 22 {
		return lc, fmt.Errorf("连码不完整（长度 %d）", len(b))
	}
	if b[0] != 1 {
		return lc, fmt.Errorf("连码版本不认识（%d），请升级软件", b[0])
	}
	lc.pub = &net.UDPAddr{IP: net.IPv4(b[2], b[3], b[4], b[5]), Port: int(binary.BigEndian.Uint16(b[6:8]))}
	lc.lan = &net.UDPAddr{IP: net.IPv4(b[8], b[9], b[10], b[11]), Port: int(binary.BigEndian.Uint16(b[12:14]))}
	copy(lc.token[:], b[14:22])
	return lc, nil
}

func putIP(dst []byte, ip net.IP) {
	v4 := ip.To4()
	if v4 == nil {
		copy(dst, []byte{0, 0, 0, 0})
		return
	}
	copy(dst, v4)
}

func linkSession(a, b [8]byte) [8]byte {
	if bytes.Compare(a[:], b[:]) > 0 {
		a, b = b, a
	}
	h := sha256.New()
	h.Write([]byte("yunremote-link-v1|"))
	h.Write(a[:])
	h.Write([]byte("|"))
	h.Write(b[:])
	sum := h.Sum(nil)
	var s [8]byte
	copy(s[:], sum[:8])
	return s
}

func lanIP() net.IP {
	c, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return net.IPv4(127, 0, 0, 1)
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return a.IP
	}
	return net.IPv4(127, 0, 0, 1)
}
