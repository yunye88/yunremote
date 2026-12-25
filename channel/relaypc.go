package channel

import (
	"fmt"
	"net"
	"sync"
	"time"
)

// relayPacketConn 把「一条 TCP 中继管道」伪装成一个 UDP socket。
//
// 这样一来，QUIC 完全不知道自己跑在中继上：同一个 Tunnel API，直连和兜底两种线路，
// 上层代码一行都不用改。代价是中继上有队头阻塞，所以它只当兜底。
type relayPacketConn struct {
	c  net.Conn
	mu sync.Mutex
}

func newRelayPacketConn(c net.Conn) net.PacketConn { return &relayPacketConn{c: c} }

func (p *relayPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	raw, err := ReadFrame(p.c)
	if err != nil {
		return 0, nil, err
	}
	if len(raw) > len(b) {
		return 0, nil, fmt.Errorf("中继报文 %d 字节超过缓冲区 %d", len(raw), len(b))
	}
	copy(b, raw)
	return len(raw), p.c.RemoteAddr(), nil
}

func (p *relayPacketConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := WriteFrame(p.c, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (p *relayPacketConn) Close() error                       { return p.c.Close() }
func (p *relayPacketConn) LocalAddr() net.Addr                { return p.c.LocalAddr() }
func (p *relayPacketConn) SetDeadline(t time.Time) error      { return p.c.SetDeadline(t) }
func (p *relayPacketConn) SetReadDeadline(t time.Time) error  { return p.c.SetReadDeadline(t) }
func (p *relayPacketConn) SetWriteDeadline(t time.Time) error { return p.c.SetWriteDeadline(t) }
