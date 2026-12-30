// Package route 是「雲远程」核心模块的传输选择层。
//
// 5.0 之前，远控/文件/代理默认走会合服务器上的 QUIC 通道（channel.Tunnel）；
// 5.0 起组网是主干，路径选择变成：
//
//	1. 直连：本机已入网时，系统路由会把目标地址交给虚拟网卡（对端子网代理转发）；
//	   未入网时，这一步等价于局域网直连。两种都算「直连」。
//	2. 中继：直连不通时，回落到会合服务器的 QUIC 通道（保留为兜底，不删除）。
//
// 上层功能只调 Dial，不再关心自己跑在哪条路上。
package route

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

// DialFunc 中继拨号（由 app 层注入 channel.Tunnel + gateway.DialVia）。
type DialFunc func(ctx context.Context, target string) (net.Conn, error)

// Router 路径选择器。
type Router struct {
	// MeshRunning 组网是否在跑（true 表示直连优先，且目标可能经虚拟网到达）。
	MeshRunning func() bool
	// Relay 兜底中继；nil 表示没有兜底。
	Relay DialFunc
	// DirectTimeout 直连探测超时，默认 1.2 秒（局域网/虚拟网都很快）。
	DirectTimeout time.Duration
	Log           func(string, ...any)

	mu   sync.Mutex
	last string
}

// Path 最近一次成功的路径（direct / relay），给界面显示。
func (r *Router) Path() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Dial 连到 target（"host:port"）。返回连接与所用路径。
func (r *Router) Dial(ctx context.Context, target string) (net.Conn, error) {
	c, path, err := r.DialPath(ctx, target)
	if err != nil {
		return nil, err
	}
	r.setPath(path)
	return c, nil
}

// DialPath 同 Dial，但把路径一起返回（诊断用）。
func (r *Router) DialPath(ctx context.Context, target string) (net.Conn, string, error) {
	timeout := r.DirectTimeout
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}

	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", target)
	if err == nil {
		return conn, "direct", nil
	}
	firstErr := err

	if r.Relay == nil {
		return nil, "", firstErr
	}
	if r.Log != nil {
		r.Log("直连 %s 失败（%v），改走中继", target, firstErr)
	}
	conn, err = r.Relay(ctx, target)
	if err != nil {
		return nil, "", errors.Join(firstErr, err)
	}
	return conn, "relay", nil
}

func (r *Router) setPath(p string) {
	r.mu.Lock()
	r.last = p
	r.mu.Unlock()
}
