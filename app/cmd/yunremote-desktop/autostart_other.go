//go:build !windows

package main

// 非 Windows 平台没有 HKCU 这个概念，自启由系统的 systemd / launchd 管，
// 这里只把接口留出来，不让上层分平台写代码。

func applyAutoStart(on bool) error { return nil }

func autoStartRegistered() bool { return false }
