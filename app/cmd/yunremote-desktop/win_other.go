//go:build !windows

package main

import (
	"fmt"
	"os/exec"
)

func setConsole() {}

// noConsole 非 Windows 平台没有控制台窗口可屏蔽，空实现。
func noConsole(c *exec.Cmd) {}

func closeWindow() {}

func openWindow(url string) error {
	if _, err := exec.LookPath("xdg-open"); err == nil {
		return exec.Command("xdg-open", url).Start()
	}
	return fmt.Errorf("没有图形浏览器，请手动访问 %s", url)
}
