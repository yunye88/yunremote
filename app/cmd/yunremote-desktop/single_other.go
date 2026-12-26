//go:build !windows

package main

// 非 Windows 没有互斥量这回事，交给端口探测兜底。
func singleInstance(name string) bool { return true }
