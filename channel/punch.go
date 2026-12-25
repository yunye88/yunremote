package channel

import (
	"context"
	"bytes"
	"net"
	"sync"
	"time"
)

// 打洞包与 QUIC 共用同一个 UDP socket，这是整条直连链路的关键。
//
// 早期实现是「打洞成功后把 socket 交给 QUIC」（Handoff），本机回环能过，
// 但真机上有两个硬伤：
//   1. 交出去之后打洞读循环就没了，服务端一旦接过第一条直连，后续再有人来打洞
//      再也没人应答——表现就是第一次直连成功、之后永远「打了 N 次洞没回音」。
//   2. 读循环为及时退出设过读超时，交出去忘了清，QUIC 一读就 timeout。
//
// 现在的做法：socket 从头到尾归 QUIC，PunchConn 包在它外面只做两件事——
// 认出打洞包就吃掉并回一个（顺手记下对端地址），其余原样交给 QUIC。
// 两边永远保持打洞能力，服务端也能同时接待多条直连。

const punchPrefix = "YRPUNCH1"

// PunchConn 在 PacketConn 之上识别并吃掉打洞包。
type PunchConn struct {
	pc   net.PacketConn
	sess [8]byte
	logf func(string, ...any)

	mu   sync.RWMutex
	peer net.Addr
}

// NewPunchConn 包装一个已经 bind 好的 UDP socket。
func NewPunchConn(pc net.PacketConn, sess [8]byte, logf func(string, ...any)) *PunchConn {
	return &PunchConn{pc: pc, sess: sess, logf: logf}
}

func (p *PunchConn) punchBytes() []byte {
	b := make([]byte, 0, len(punchPrefix)+8)
	b = append(b, punchPrefix...)
	b = append(b, p.sess[:]...)
	return b
}

func (p *PunchConn) isPunch(b []byte) bool {
	if len(b) != len(punchPrefix)+8 {
		return false
	}
	return bytes.HasPrefix(b, []byte(punchPrefix)) && bytes.Equal(b[len(punchPrefix):], p.sess[:])
}

// ReadFrom 实现 net.PacketConn：打洞包内部消化，其余交给 QUIC。
func (p *PunchConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := p.pc.ReadFrom(b)
		if err != nil {
			return n, from, err
		}
		if p.isPunch(b[:n]) {
			p.mu.Lock()
			changed := p.peer == nil || p.peer.String() != from.String()
			p.peer = from
			p.mu.Unlock()
			if changed && p.logf != nil {
				p.logf("收到对端打洞包：%s", from)
			}
			// 回一个，让对方的 NAT 也开一条到我们这里的映射
			if _, err := p.pc.WriteTo(p.punchBytes(), from); err == nil && changed && p.logf != nil {
				p.logf("已回应打洞包：%s", from)
			}
			continue
		}
		return n, from, err
	}
}

// WriteTo 透传。
func (p *PunchConn) WriteTo(b []byte, addr net.Addr) (int, error) { return p.pc.WriteTo(b, addr) }

// Close 关闭底层 socket。
func (p *PunchConn) Close() error { return p.pc.Close() }

// LocalAddr 本地地址。
func (p *PunchConn) LocalAddr() net.Addr { return p.pc.LocalAddr() }
// SetReadBuffer / SetWriteBuffer 只是转给底下的 UDP 连接。
// quic-go 会按这两个方法给套接字调大缓冲区（默认 7MB 读 / 2MB 写），
// 少了它握手能过但大流量（远控拖窗、传文件）会掉包。
func (p *PunchConn) SetReadBuffer(n int) error {
	if c, ok := p.pc.(*net.UDPConn); ok {
		return c.SetReadBuffer(n)
	}
	return nil
}

func (p *PunchConn) SetWriteBuffer(n int) error {
	if c, ok := p.pc.(*net.UDPConn); ok {
		return c.SetWriteBuffer(n)
	}
	return nil
}

// SetDeadline 透传（中继那侧要按需实现）。
func (p *PunchConn) SetDeadline(t time.Time) error {
	if d, ok := p.pc.(interface{ SetDeadline(time.Time) error }); ok {
		return d.SetDeadline(t)
	}
	return nil
}

// SetReadDeadline 透传。
func (p *PunchConn) SetReadDeadline(t time.Time) error {
	if d, ok := p.pc.(interface{ SetReadDeadline(time.Time) error }); ok {
		return d.SetReadDeadline(t)
	}
	return nil
}

// SetWriteDeadline 透传。
func (p *PunchConn) SetWriteDeadline(t time.Time) error {
	if d, ok := p.pc.(interface{ SetWriteDeadline(time.Time) error }); ok {
		return d.SetWriteDeadline(t)
	}
	return nil
}

// Peer 已学到的对端地址。
func (p *PunchConn) Peer() net.Addr {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.peer
}

// PunchTo 朝 target 连发打洞包，直到学到对端地址或次数用完。
// 不返回错误：打洞没成不影响后面退回中继。
func (p *PunchConn) PunchTo(ctx context.Context, target net.Addr, tries int, interval time.Duration) bool {
	if target == nil {
		return false
	}
	if interval <= 0 {
		interval = 150 * time.Millisecond
	}
	if tries <= 0 {
		tries = 8
	}
	msg := p.punchBytes()
	for i := 0; i < tries; i++ {
		if _, err := p.pc.WriteTo(msg, target); err != nil {
			return false
		}
		if p.Peer() != nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}
	}
	return p.Peer() != nil
}

// KeepPunching 在 d 之内持续发打洞包，保住 NAT 映射直到 QUIC 握手完成。
func (p *PunchConn) KeepPunching(ctx context.Context, target net.Addr, d time.Duration) {
	if target == nil {
		return
	}
	msg := p.punchBytes()
	deadline := time.Now().Add(d)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for time.Now().Before(deadline) {
		if _, err := p.pc.WriteTo(msg, target); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
