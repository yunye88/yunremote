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

// shellCmd 记着外壳进程，主程序退出时把它一起收掉，别留个空窗口在那儿。
var shellCmd *exec.Cmd

// closeWindow 主程序要退了：外壳也跟着退。
func closeWindow() {
	if shellCmd == nil || shellCmd.Process == nil {
		return
	}
	_ = shellCmd.Process.Kill()
	shellCmd = nil
}

// openWindow 打开界面窗口。
//
// 首选自带外壳 ui\YunRemote.UI.exe：Win32 窗体 + WebView2，任务栏、标题、图标都是「雲远程」自己，
// 关窗缩到托盘，看起来就是个桌面程序，不是浏览器。
// 只有当外壳缺失（比如只拷了单个 exe）时才退回 Edge/Chrome 的应用窗口模式。
func openWindow(url string) error {
	self, _ := os.Executable()
	host := filepath.Join(filepath.Dir(self), "ui", "YunRemote.UI.exe")
	if _, err := os.Stat(host); err == nil {
		cmd := exec.Command(host, "--url", url)
		// 只屏蔽控制台，别用 HideWindow：那会带上 STARTF_USESHOWWINDOW=SW_HIDE，
		// WinForms 的第一次 ShowWindow 会照着这个值走，窗口一上来就是隐身的。
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
		shellCmd = cmd
		return cmd.Start()
	}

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
