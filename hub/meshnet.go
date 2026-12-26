package main

// meshnet.go —— 组网放行（1.0.0 新增）
//
// 为什么需要：飞牛 NAS 自带防火墙默认 INPUT / FORWARD 都是 DROP。组网内核在转发
// 「子网代理」流量时，会由本机在动态端口上接收虚拟网成员发来的连接；目标地址是
// 本机虚拟 IP，因此走的是 INPUT 链。没有放行时的现象非常迷惑人：
// 虚拟网里能 ping 通对端、面板显示组网健康，但访问 192.168.0.60:8899 一直超时。
//
// 做法：只维护一条最小规则 —— 允许来自 tun0、目标是本虚拟网段的新连接。
// 其它任何东西都不动，也不碰 FORWARD（EasyTier 的子网代理不需要 FORWARD）。
//
// 权限：hub 以应用用户（yunremote）运行，没有 iptables 权限，所以通过 root 辅助脚本
// /usr/local/sbin/yunremote-net 执行；sudoers 只给这一个脚本免密。
// 每 30 秒自检一次，系统防火墙被重置后会自动补回。

import (
	"log"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const netHelperPath = "/usr/local/sbin/yunremote-net"

// virtualCIDR 由本机虚拟 IP 推导出网段，例如 10.144.144.1 → 10.144.144.0/24。
func (m *Mesh) virtualCIDR() string {
	m.mu.Lock()
	ipStr := m.cfg.IPv4
	m.mu.Unlock()
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil || ip.To4() == nil {
		return "10.144.144.0/24"
	}
	return (&net.IPNet{IP: ip.To4().Mask(net.CIDRMask(24, 32)), Mask: net.CIDRMask(24, 32)}).String()
}

// netHelperReady 辅助脚本是否就位。
func netHelperReady() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	st, err := os.Stat(netHelperPath)
	return err == nil && !st.IsDir()
}

// runNetHelper 调辅助脚本。参数只允许 up / down / check 加一个网段。
func runNetHelper(action, cidr string) (string, error) {
	cmd := exec.Command("sudo", "-n", netHelperPath, action, cidr)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// peerAccessOK 当前是否已放行虚拟网访问。
func (m *Mesh) peerAccessOK() bool {
	if runtime.GOOS != "linux" {
		return true // 非 Linux 平台不涉及这套
	}
	if !netHelperReady() {
		// 没有辅助脚本时，退化为直接判断（hub 若是 root 跑也能查）
		cmd := exec.Command("iptables", "-C", "INPUT", "-i", "tun0", "-d", m.virtualCIDR(), "-j", "ACCEPT")
		return cmd.Run() == nil
	}
	_, err := runNetHelper("check", m.virtualCIDR())
	return err == nil
}

// ensurePeerAccess 缺规则就补上。返回错误只用于日志，不影响组网本身。
func (m *Mesh) ensurePeerAccess() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	if m.peerAccessOK() {
		return nil
	}
	if !netHelperReady() {
		return errNoHelper
	}
	out, err := runNetHelper("up", m.virtualCIDR())
	if err != nil {
		return &helperError{action: "up", out: out, err: err}
	}
	log.Printf("组网放行规则已添加：tun0 → %s", m.virtualCIDR())
	return nil
}

type helperError struct {
	action string
	out    string
	err    error
}

func (e *helperError) Error() string {
	if e.out != "" {
		return "网络放行失败(" + e.action + "): " + e.out
	}
	return "网络放行失败(" + e.action + "): " + e.err.Error()
}

var errNoHelper = &helperError{action: "check", out: "找不到 " + netHelperPath + "，无法自动放行虚拟网访问"}

// removePeerAccess 停用组网时收回规则，避免留一条没用的放行。
func (m *Mesh) removePeerAccess() {
	if runtime.GOOS != "linux" || !netHelperReady() {
		return
	}
	_, _ = runNetHelper("down", m.virtualCIDR())
}

// markNetChecked 记录一次自检结果，供面板直接读取（避免每次请求都 exec）。
func (m *Mesh) markNetChecked() {
	ok := m.peerAccessOK()
	m.mu.Lock()
	m.netOK = ok
	m.netAt = time.Now()
	m.mu.Unlock()
}

// watchPeerAccess 每 30 秒自检：规则被系统防火墙重置后自动补回。
func (m *Mesh) watchPeerAccess() {
	if runtime.GOOS != "linux" {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		if !m.Running() {
			return
		}
		if err := m.ensurePeerAccess(); err != nil {
			log.Printf("组网放行自检: %v", err)
		}
		m.markNetChecked()
	}
}
