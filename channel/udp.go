package channel

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// UDPPeer 一条 UDP 通道的本地端：既能被打洞（serve），也能主动打洞（probe）。
//
// 读循环一直在跑：收到 HELLO 就记下对方地址并回 ACK，收到 PING 就回 PONG。
// 这样打洞和执行延迟探测用的是同一个 socket，NAT 映射不会被换掉。
type UDPPeer struct {
	conn    *net.UDPConn
	session [8]byte

	mu     sync.RWMutex
	peer   *net.UDPAddr
	onPeer chan struct{} // 首次学到对方地址时关闭

	seqMu  sync.Mutex
	pongCh chan []byte

	closeOnce sync.Once
	handoff   sync.Once
	done      chan struct{}
	loopExit  chan struct{}
	loopOnce  sync.Once
	handedOff bool
	err       error
}

// ListenUDP 在 addr（如 ":43000"）上开一个通道 socket。addr 传 ":0" 让系统选端口。
func ListenUDP(addr string, session [8]byte) (*UDPPeer, error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("解析监听地址失败: %w", err)
	}
	conn, err := net.ListenUDP("udp", ua)
	if err != nil {
		return nil, fmt.Errorf("监听 UDP %s 失败: %w", addr, err)
	}
	p := &UDPPeer{
		conn:     conn,
		session:  session,
		onPeer:   make(chan struct{}),
		pongCh:   make(chan []byte, 64),
		done:     make(chan struct{}),
		loopExit: make(chan struct{}),
	}
	return p, nil
}

// LocalPort 本地 UDP 端口，用于向会合服务登记。
func (p *UDPPeer) LocalPort() int {
	if a, ok := p.conn.LocalAddr().(*net.UDPAddr); ok {
		return a.Port
	}
	return 0
}

// Peer 已学到的对方地址，可能为空。
func (p *UDPPeer) Peer() *net.UDPAddr {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.peer
}

// Ping 实现 Link：发一个 PING 并等 PONG，返回往返时间。
func (p *UDPPeer) Ping(seq uint32, timeout time.Duration) (time.Duration, error) {
	target := p.Peer()
	if target == nil {
		return 0, fmt.Errorf("还没有对方地址")
	}
	start := time.Now()
	body := PingPayload(seq, uint32(start.UnixMilli()))
	if _, err := p.conn.WriteToUDP(Encode(Packet{Type: TypePing, Session: p.session, Payload: body}), target); err != nil {
		return 0, fmt.Errorf("发送探测包失败: %w", err)
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case got := <-p.pongCh:
			if gseq, _, ok := ParsePing(got); ok && gseq == seq {
				return time.Since(start), nil
			}
		case <-deadline.C:
			return 0, fmt.Errorf("等回包超时（%s）", timeout)
		case <-p.done:
			return 0, fmt.Errorf("通道已关闭")
		}
	}
}

// Kind 实现 Link。
func (p *UDPPeer) Kind() string { return "udp-direct" }

// Close 关闭 socket 与读循环。
func (p *UDPPeer) Close() error {
	p.closeOnce.Do(func() {
		close(p.done)
		if !p.handedOff {
			_ = p.conn.Close()
		}
	})
	return nil
}

// Handoff 停掉读循环并把裸 socket 交出去（QUIC 要独占这个 socket 才能接管打洞端口）。
//
// 为什么要独占：打洞成功靠的是 NAT 表里那条五元组映射，只有沿用同一个 UDP 端口，
// 对面发来的包才会被路由器认作「这条会话」。换个 socket 就等于重新打一次洞。
func (p *UDPPeer) Handoff() (net.PacketConn, error) {
	var err error
	p.handoff.Do(func() {
		p.handedOff = true
		close(p.done) // 让读循环退出
		select {
		case <-p.loopExit:
		case <-time.After(2 * time.Second):
			err = fmt.Errorf("读循环没有及时退出，socket 可能仍在收包")
		}
	})
	if err != nil {
		return nil, err
	}
	// 关键：读循环为了能及时退出，给 socket 设过读超时。交出去之前必须清掉，
	// 否则 QUIC 一读就 timeout，握手包永远收不到（本机回环也复现）。
	_ = p.conn.SetReadDeadline(time.Time{})
	_ = p.conn.SetWriteDeadline(time.Time{})
	return p.conn, nil
}

// Serve 起读循环；ctx 取消时退出。可以重复调用一次（内部只有一份循环）。
func (p *UDPPeer) Serve(ctx context.Context) {
	go func() {
		defer p.loopOnce.Do(func() { close(p.loopExit) })
		buf := make([]byte, 2048)
		for {
			select {
			case <-p.done:
				return
			case <-ctx.Done():
				return
			default:
			}
			_ = p.conn.SetReadDeadline(time.Now().Add(1 * time.Second))
			n, from, err := p.conn.ReadFromUDP(buf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				select {
				case <-p.done:
					return
				default:
				}
				continue
			}
			pkt, err := Decode(buf[:n])
			if err != nil || pkt.Session != p.session {
				continue // 串会话或脏包，直接丢
			}
			switch pkt.Type {
			case TypeHello:
				p.learn(from)
				_, _ = p.conn.WriteToUDP(Encode(Packet{Type: TypeHelloAck, Session: p.session}), from)
			case TypeHelloAck:
				p.learn(from)
			case TypePing:
				_, _ = p.conn.WriteToUDP(Encode(Packet{Type: TypePong, Session: p.session, Payload: pkt.Payload}), from)
			case TypePong:
				select {
				case p.pongCh <- pkt.Payload:
				default:
				}
			}
		}
	}()
}

func (p *UDPPeer) learn(a *net.UDPAddr) {
	p.mu.Lock()
	first := p.peer == nil
	p.peer = a
	p.mu.Unlock()
	if first {
		close(p.onPeer)
	}
}

// Punch 向 target 连续发 HELLO，直到收到对方的 HELLO/ACK（说明双向通了）或次数用完。
//
// interval 建议 200ms：太快部分家用路由器会限速，太慢打洞窗口容易错过。
func (p *UDPPeer) Punch(ctx context.Context, target *net.UDPAddr, tries int, interval time.Duration) error {
	if target == nil {
		return fmt.Errorf("目标地址为空")
	}
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	if tries <= 0 {
		tries = 10
	}
	hello := Encode(Packet{Type: TypeHello, Session: p.session})
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for i := 0; i < tries; i++ {
		if _, err := p.conn.WriteToUDP(hello, target); err != nil {
			return fmt.Errorf("打洞发送失败: %w", err)
		}
		select {
		case <-p.onPeer:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	// 收尾再等一个窗口，避免最后发出的包还在路上
	select {
	case <-p.onPeer:
		return nil
	case <-time.After(2 * interval):
		return fmt.Errorf("打了 %d 次洞仍没有回音（对方可能处于对称 NAT 或被防火墙挡住）", tries)
	}
}
