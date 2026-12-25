package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"yunremote/channel"
	"yunremote/clip"
	"yunremote/gateway"
	"yunremote/identity"
	"yunremote/rd"
	"yunremote/xfer"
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
type Client struct {
	opt channel.Options

	mu   sync.Mutex
	tun  *channel.Tunnel
	kind string

	// dialMu 只串行化「建通道」这件事，不和 mu 混用：
	// 建通道要 1~25 秒，如果占着 mu，界面上连状态都读不到（整页卡住）。
	dialMu sync.Mutex
}

// NewClient 用配置造一个客户端。
func NewClient(hub, token, code string, log func(string, ...any)) *Client {
	return &Client{opt: channel.Options{Hub: hub, Token: token, Code: code, Log: log}}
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

// Dial 连到对方内网的 target（"host:port"）。通道断了会自动重连一次。
func (c *Client) Dial(ctx context.Context, target string) (net.Conn, error) {
	t, err := c.Tunnel(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := gateway.DialVia(ctx, t, target)
	if err == nil {
		return conn, nil
	}
	// 可能是通道已经失效：丢掉重连，再试一次
	c.Drop()
	t, err2 := c.Tunnel(ctx)
	if err2 != nil {
		return nil, err
	}
	return gateway.DialVia(ctx, t, target)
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

// extra 远控/文件/剪贴板流的分发：每个开关没打开就不接管，免得对方以为连上了却没反应。
func (s *Server) extra() gateway.Extra {
	rd.SetInputAllowed(s.cfg.RdInput)
	cfg := s.cfg
	roots := cfg.XferRoots
	if len(roots) == 0 {
		roots = xfer.DefaultRoots()
	}
	if cfg.RdOn {
		s.log("远控已允许：对方可以看画面%s", map[bool]string{true: "并操作鼠标键盘", false: "（只读，不能操作）"}[cfg.RdInput])
	}
	if cfg.XferOn {
		s.log("文件传输已允许：可访问 %d 个根目录", len(roots))
	}
	return func(cmd byte, st io.ReadWriteCloser) bool {
		if cfg.RdOn && rd.Handle(cmd, st, s.log) {
			return true
		}
		if cfg.XferOn && xfer.Handle(cmd, st, roots, s.log) {
			return true
		}
		if cfg.ClipOn && clip.Handle(cmd, st, s.log) {
			return true
		}
		return false
	}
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
