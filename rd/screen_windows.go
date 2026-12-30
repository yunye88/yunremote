//go:build windows

package rd

import (
	"fmt"
	"image"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// 截屏走 GDI：GetDC(NULL) 拿屏幕 DC，BitBlt 到内存位图，GetDIBits 取像素。
// 纯 syscall，不引第三方库——这类东西多一个依赖就多一份被杀软误报的机会。
//
// 多显示器：显示器列表用 EnumDisplayMonitors + GetMonitorInfo 枚举，
// 抓第 N 块就按那块的位置和尺寸去 BitBlt，而不是只抓主屏。
//
// 两个坑（5.2.1 修）：
//  1. CAPTUREBLT（0x40000000）在部分机器上被拒，报 "BitBlt 失败: Access is denied"，
//     而且它要走 DWM 合成快照，单帧耗时能到几百毫秒。默认先用纯 SRCCOPY，失败了再自动切
//     CAPTUREBLT 重试，之后记住哪个能用。
//  2. 每帧新建 DC / 位图 / 缓冲区太浪费，改成按尺寸缓存复用。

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

// grabber 复用内存 DC、位图与像素缓冲，避免每帧重建。
type grabber struct {
	mu     sync.Mutex
	hdcMem uintptr
	hbm    uintptr
	old    uintptr
	w, h   int
	buf    []byte
	img    *image.RGBA
	bi     bitmapInfo
}

var gb grabber

const (
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000 // 连分层窗口（部分全屏游戏/播放器）一起抓，慢且可能被拒
)

func (g *grabber) release() {
	if g.hdcMem != 0 {
		if g.old != 0 {
			pSelectObject.Call(g.hdcMem, g.old)
			g.old = 0
		}
		pDeleteDC.Call(g.hdcMem)
		g.hdcMem = 0
	}
	if g.hbm != 0 {
		pDeleteObject.Call(g.hbm)
		g.hbm = 0
	}
	g.w, g.h = 0, 0
	g.buf = nil
	g.img = nil
}

// ensure 按目标尺寸准备好 DC/位图/缓冲。
// 屏幕 DC 每帧现取现还（GetDC 开销很小），缓存它会在锁屏、切换分辨率、DWM 重启后失效，
// 然后 BitBlt 一直报 "The handle is invalid"，整条画面流就再也起不来。
func (g *grabber) ensure(hdcScreen uintptr, w, h int) error {
	if g.hdcMem != 0 && g.w == w && g.h == h {
		return nil
	}
	if g.hdcMem == 0 {
		g.hdcMem, _, _ = pCreateCompatibleDC.Call(hdcScreen)
		if g.hdcMem == 0 {
			return fmt.Errorf("创建内存 DC 失败")
		}
	}
	if g.hbm != 0 {
		if g.old != 0 {
			pSelectObject.Call(g.hdcMem, g.old)
			g.old = 0
		}
		pDeleteObject.Call(g.hbm)
		g.hbm = 0
	}
	g.hbm, _, _ = pCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if g.hbm == 0 {
		return fmt.Errorf("创建位图失败")
	}
	g.old, _, _ = pSelectObject.Call(g.hdcMem, g.hbm)
	g.w, g.h = w, h
	g.buf = make([]byte, w*4*h)
	g.img = image.NewRGBA(image.Rect(0, 0, w, h))
	g.bi = bitmapInfo{}
	g.bi.bmiHeader.biSize = uint32(unsafe.Sizeof(g.bi.bmiHeader))
	g.bi.bmiHeader.biWidth = int32(w)
	g.bi.bmiHeader.biHeight = -int32(h) // 负数 = 从上到下，省一次翻转
	g.bi.bmiHeader.biPlanes = 1
	g.bi.bmiHeader.biBitCount = 32
	g.bi.bmiHeader.biCompression = 0 // BI_RGB
	return nil
}

// grab 抓一块矩形，返回可复用的 RGBA（下一次抓屏会覆盖它，调用方要立刻编码）。
// 失败重试顺序：SRCCOPY → 重建位图再试 → CAPTUREBLT。前两个都不行才用 CAPTUREBLT，
// 因为它要走 DWM 合成快照，单帧能慢到几百毫秒。
func (g *grabber) grab(x, y, w, h int) (*image.RGBA, error) {
	hdcScreen, _, _ := pGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("拿不到屏幕句柄（当前可能不在用户桌面）")
	}
	defer pReleaseDC.Call(0, hdcScreen)

	if err := g.ensure(hdcScreen, w, h); err != nil {
		return nil, err
	}
	blt := func(flags uintptr) (uintptr, error) {
		r, _, e := pBitBlt.Call(g.hdcMem, 0, 0, uintptr(w), uintptr(h),
			hdcScreen, uintptr(x), uintptr(y), flags)
		return r, e
	}
	r, err1 := blt(srcCopy)
	if r == 0 {
		// 可能是位图/内存 DC 脏了：整个重建一次再来
		g.release()
		if e := g.ensure(hdcScreen, w, h); e != nil {
			return nil, e
		}
		r, err1 = blt(srcCopy)
	}
	if r == 0 {
		r2, err2 := blt(srcCopy | captureBlt)
		if r2 == 0 {
			return nil, fmt.Errorf("BitBlt 失败: %v / %v", err1, err2)
		}
	}

	got, _, gerr := pGetDIBits.Call(g.hdcMem, g.hbm, 0, uintptr(h),
		uintptr(unsafe.Pointer(&g.buf[0])), uintptr(unsafe.Pointer(&g.bi)), 0)
	if got == 0 {
		g.release()
		return nil, fmt.Errorf("GetDIBits 失败: %v", gerr)
	}
	// GDI 给的是 BGRA，转成 RGBA（写进复用的 Pix）
	pix := g.img.Pix
	for i := 0; i+3 < len(g.buf); i += 4 {
		pix[i] = g.buf[i+2]
		pix[i+1] = g.buf[i+1]
		pix[i+2] = g.buf[i]
		pix[i+3] = 0xFF
	}
	return g.img, nil
}

// GrabOnce 给外部（单帧截图接口）用的独立抓取：拷一份出来，避免被后续帧覆盖。
func GrabOnce(x, y, w, h int) (*image.RGBA, error) {
	gb.mu.Lock()
	defer gb.mu.Unlock()
	src, err := gb.grab(x, y, w, h)
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst, nil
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
	gb.mu.Lock()
	defer gb.mu.Unlock()
	return gb.grab(x, y, w, h)
}

// PrimarySize 主屏物理像素尺寸，鼠标绝对定位要用它换算。
func PrimarySize() (int, int) {
	w, h := getSystemMetrics(0), getSystemMetrics(1)
	if w <= 0 || h <= 0 {
		w, h = 1920, 1080
	}
	return w, h
}

var (
	pOpenInputDesktop = user32.NewProc("OpenInputDesktop")
	pCloseDesktop     = user32.NewProc("CloseDesktop")
)

// UserDesktopAvailable 当前是否在用户自己的桌面上。
// 锁屏、UAC 安全桌面、切换用户时会回到 false —— 这时候 GDI 抓屏一定失败，
// 日志里说清楚，比让用户对着「截屏失败」猜要好。
func UserDesktopAvailable() bool {
	h, _, _ := pOpenInputDesktop.Call(0, 0, 0x0001) // DESKTOP_READOBJECTS
	if h == 0 {
		return false
	}
	pCloseDesktop.Call(h)
	return true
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

var (
	enumMonitorsCallback uintptr
	monScratch           []Monitor
	monCache             []Monitor
	monCachedAt          time.Time
	monMu                sync.Mutex
)

// monitors 列出所有显示器，按「主屏在前、再按坐标」排好，索引即界面里选的那个号。
//
// 注意：回调只创建一次（NewCallback 不能每次都建，会泄漏），所以回调必须写包级变量，
// 不能用每次调用新建的局部 slice —— 否则第二次调用起回调就往别的地方塞，枚举结果永远为空。
// 结果缓存 5 秒：抓屏每帧都调它，EnumDisplayMonitors 每次要几毫秒。
func monitors() []Monitor {
	monMu.Lock()
	defer monMu.Unlock()
	if len(monCache) > 0 && time.Since(monCachedAt) < 5*time.Second {
		out := make([]Monitor, len(monCache))
		copy(out, monCache)
		return out
	}
	if enumMonitorsCallback == 0 {
		enumMonitorsCallback = syscall.NewCallback(func(hMon, hdc, lprc, data uintptr) uintptr {
			mi := monitorInfoEx{CbSize: monitorInfoFlagLen}
			if r, _, _ := pGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r == 0 {
				return 1 // 继续枚举
			}
			monScratch = append(monScratch, Monitor{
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
	monScratch = monScratch[:0]
	pEnumDisplayMonitors.Call(0, 0, enumMonitorsCallback, 0)

	got := make([]Monitor, len(monScratch))
	copy(got, monScratch)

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
	monCache = got
	monCachedAt = time.Now()
	out := make([]Monitor, len(got))
	copy(out, got)
	return out
}
