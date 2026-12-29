//go:build windows

package identity

import (
	"os/exec"
	"syscall"
)

// hidden 让子进程不弹黑框：PowerShell / wmic 都是控制台程序，
// 默认会先闪一块黑色窗口再消失，桌面端启动时最容易被当成程序出错。
func hidden(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	return c
}
