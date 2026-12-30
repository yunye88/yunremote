//go:build !linux && !windows

package mesh

// 其它平台（开发机、macOS）不做任何放行处理。

// OtherHook 空实现。
type OtherHook struct{}

func (OtherHook) Ready() bool         { return true }
func (OtherHook) Check(string) bool   { return true }
func (OtherHook) Ensure(string) error { return nil }
func (OtherHook) Remove(string)       {}

// DefaultHook 当前平台的默认钩子。
func DefaultHook(func(string, ...any)) Hook { return OtherHook{} }
