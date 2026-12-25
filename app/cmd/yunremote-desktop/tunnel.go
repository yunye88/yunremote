package main

// 通道选择：所有「对着对端说话」的接口都从这里拿通道，不各自去连。
//
// 优先用连线码直连（它不经过会合服务器，出门在外时是唯一能走通的路），
// 没连上就走会合服务器那条。两者拿到的是同一个 *channel.Tunnel 类型，
// 上层（远控 / 文件 / 剪贴板）完全不用关心走的是哪条。

import (
	"context"

	"yunremote/channel"
)

func (a *App) tun(ctx context.Context) (*channel.Tunnel, error) {
	if a.link != nil {
		if t := a.link.tunnel(); t != nil {
			return t, nil
		}
	}
	return a.client.Tunnel(ctx)
}

// dropTun 通道疑似失效时清掉：直连断了下一次要重新生成连码，会合服务端则自动重拨。
func (a *App) dropTun() {
	if a.link != nil {
		if a.link.tunnel() != nil {
			a.link.fail()
			return
		}
	}
	a.client.Drop()
}
