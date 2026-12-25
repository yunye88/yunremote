package gateway

import (
	"context"
	"fmt"
	"net"
)

// Forward 把本机某个端口，原样接到对方内网的某个服务上。
//
// 比 SOCKS 更好用的场景：想让飞牛的 5666、家里电脑的 3389、摄像头的 554
// 直接在浏览器/客户端里当本地端口用，又不想让那些软件支持代理。
func Forward(ctx context.Context, listen, target string, dial DialFunc, log func(string, ...any)) error {
	if log == nil {
		log = func(string, ...any) {}
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", listen, err)
	}
	log("端口转发 %s → %s 已就绪", ln.Addr(), target)
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
				return err
			}
		}
		go func(c net.Conn) {
			defer c.Close()
			up, err := dial(ctx, target)
			if err != nil {
				log("转发 %s 失败：%v", target, err)
				return
			}
			defer up.Close()
			log("转发已接通 %s", target)
			pipe(pairConn{c}, pairConn{up})
		}(c)
	}
}
