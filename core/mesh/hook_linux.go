//go:build linux

package mesh

// 飞牛端（Linux）的放行钩子：只维护一条最小规则 ——
// 允许来自 tun0、目标是本虚拟网段的新连接。其它东西一概不动，也不碰 FORWARD。
//
// 权限：应用以普通用户跑，没有 iptables 权限，所以通过 root 辅助脚本
// /usr/local/sbin/yunremote-net 执行；sudoers 只给这一个脚本免密。

import (
	"os"
	"os/exec"
	"strings"
)

const netHelperPath = "/usr/local/sbin/yunremote-net"

// LinuxHook 防火墙放行钩子。
type LinuxHook struct {
	Logf func(string, ...any)
}

// Ready 辅助脚本是否就位。
func (h LinuxHook) Ready() bool {
	st, err := os.Stat(netHelperPath)
	return err == nil && !st.IsDir()
}

func runNetHelper(action, cidr string) (string, error) {
	cmd := exec.Command("sudo", "-n", netHelperPath, action, cidr)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Check 当前是否已放行。
func (h LinuxHook) Check(cidr string) bool {
	if !h.Ready() {
		cmd := exec.Command("iptables", "-C", "INPUT", "-i", "tun0", "-d", cidr, "-j", "ACCEPT")
		return cmd.Run() == nil
	}
	_, err := runNetHelper("check", cidr)
	return err == nil
}

// Ensure 缺规则就补上。
func (h LinuxHook) Ensure(cidr string) error {
	if h.Check(cidr) {
		return nil
	}
	if !h.Ready() {
		return errNoHelper
	}
	out, err := runNetHelper("up", cidr)
	if err != nil {
		return &HelperError{Action: "up", Out: out, Err: err}
	}
	if h.Logf != nil {
		h.Logf("组网放行规则已添加：tun0 → %s", cidr)
	}
	return nil
}

// Remove 收回规则。
func (h LinuxHook) Remove(cidr string) {
	if !h.Ready() {
		return
	}
	_, _ = runNetHelper("down", cidr)
}

// HelperError 辅助脚本执行失败。
type HelperError struct {
	Action string
	Out    string
	Err    error
}

func (e *HelperError) Error() string {
	if e.Out != "" {
		return "网络放行失败(" + e.Action + "): " + e.Out
	}
	return "网络放行失败(" + e.Action + "): " + e.Err.Error()
}

var errNoHelper = &HelperError{Action: "check", Out: "找不到 " + netHelperPath + "，无法自动放行虚拟网访问"}

// DefaultHook 当前平台的默认钩子。
func DefaultHook(logf func(string, ...any)) Hook { return LinuxHook{Logf: logf} }
