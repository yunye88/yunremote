//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func setConsole() {
	k := syscall.NewLazyDLL("kernel32.dll")
	_, _, _ = k.NewProc("SetConsoleOutputCP").Call(65001)
	_, _, _ = k.NewProc("SetConsoleCP").Call(65001)
}

// openWindow 用 Edge/Chrome 的应用窗口模式打开界面：没有地址栏、没有标签页，看起来就是个原生程序。
func openWindow(url string) error {
	cands := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`),
	}
	for _, exe := range cands {
		if _, err := os.Stat(exe); err == nil {
			cmd := exec.Command(exe, "--app="+url, "--window-size=1180,800", "--window-position=120,80")
			return cmd.Start()
		}
	}
	// 实在没有 Chromium 内核，退回默认浏览器
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// launchRemote 拉起远控客户端（默认找安装目录里的 RustDesk，其次系统安装的）。
func launchRemote(path string) error {
	cands := []string{}
	if path != "" {
		cands = append(cands, path)
	}
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	cands = append(cands,
		filepath.Join(dir, "rustdesk.exe"),
		filepath.Join(dir, "YunRemote-Remote.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), `RustDesk\rustdesk.exe`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Programs\YunRemote\rustdesk.exe`),
	)
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return exec.Command(c).Start()
		}
	}
	return fmt.Errorf("没找到远控客户端，把 rustdesk.exe 放到安装目录即可")
}
