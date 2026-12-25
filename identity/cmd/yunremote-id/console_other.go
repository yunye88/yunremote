//go:build !windows

package main

// setupConsole 在非 Windows 上无需处理，终端本来就是 UTF-8。
func setupConsole() {}
