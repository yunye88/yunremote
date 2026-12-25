//go:build !windows

package rd

import (
	"fmt"
	"image"
)

// 非 Windows 端不做被控：飞牛是台无头服务器，没有桌面可看；
// 以后的 Linux 桌面再补 X11/Wayland 的实现。

func grabScreen(int) (*image.RGBA, error) {
	return nil, fmt.Errorf("这台机器不支持被远控（只有 Windows 桌面端能当被控端）")
}

func monitors() []Monitor {
	return []Monitor{{Index: 0, Name: "none", Label: "无显示器", Primary: true}}
}

func inject(ev Event) {}
