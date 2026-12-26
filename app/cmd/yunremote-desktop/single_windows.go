//go:build windows

package main

// 单实例：双击第二次不该再起一套服务。
//
// 端口探测只能挡住「同端口」的情况，而且探测失败时控制台会刷一堆
// “Only one usage of each socket address”，用户看着像报错。这里先用
// 命名互斥量把门守住，抢不到就直接把已有窗口叫出来，自己安静退出。

import (
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
)

const errorAlreadyExists = 183

// keepMutex 句柄要留着，进程活着期间不能关。
var keepMutex syscall.Handle

// singleInstance 第一个实例返回 true；已有实例返回 false。
func singleInstance(name string) bool {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return true
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return true // 建不出来就当单实例放行，别把用户挡在门外
	}
	if callErr == syscall.Errno(errorAlreadyExists) {
		syscall.CloseHandle(syscall.Handle(h))
		return false
	}
	keepMutex = syscall.Handle(h)
	return true
}
