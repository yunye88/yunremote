//go:build windows

package mesh

// Windows 端的钩子：虚拟网卡由 wintun 驱动提供，内核 exe 同目录必须带 wintun.dll。
// 这里不碰防火墙：Windows 上入站放行由安装器写入的规则负责，且本机默认放行私有网段。

import (
	"fmt"
	"os"
	"path/filepath"
)

// WindowsHook 检查 wintun 驱动是否随包就位。
type WindowsHook struct {
	Logf func(string, ...any)
}

func wintunPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "wintun.dll")
}

// Ready wintun.dll 是否就位。
func (h WindowsHook) Ready() bool {
	p := wintunPath()
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Check Windows 上恒为可用（没有需要维护的放行规则）。
func (h WindowsHook) Check(string) bool { return true }

// Ensure 缺 wintun.dll 时给出明确提示。
func (h WindowsHook) Ensure(string) error {
	if h.Ready() {
		return nil
	}
	return fmt.Errorf("缺少 wintun.dll（应与 easytier-core.exe 放在同一目录），组网无法创建虚拟网卡")
}

// Remove 无可收回。
func (h WindowsHook) Remove(string) {}

// DefaultHook 当前平台的默认钩子。
func DefaultHook(logf func(string, ...any)) Hook { return WindowsHook{Logf: logf} }
