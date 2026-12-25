//go:build windows

package main

import "syscall"

// setupConsole 把控制台代码页切成 UTF-8，否则 Windows 控制台按 GBK 解释 Go 输出，中文日志变乱码。
func setupConsole() {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	if p := k32.NewProc("SetConsoleOutputCP"); p.Find() == nil {
		_, _, _ = p.Call(65001)
	}
	if p := k32.NewProc("SetConsoleCP"); p.Find() == nil {
		_, _, _ = p.Call(65001)
	}
}
