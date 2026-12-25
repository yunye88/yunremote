//go:build windows

package rd

import (
	"fmt"
	"image"
	"syscall"
	"unsafe"
)

// 截屏走 GDI：GetDC(NULL) 拿整个主屏，BitBlt 到内存位图，GetDIBits 取像素。
// 纯 syscall，不引第三方库——这类东西多一个依赖就多一份被杀软误报的机会。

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

// grabScreen 抓一张主屏。返回的图是 RGBA，可以直接编码。
func grabScreen() (*image.RGBA, error) {
	w := getSystemMetrics(0) // SM_CXSCREEN
	h := getSystemMetrics(1) // SM_CYSCREEN
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("拿不到屏幕尺寸")
	}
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
	r, _, err := pBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, 0, 0, srccopy)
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
