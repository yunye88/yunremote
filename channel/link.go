package channel

import (
	"context"
	"fmt"
	"net"
	"time"
)

// 这一层把「打洞 / 中继 / QUIC 握手」三件事串成两个好用的动作：
//   Server.Run  —— 常驻，等着别人连进来（被控端 / NAS）
//   Dial        —— 主动连过去（主控端 / 手机、电脑）
// 谁连谁、用哪条线路、怎么退到中继，都在这里决定，上层只管拿 *Tunnel 开流。

// Options 通道参数。
type Options struct {
	Hub     string // 会合服务器地址，如 http://192.168.0.21:8088
	Token   string // 面板令牌
	Code    string // 配对码（双方必须一致）
	UDPAddr string // 本机 UDP 监听地址，默认 :43000
	Log     func(string, ...any)
}

func (o *Options) log(format string, args ...any) {
	if o.Log != nil {
		o.Log(format, args...)
	}
}

func (o *Options) udpAddr() string {
	if o.UDPAddr == "" {
		return ":43000"
	}
	return o.UDPAddr
}

// Server 常驻服务端：UDP 上一直挂着一个 QUIC 监听，随时接直连；同时挂中继待命。
type Server struct {
	opt  Options
	sess [8]byte
	pc   *PunchConn
}

// NewServer 先把 UDP 端口占下来（端口要在登记前就定好）。
func NewServer(opt Options) (*Server, error) {
	if opt.Code == "" {
		return nil, fmt.Errorf("缺少配对码")
	}
	sess := Session(opt.Code)
	raw, err := net.ListenPacket("udp", opt.udpAddr())
	if err != nil {
		return nil, fmt.Errorf("监听 UDP %s 失败: %w", opt.udpAddr(), err)
	}
	return &Server{opt: opt, sess: sess, pc: NewPunchConn(raw, sess, opt.Log)}, nil
}

// Port 实际监听端口（登记用）。
func (s *Server) Port() int {
	if a, ok := s.pc.LocalAddr().(*net.UDPAddr); ok {
		return a.Port
	}
	return 0
}

// Run 常驻跑，直到 ctx 取消。每进来一条通道就起一个 goroutine 调 handle。
func (s *Server) Run(ctx context.Context, handle func(*Tunnel)) error {
	// ctx 一取消就把 UDP 端口放掉：界面里开关「待命」会反复起停，
	// 端口不还回去下一次 ListenPacket 就撞 bind 冲突。
	defer s.pc.Close()
	// 1) 直连监听：同一个 socket 上既收打洞包也收 QUIC 握手
	ln, err := ListenTunnel(s.pc, s.sess, "udp-direct")
	if err != nil {
		return fmt.Errorf("通道监听失败: %w", err)
	}
	defer ln.Close()
	s.opt.log("直连监听已就绪（UDP %d），等对方打洞进来", s.Port())
	go s.acceptLoop(ctx, ln, handle)

	// 2) 每 20 秒向会合服务器登记一次，让对方能查到我在哪
	go func() {
		announce := func() {
			ip, err := Announce(s.opt.Hub, s.opt.Token, s.opt.Code, s.Port(), 8*time.Second)
			if err != nil {
				s.opt.log("登记失败：%v", err)
				return
			}
			s.opt.log("已登记：对方可通过 %s:%d 找我", ip, s.Port())
		}
		announce()
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				announce()
			}
		}
	}()

	// 3) 中继待命：先挂上，主控端一来就能配对，不用等
	go s.relayLoop(ctx, handle)

	<-ctx.Done()
	return ctx.Err()
}

// relayLoop 反复挂中继待命；断了就重挂。
func (s *Server) relayLoop(ctx context.Context, handle func(*Tunnel)) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		conn, err := DialRelay(s.opt.Hub, s.opt.Token, s.sess, "listen", 10*time.Second)
		if err != nil {
			s.opt.log("中继待命失败：%v（2 秒后重试）", err)
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		s.opt.log("中继待命已就绪")
		ln, err := ListenTunnel(newRelayPacketConn(conn), s.sess, "tcp-relay")
		if err != nil {
			s.opt.log("中继上起 QUIC 监听失败：%v", err)
			_ = conn.Close()
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		s.acceptLoop(ctx, ln, handle)
		_ = ln.Close()
		sleepCtx(ctx, 1*time.Second)
	}
}

func (s *Server) acceptLoop(ctx context.Context, ln *TunnelListener, handle func(*Tunnel)) {
	for {
		t, err := ln.Accept(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
			default:
				s.opt.log("通道监听结束：%v", err)
			}
			return
		}
		s.opt.log("新通道已建立（%s，对端 %s）", t.Kind(), t.RemoteAddr())
		go handle(t)
	}
}

// Dial 主动连对方：先用 UDP 打洞，失败退回中继，最后都在 QUIC 上完成握手。
func Dial(ctx context.Context, opt Options) (*Tunnel, error) {
	if opt.Code == "" {
		return nil, fmt.Errorf("缺少配对码")
	}
	sess := Session(opt.Code)

	// 第一步：问会合服务器对方在哪
	ep, err := Find(opt.Hub, opt.Token, opt.Code, 8*time.Second)
	if err == nil {
		opt.log("对方登记在 %s:%d（%d 秒前）", ep.IP, ep.Port, ep.Age)
		tun, derr := dialDirect(ctx, opt, sess, ep)
		if derr == nil {
			return tun, nil
		}
		opt.log("直连没成：%v；改用中继", derr)
	} else {
		opt.log("查不到对方地址：%v；直接试中继", err)
	}

	return dialRelayTunnel(ctx, opt, sess)
}

func dialDirect(ctx context.Context, opt Options, sess [8]byte, ep Endpoint) (*Tunnel, error) {
	target, err := ep.ResolveUDP()
	if err != nil {
		return nil, err
	}
	raw, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, fmt.Errorf("开本地 UDP 失败: %w", err)
	}
	pc := NewPunchConn(raw, sess, opt.Log)

	// 先打几轮洞：既开自己的 NAT 映射，也让对面知道该往哪回
	pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
	ok := pc.PunchTo(pctx, target, 10, 150*time.Millisecond)
	pcancel()
	if ok {
		opt.log("双向打洞成功，对端 %s", target)
	} else {
		opt.log("单向打洞（对端没回包），仍尝试直连 %s", target)
	}

	// 握手续期间保持打洞，别让 NAT 映射先过期
	go pc.KeepPunching(ctx, target, 4*time.Second)

	dctx, dcancel := context.WithTimeout(ctx, 8*time.Second)
	defer dcancel()
	tun, err := DialTunnel(dctx, pc, target, sess, "udp-direct")
	if err != nil {
		// 直连失败要保住 socket 给对方回话的机会，交给中继后统一关闭
		_ = pc.Close()
		return nil, err
	}
	opt.log("直连通道已建立：%s", target)
	return tun, nil
}

func dialRelayTunnel(ctx context.Context, opt Options, sess [8]byte) (*Tunnel, error) {
	conn, err := DialRelay(opt.Hub, opt.Token, sess, "connect", 10*time.Second)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tun, err := DialTunnel(dctx, newRelayPacketConn(conn), &net.UDPAddr{}, sess, "tcp-relay")
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("中继通道也没连上: %w", err)
	}
	opt.log("中继通道已建立")
	return tun, nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
