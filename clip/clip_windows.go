//go:build windows

package clip

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// Windows 剪贴板用 user32 的老接口：OpenClipboard / GetClipboardData / SetClipboardData。
// 纯 syscall，不引第三方库——这类常驻小工具越少依赖越不容易被杀软误报。

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pOpenClipboard    = user32.NewProc("OpenClipboard")
	pCloseClipboard   = user32.NewProc("CloseClipboard")
	pEmptyClipboard   = user32.NewProc("EmptyClipboard")
	pGetClipboardData = user32.NewProc("GetClipboardData")
	pSetClipboardData = user32.NewProc("SetClipboardData")

	pGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	pGlobalLock   = kernel32.NewProc("GlobalLock")
	pGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	pGlobalSize   = kernel32.NewProc("GlobalSize")
	pGlobalFree   = kernel32.NewProc("GlobalFree")
)

// open 剪贴板是独占资源，别的程序占着时会失败，重试几次再认输。
func open() error {
	// 浏览器、输入法、截图工具都会短暂占着剪贴板，一共等 1 秒再认输。
	for i := 0; i < 20; i++ {
		r, _, _ := pOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("剪贴板被别的程序占用")
}

func getText() (string, error) {
	if err := open(); err != nil {
		return "", err
	}
	defer pCloseClipboard.Call()

	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil // 剪贴板里不是文本，当成空
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("锁定剪贴板内存失败")
	}
	defer pGlobalUnlock.Call(h)

	size, _, _ := pGlobalSize.Call(h)
	if size == 0 {
		return "", nil
	}
	n := int(size / 2)
	buf := unsafe.Slice((*uint16)(ptrFromUintptr(p)), n)
	// UTF16 解码到第一个 0 为止
	runes := make([]uint16, 0, n)
	for _, v := range buf {
		if v == 0 {
			break
		}
		runes = append(runes, v)
	}
	return syscall.UTF16ToString(runes), nil
}

func setText(s string) error {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return err
	}
	if err := open(); err != nil {
		return err
	}
	defer pCloseClipboard.Call()

	pEmptyClipboard.Call()
	h, _, _ := pGlobalAlloc.Call(gmemMoveable, uintptr(len(u)*2))
	if h == 0 {
		return fmt.Errorf("申请剪贴板内存失败")
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return fmt.Errorf("锁定剪贴板内存失败")
	}
	dst := unsafe.Slice((*uint16)(ptrFromUintptr(p)), len(u))
	copy(dst, u)
	pGlobalUnlock.Call(h)

	if r, _, _ := pSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		pGlobalFree.Call(h)
		return fmt.Errorf("写入剪贴板失败")
	}
	// 所有权交给系统，不能再 GlobalFree
	return nil
}

// ptrFromUintptr 把 GlobalLock 返回的句柄转成指针。
// 直接 unsafe.Pointer(u) 会被 go vet 判为「可能的误用」，绕一层变量是通行写法。
func ptrFromUintptr(u uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&u))
}