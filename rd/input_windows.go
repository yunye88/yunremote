//go:build windows

package rd

import (
	"strings"
	"unsafe"
)

// 输入注入：鼠标用 mouse_event（古老但稳定、字段少不会踩结构体对齐坑），
// 键盘用 SendInput + KEYEVENTF_UNICODE，这样中文、符号都能直接打进去。

var (
	pMouseEvent = user32.NewProc("mouse_event")
	pSendInput  = user32.NewProc("SendInput")
)

const (
	meMove        = 0x0001
	meLeftDown    = 0x0002
	meLeftUp      = 0x0004
	meRightDown   = 0x0008
	meRightUp     = 0x0010
	meMiddleDown  = 0x0020
	meMiddleUp    = 0x0040
	meWheel       = 0x0800
	meAbsolute    = 0x8000
	keyevUnicode  = 0x0004
	keyevKeyUp    = 0x0002
	inputKeyboard = 1
)

func mouse(flags uint32, dx, dy, data uintptr) {
	pMouseEvent.Call(uintptr(flags), dx, dy, data, 0)
}

// keybdInput 与 Win32 的 KEYBDINPUT 布局一致（amd64 下 24 字节）。
type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// sendInputUnicode 用「扫描码 + 不做键盘布局翻译」的方式打一个字符。
// INPUT 结构在 amd64 上是 40 字节：4 字节 type + 4 字节对齐 + 32 字节联合体。
func sendInputUnicode(r rune, up bool) {
	const inputSize = 40
	buf := make([]byte, inputSize)
	*(*uint32)(unsafe.Pointer(&buf[0])) = inputKeyboard
	ki := (*keybdInput)(unsafe.Pointer(&buf[8]))
	ki.wVk = 0
	ki.wScan = uint16(r)
	ki.dwFlags = keyevUnicode
	if up {
		ki.dwFlags |= keyevKeyUp
	}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&buf[0])), inputSize)
}

// sendVirtualKey 打一个虚拟键（Enter / Tab / 方向键等）。
func sendVirtualKey(vk uint16, up bool) {
	const inputSize = 40
	buf := make([]byte, inputSize)
	*(*uint32)(unsafe.Pointer(&buf[0])) = inputKeyboard
	ki := (*keybdInput)(unsafe.Pointer(&buf[8]))
	ki.wVk = vk
	ki.wScan = 0
	ki.dwFlags = 0
	if up {
		ki.dwFlags |= keyevKeyUp
	}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&buf[0])), inputSize)
}

var vkNames = map[string]uint16{
	"enter": 0x0D, "tab": 0x09, "esc": 0x1B, "escape": 0x1B,
	"backspace": 0x08, "delete": 0x2E, "space": 0x20,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"ctrl": 0x11, "control": 0x11, "alt": 0x12, "shift": 0x10, "win": 0x5B,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
	"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
}

func inject(ev Event) {
	switch ev.T {
	case "m":
		mouse(meAbsolute|meMove, uintptr(clamp01(ev.X)*65535), uintptr(clamp01(ev.Y)*65535), 0)
	case "d":
		switch ev.B {
		case 3:
			mouse(meRightDown, 0, 0, 0)
		case 2:
			mouse(meMiddleDown, 0, 0, 0)
		default:
			mouse(meLeftDown, 0, 0, 0)
		}
	case "u":
		switch ev.B {
		case 3:
			mouse(meRightUp, 0, 0, 0)
		case 2:
			mouse(meMiddleUp, 0, 0, 0)
		default:
			mouse(meLeftUp, 0, 0, 0)
		}
	case "w":
		d := ev.D
		if d == 0 {
			d = -120
		}
		mouse(meWheel, 0, 0, uintptr(int32(d)))
	case "k":
		name := strings.ToLower(strings.TrimSpace(ev.K))
		if vk, ok := vkNames[name]; ok {
			sendVirtualKey(vk, false)
			sendVirtualKey(vk, true)
			return
		}
		// 单个字符就按字符打，Shift 之类由字符本身决定
		if len([]rune(ev.K)) == 1 {
			r := []rune(ev.K)[0]
			sendInputUnicode(r, false)
			sendInputUnicode(r, true)
		}
	case "txt":
		for _, r := range ev.S {
			sendInputUnicode(r, false)
			sendInputUnicode(r, true)
		}
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
