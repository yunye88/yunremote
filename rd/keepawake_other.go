//go:build !windows

package rd

// KeepAwake 非 Windows 端没有远控，不需要挡锁屏。
func KeepAwake() (stop func()) { return func() {} }
