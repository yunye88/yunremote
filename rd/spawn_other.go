//go:build !windows

package rd

import "syscall"

// hideWindow 在非 Windows 上没有「隐藏控制台」这回事，子进程照常继承终端即可。
func hideWindow() *syscall.SysProcAttr { return nil }
