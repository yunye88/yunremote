//go:build windows

package rd

import (
	"runtime"
	"syscall"
	"time"
)

// 远控期间把显示器和系统从「空闲休眠」里按住。
//
// 为什么必须有这个：人一走开，Windows 按电源计划先关屏、再进锁屏，
// 锁屏之后 GDI 就抓不到用户桌面了 —— 手机上看的是锁屏画面，点什么都没反应，
// 用户体感就是「一会儿就掉线、点了没反应」。这里挡的是「自动」锁屏，
// 挡不住用户自己按 Win+L。
var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	pSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
	esContinuous             = uintptr(0x80000000)
	esSystemRequired         = uintptr(0x00000001)
	esDisplayRequired        = uintptr(0x00000002)
)

// KeepAwake 一直按住「不要关屏、不要休眠」，直到返回的函数被调用。
// SetThreadExecutionState 是线程级的，所以固定在一个 OS 线程上循环调用。
func KeepAwake() (stop func()) {
	done := make(chan struct{})
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pSetThreadExecutionState.Call(esContinuous | esDisplayRequired | esSystemRequired)
		close(ready)
		tk := time.NewTicker(30 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-done:
				pSetThreadExecutionState.Call(esContinuous)
				return
			case <-tk.C:
				pSetThreadExecutionState.Call(esContinuous | esDisplayRequired | esSystemRequired)
			}
		}
	}()
	<-ready
	return func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
}
