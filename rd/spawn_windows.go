//go:build windows

package rd

import "syscall"

// hideWindow 让 ffmpeg 这类子进程不出黑框：
// HideWindow 关的是控制台窗口本身，CREATE_NO_WINDOW 保证连窗口都不创建，
// 两者一起用才既看不到闪一下、也不会抢焦点。
func hideWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
