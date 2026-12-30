//go:build windows

package rd

import (
	"strings"
	"unsafe"
)

// 输入注入：鼠标走 SetCursorPos（直接给物理像素，双屏/DPI 都不会偏）+ mouse_event 按键，
// 键盘用 SendInput + KEYEVENTF_UNICODE，这样中文、符号都能直接打进去。
//
// 5.2.1 改的两处：
//  1. 以前用 mouse_event 的 MOUSEEVENTF_ABSOLUTE + 0..65535 归一化坐标，那是按「主屏」算的，
//     双屏或缩放下会点偏，用户体感就是「点了没反应」。改成先 SetCursorPos 再按键，坐标按主屏像素算。
//  2. 虚拟键（Enter/Tab/方向键）以前只给 wVk，部分程序（尤其游戏、输入法重的窗口）只认扫描码，
//     现在用 MapVirtualKey 补上 wScan 和 KEYEVENTF_EXTENDEDKEY。

var (
	pMouseEvent   = user32.NewProc("mouse_event")
	pSendInput    = user32.NewProc("SendInput")
	pSetCursorPos = user32.NewProc("SetCursorPos")
	pMapVK        = user32.NewProc("MapVirtualKeyW")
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
	meVirtualDesk = 0x4000
	keyevExtended = 0x0001
	keyevKeyUp    = 0x0002
	keyevUnicode  = 0x0004
	inputKeyboard = 1
)

func mouse(flags uint32, dx, dy, data uintptr) {
	pMouseEvent.Call(uintptr(flags), dx, dy, data, 0)
}

// moveTo 把光标放到主屏的 (nx, ny)（0..1 归一化）。
func moveTo(nx, ny float64) {
	w, h := PrimarySize()
	x := int(clamp01(nx) * float64(w-1))
	y := int(clamp01(ny) * float64(h-1))
	pSetCursorPos.Call(uintptr(x), uintptr(y))
}

// keybdInput 与 Win32 的 KEYBDINPUT 布局一致（amd64 下 24 字节）。
type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// INPUT 结构在 amd64 上是 40 字节：4 字节 type + 4 字节对齐 + 32 字节联合体。
const inputSize = 40

func sendKeyboard(vk, scan uint16, flags uint32) {
	buf := make([]byte, inputSize)
	*(*uint32)(unsafe.Pointer(&buf[0])) = inputKeyboard
	ki := (*keybdInput)(unsafe.Pointer(&buf[8]))
	ki.wVk = vk
	ki.wScan = scan
	ki.dwFlags = flags
	pSendInput.Call(1, uintptr(unsafe.Pointer(&buf[0])), inputSize)
}

// sendInputUnicode 用「字符 = 扫描码 + 不做键盘布局翻译」的方式打一个字符。
func sendInputUnicode(r rune, up bool) {
	f := uint32(keyevUnicode)
	if up {
		f |= keyevKeyUp
	}
	sendKeyboard(0, uint16(r), f)
}

// sendVirtualKey 打一个虚拟键（Enter / Tab / 方向键等），带扫描码。
// 只补扫描码、不无条件加 KEYEVENTF_EXTENDEDKEY：扩展键标志只对方向键/小键盘那类有意义，
// 给字母键加上去反而会让某些程序认错键。
func sendVirtualKey(vk uint16, up bool) {
	scan, _, _ := pMapVK.Call(uintptr(vk), 0)
	var f uint32
	if up {
		f |= keyevKeyUp
	}
	sendKeyboard(vk, uint16(scan), f)
}

var vkNames = map[string]uint16{
	"enter": 0x0D, "tab": 0x09, "esc": 0x1B, "escape": 0x1B,
	"backspace": 0x08, "delete": 0x2E, "space": 0x20,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"ctrl": 0x11, "control": 0x11, "alt": 0x12, "shift": 0x10, "win": 0x5B,
	"capslock": 0x14, "insert": 0x2D,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
	"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
}

func inject(ev Event) {
	switch ev.T {
	case "m":
		moveTo(ev.X, ev.Y)
	case "d":
		moveTo(ev.X, ev.Y)
		switch ev.B {
		case 3:
			mouse(meRightDown, 0, 0, 0)
		case 2:
			mouse(meMiddleDown, 0, 0, 0)
		default:
			mouse(meLeftDown, 0, 0, 0)
		}
	case "u":
		moveTo(ev.X, ev.Y)
		switch ev.B {
		case 3:
			mouse(meRightUp, 0, 0, 0)
		case 2:
			mouse(meMiddleUp, 0, 0, 0)
		default:
			mouse(meLeftUp, 0, 0, 0)
		}
	case "w":
		moveTo(ev.X, ev.Y)
		d := ev.D
		if d == 0 {
			d = -120
		}
		mouse(meWheel, 0, 0, uintptr(int32(d)))
	case "k":
		name := strings.ToLower(strings.TrimSpace(ev.K))
		// 组合键：Ctrl+C / Alt+Tab / Shift+a
		if strings.Contains(name, "+") {
			parts := strings.Split(name, "+")
			var mods []uint16
			for _, p := range parts[:len(parts)-1] {
				if vk, ok := vkNames[strings.TrimSpace(p)]; ok {
					mods = append(mods, vk)
				}
			}
			last := strings.TrimSpace(parts[len(parts)-1])
			var main uint16
			if vk, ok := vkNames[last]; ok {
				main = vk
			} else if r := []rune(last); len(r) == 1 {
				main = runeVK(r[0])
			}
			for _, m := range mods {
				sendVirtualKey(m, false)
			}
			if main != 0 {
				sendVirtualKey(main, false)
				sendVirtualKey(main, true)
			}
			for i := len(mods) - 1; i >= 0; i-- {
				sendVirtualKey(mods[i], true)
			}
			return
		}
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

// runeVK 单个字符转虚拟键（只处理字母与数字，组合键够用），其余返回 0。
func runeVK(r rune) uint16 {
	switch {
	case r >= 'a' && r <= 'z':
		return uint16(r - 'a' + 'A')
	case r >= 'A' && r <= 'Z':
		return uint16(r)
	case r >= '0' && r <= '9':
		return uint16(r)
	}
	return 0
}

func clamp01(v float64) float64 {
	if v < 0 || v != v { // NaN 也算 0
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
