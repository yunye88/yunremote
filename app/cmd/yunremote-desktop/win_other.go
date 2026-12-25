//go:build !windows

package main

import (
	"fmt"
	"os/exec"
)

func setConsole() {}

func closeWindow() {}

func openWindow(url string) error {
	if _, err := exec.LookPath("xdg-open"); err == nil {
		return exec.Command("xdg-open", url).Start()
	}
	return fmt.Errorf("没有图形浏览器，请手动访问 %s", url)
}

func launchRemote(path string) error {
	if path == "" {
		return fmt.Errorf("还没配置远控客户端路径")
	}
	return exec.Command(path).Start()
}
