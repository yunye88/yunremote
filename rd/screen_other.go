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

// GrabOnce 单帧截图，非 Windows 端直接报错。
func GrabOnce(x, y, w, h int) (*image.RGBA, error) {
	return nil, fmt.Errorf("这台机器不支持截屏（只有 Windows 桌面端能当被控端）")
}

// PrimarySize 非 Windows 端给个占位值，鼠标注入本来也不可用。
func PrimarySize() (int, int) { return 1920, 1080 }

// UserDesktopAvailable 非 Windows 端没有桌面会话概念，恒为 true。
func UserDesktopAvailable() bool { return true }

func monitors() []Monitor {
	return []Monitor{{Index: 0, Name: "none", Label: "无显示器", Primary: true}}
}

func inject(ev Event) {}
