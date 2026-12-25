//go:build windows

package main

import (
	"fmt"
	"syscall"
	"time"
)

// setConsole 把控制台切到 UTF-8：中文 Windows 默认 GBK，日志里的中文会变乱码。
func setConsole() {
	k := syscall.NewLazyDLL("kernel32.dll")
	_, _, _ = k.NewProc("SetConsoleOutputCP").Call(65001)
	_, _, _ = k.NewProc("SetConsoleCP").Call(65001)
	fmt.Print("")
}

func nowClock() string { return time.Now().Format("15:04:05") }
