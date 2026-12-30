package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"yunremote/channel"
	yroute "yunremote/core/route"
	"yunremote/feature"
	"yunremote/gateway"
	"yunremote/identity"
)

// Device 本机身份（识别码 + 公钥）。
type Device struct {
	Code      string
	PublicKey string
	Alias     string
}

// LoadDevice 读取或首次生成设备身份。识别码来自机器码，换网络/换 IP 都不变。
func LoadDevice() (Device, error) {
	fp, err := identity.Collect()
	if err != nil {
		return Device{}, fmt.Errorf("采集机器码失败: %w", err)
	}
	path, err := identity.DefaultPath()
	if err != nil {
		return Device{}, err
	}
	id, _, err := identity.LoadOrCreate(fp, path)
	if err != nil {
		return Device{}, err
	}
	return Device{Code: id.Code, PublicKey: id.PublicKey, Alias: id.Alias}, nil
}

// Client 主控端：按需建立通道，断了自动重连。
// 代理和端口转发都从这里拿连接，所以整台机器只需要维护一条通道。
//
// 5.0：真正的路径选择交给核心模块的 route —— 组网可用时直连（走虚拟网/局域网），
// 不通再回落到会合服务器的 QUIC 中继。上层功能只调 Dial，不关心自己跑在哪条路上。
type Client struct {
	opt    channel.Options
	router *yroute.Router

	mu   sync.Mutex
	tun  *channel.Tunnel
	kind string

	// dialMu 只串行化「建通道」这件事，不和 mu 混用：
	// 建通道要 1~25 秒，如果占着 mu，界面上连状态都读不到（整页卡住）。
	dialMu sync.Mutex
}

// NewClient 用配置造一个客户端。
func NewClient(hub, token, code string, log func(string, ...any)) *Client {
	c := &Client{opt: channel.Options{Hub: hub, Token: token, Code: code, Log: log}}
	c.router = &yroute.Router{
		Log: log,
		Relay: func(ctx context.Context, target string) (net.Conn, error) {
			t, err := c.Tunnel(ctx)
			if err != nil {
				return nil, err
			}
			return gateway.DialVia(ctx, t, target)
		},
	}
	return c
}

// Route 核心模块的路径选择器（界面显示「组网直连 / 中继」用）。
func (c *Client) Route() *yroute.Router { return c.router }

// SetMeshRunning 告诉路由层组网是否在跑：在跑就优先直连，否则也直连但很快回落中继。
func (c *Client) SetMeshRunning(fn func() bool) {
	if c.router != nil {
		c.router.MeshRunning = fn
	}
}

// Tunnel 拿当前通道；没有就新连一条。
func (c *Client) Tunnel(ctx context.Context) (*channel.Tunnel, error) {
	c.mu.Lock()
	t := c.tun
	c.mu.Unlock()
	if t != nil {
		return t, nil
	}
	c.dialMu.Lock()
	defer c.dialMu.Unlock()
	// 排队等锁期间可能已经有人连上了，再看一眼
	c.mu.Lock()
	t = c.tun
	c.mu.Unlock()
	if t != nil {
		return t, nil
	}
	nt, err := channel.Dial(ctx, c.opt)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.tun = nt
	c.kind = nt.Kind()
	c.mu.Unlock()
	return nt, nil
}

// Kind 当前通道类型（还没连上是空）。
func (c *Client) Kind() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kind
}

// Drop 主动断开，下次用时重连。
func (c *Client) Drop() {
	c.mu.Lock()
	t := c.tun
	c.tun = nil
	c.kind = ""
	c.mu.Unlock()
	if t != nil {
		_ = t.Close()
	}
}

// Dial 连到对方内网的 target（"host:port"）。
// 5.0：走核心模块的路径选择 —— 直连（组网/局域网）优先，失败自动回落中继。
func (c *Client) Dial(ctx context.Context, target string) (net.Conn, error) {
	return c.router.Dial(ctx, target)
}

// Server 被控端：等人连进来，替对方在内网里连服务。
type Server struct {
	cfg  Config
	code string
	log  func(string, ...any)
}

// NewServer 造一个被控端。
func NewServer(cfg Config, code string, log func(string, ...any)) *Server {
	if log == nil {
		log = func(string, ...any) {}
	}
	return &Server{cfg: cfg, code: code, log: log}
}

// Run 常驻。每个进来的通道都开一个网关服务，直到 ctx 取消。
// 同一条通道上既跑内网网关，也跑远控画面/输入、文件、剪贴板这些流，靠命令字分流。
func (s *Server) Run(ctx context.Context) error {
	opt := channel.Options{
		Hub:     s.cfg.Hub,
		Token:   s.cfg.Token,
		Code:    s.code,
		UDPAddr: s.cfg.UDPAddr,
		Log:     s.log,
	}
	srv, err := channel.NewServer(opt)
	if err != nil {
		return err
	}
	s.log("被控端已启动：识别码 %s，UDP 端口 %d", s.code, srv.Port())
	return srv.Run(ctx, func(t *channel.Tunnel) {
		s.HandleTunnel(ctx, t)
	})
}

// HandleTunnel 在一条已经建立好的通道上对外提供服务。
// 会合服务器进来的通道和「连线码」直连进来的通道走同一套处理，功能完全一样。
func (s *Server) HandleTunnel(ctx context.Context, t *channel.Tunnel) {
	gateway.ServeWith(ctx, t, gateway.Policy{Allow: s.cfg.Allow}, s.extra(), s.log)
}

// extra 远控/文件/剪贴板流的分发（5.0：交给功能模块总线）。
// 每个功能模块独立一格，按配置挂上去；关掉一个功能只是不挂它，不影响别的功能。
func (s *Server) extra() gateway.Extra {
	cfg := s.cfg
	set := feature.Mount(feature.Config{
		RdOn:      cfg.RdOn,
		RdInput:   cfg.RdInput,
		XferOn:    cfg.XferOn,
		ClipOn:    cfg.ClipOn,
		TermOn:    cfg.TermOn,
		XferRoots: cfg.XferRoots,
		Log:       s.log,
	})
	b := set.Bus()
	return func(cmd byte, st io.ReadWriteCloser) bool { return b.Serve(cmd, st) }
}

// Probe 测一次线路质量（不建长连接）：返回通道类型与耗时。
func Probe(ctx context.Context, hub, token, code string) (kind string, elapsed time.Duration, err error) {
	start := time.Now()
	t, err := channel.Dial(ctx, channel.Options{Hub: hub, Token: token, Code: code})
	if err != nil {
		return "", time.Since(start), err
	}
	defer t.Close()
	return t.Kind(), time.Since(start), nil
}
