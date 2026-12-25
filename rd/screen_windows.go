//go:build windows

package rd

import (
	"fmt"
	"image"
	"syscall"
	"unsafe"
)

// 截屏走 GDI：GetDC(NULL) 拿屏幕 DC，BitBlt 到内存位图，GetDIBits 取像素。
// 纯 syscall，不引第三方库——这类东西多一个依赖就多一份被杀软误报的机会。
//
// 多显示器：显示器列表用 EnumDisplayMonitors + GetMonitorInfo 枚举，
// 抓第 N 块就按那块的位置和尺寸去 BitBlt，而不是只抓主屏。

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")

	pGetDC                  = user32.NewProc("GetDC")
	pReleaseDC              = user32.NewProc("ReleaseDC")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pGetDIBits              = gdi32.NewProc("GetDIBits")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pDeleteDC               = gdi32.NewProc("DeleteDC")

	pEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

func getSystemMetrics(idx int) int {
	r, _, _ := pGetSystemMetrics.Call(uintptr(idx))
	return int(int32(r))
}

// grabScreen 抓第 idx 块显示器；idx 越界或枚举失败就退回主屏。
func grabScreen(idx int) (*image.RGBA, error) {
	ms := monitors()
	x, y, w, h := 0, 0, 0, 0
	if idx >= 0 && idx < len(ms) {
		m := ms[idx]
		x, y, w, h = m.X, m.Y, m.W, m.H
	}
	if w <= 0 || h <= 0 {
		w, h = getSystemMetrics(0), getSystemMetrics(1)
		x, y = 0, 0
	}
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("拿不到屏幕尺寸")
	}
	return grabRect(x, y, w, h)
}

// grabRect 抓屏幕坐标里的一块矩形。
func grabRect(x, y, w, h int) (*image.RGBA, error) {
	hdcScreen, _, _ := pGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("拿不到屏幕句柄")
	}
	defer pReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := pCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("创建内存 DC 失败")
	}
	defer pDeleteDC.Call(hdcMem)

	hbm, _, _ := pCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hbm == 0 {
		return nil, fmt.Errorf("创建位图失败")
	}
	defer pDeleteObject.Call(hbm)

	old, _, _ := pSelectObject.Call(hdcMem, hbm)
	defer pSelectObject.Call(hdcMem, old)

	const srccopy = 0x00CC0020
	const captureBlt = 0x40000000 // CAPTUREBLT：连分层窗口（部分全屏游戏/播放器）一起抓
	r, _, err := pBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h),
		hdcScreen, uintptr(x), uintptr(y), srccopy|captureBlt)
	if r == 0 {
		return nil, fmt.Errorf("BitBlt 失败: %v", err)
	}

	bi := bitmapInfo{}
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(h) // 负数 = 从上到下，省一次翻转
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = 0 // BI_RGB

	stride := w * 4
	buf := make([]byte, stride*h)
	got, _, err := pGetDIBits.Call(hdcMem, hbm, 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0)
	if got == 0 {
		return nil, fmt.Errorf("GetDIBits 失败: %v", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// GDI 给的是 BGRA，转成 RGBA
	for i := 0; i+3 < len(buf); i += 4 {
		img.Pix[i] = buf[i+2]
		img.Pix[i+1] = buf[i+1]
		img.Pix[i+2] = buf[i]
		img.Pix[i+3] = 0xFF
	}
	return img, nil
}

// ---- 显示器枚举 ----

type wRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfoEx struct {
	CbSize    uint32
	RcMonitor wRect
	RcWork    wRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

const (
	monitorInfoPrimary = 0x00000001
	monitorInfoFlagLen = uint32(unsafe.Sizeof(monitorInfoEx{}))
)

var enumMonitorsCallback uintptr

// monitors 列出所有显示器，按「主屏在前、再按坐标」排好，索引即界面里选的那个号。
func monitors() []Monitor {
	got := make([]Monitor, 0, 4)
	if enumMonitorsCallback == 0 {
		enumMonitorsCallback = syscall.NewCallback(func(hMon, hdc, lprc, data uintptr) uintptr {
			mi := monitorInfoEx{CbSize: monitorInfoFlagLen}
			if r, _, _ := pGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r == 0 {
				return 1 // 继续枚举
			}
			got = append(got, Monitor{
				Name:    syscall.UTF16ToString(mi.SzDevice[:]),
				X:       int(mi.RcMonitor.Left),
				Y:       int(mi.RcMonitor.Top),
				W:       int(mi.RcMonitor.Right - mi.RcMonitor.Left),
				H:       int(mi.RcMonitor.Bottom - mi.RcMonitor.Top),
				Primary: mi.DwFlags&monitorInfoPrimary != 0,
			})
			return 1
		})
	}
	got = got[:0]
	pEnumDisplayMonitors.Call(0, 0, enumMonitorsCallback, 0)
	// 主屏排第一，其余按 x 坐标从左到右
	for i := 0; i < len(got); i++ {
		if got[i].Primary && i != 0 {
			got[0], got[i] = got[i], got[0]
			break
		}
	}
	if len(got) > 1 {
		rest := got[1:]
		for i := 1; i < len(rest); i++ {
			for j := i; j > 0 && rest[j].X < rest[j-1].X; j-- {
				rest[j], rest[j-1] = rest[j-1], rest[j]
			}
		}
	}
	for i := range got {
		got[i].Index = i
		got[i].Label = fmt.Sprintf("%d · %dx%d", i+1, got[i].W, got[i].H)
		if got[i].Primary {
			got[i].Label += "（主屏）"
		}
	}
	if len(got) == 0 {
		w, h := getSystemMetrics(0), getSystemMetrics(1)
		got = []Monitor{{Index: 0, Name: "主屏", Label: "1 · " + fmt.Sprint(w) + "x" + fmt.Sprint(h), W: w, H: h, Primary: true}}
	}
	return got
}
