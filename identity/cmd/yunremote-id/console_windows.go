//go:build windows

package main

import "syscall"

// setupConsole 把控制台输入/输出代码页切成 UTF-8。
// 不切的话，Windows 控制台默认 GBK，Go 输出的中文会变成乱码——用户看到的就是「软件没汉化」。
func setupConsole() {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	if p := k32.NewProc("SetConsoleOutputCP"); p.Find() == nil {
		_, _, _ = p.Call(65001)
	}
	if p := k32.NewProc("SetConsoleCP"); p.Find() == nil {
		_, _, _ = p.Call(65001)
	}
}
