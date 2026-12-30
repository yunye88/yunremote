package mesh

// Hook 平台钩子：把「组网跑起来之后还要做什么」从核心逻辑里剥出来。
//
// 飞牛端要做的是防火墙放行（NAS 默认 INPUT DROP，不放行会出现「ping 得通但访问超时」）；
// Windows 端要做的是确认 wintun 驱动可用；Android 端由 VpnService 自己接管，无需处理。
type Hook interface {
	// Ready 平台辅助是否就位（飞牛：放行脚本；Windows：wintun.dll）。
	Ready() bool
	// Check 当前虚拟网访问是否已经放行/可用。
	Check(cidr string) bool
	// Ensure 缺什么补什么，失败只记日志，不影响组网本身。
	Ensure(cidr string) error
	// Remove 停用组网时收尾。
	Remove(cidr string)
}

// NopHook 什么都不做的钩子，给 Android 与开发机用。
type NopHook struct{}

func (NopHook) Ready() bool             { return false }
func (NopHook) Check(string) bool       { return true }
func (NopHook) Ensure(string) error     { return nil }
func (NopHook) Remove(string)           {}
