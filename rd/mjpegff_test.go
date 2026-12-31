package rd

import (
	"image"
	"os"
	"testing"
	"time"
)

// TestFFJPEGEncoder 验证「MJPEG 兜底路径换成 ffmpeg 编码」这条路：
// 起一个长驻 ffmpeg，喂 10 帧 1080p RGBA，要求每帧都是完整 JPEG，并报出单帧耗时与体积。
// 本机没有 ffmpeg 时跳过（纯 Go 那一路由 encodeJPEG 自己兜底，不需要测）。
func TestFFJPEGEncoder(t *testing.T) {
	if ffmpegPath() == "" {
		t.Skip("本机没有 ffmpeg，跳过")
	}
	const w, h = 1920, 1080
	// 造一帧「像桌面」的图：160×90 的纯色块拼起来，再加几条细线当文字纹理。
	// 别用逐像素随机色——那种图压缩率极差，编码耗时会虚高十几倍，测出来的数字没有意义。
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := y * img.Stride
		by := (y / 90) * 37
		for x := 0; x < w; x++ {
			i := row + x*4
			bx := (x / 160) * 53
			img.Pix[i] = byte(32 + (bx+by)%180)
			img.Pix[i+1] = byte(40 + (bx*3+by)%150)
			img.Pix[i+2] = byte(48 + (bx*7+by*5)%140)
			img.Pix[i+3] = 255
		}
		if y%24 < 2 { // 横着的细线，模拟文字行
			for x := 0; x < w; x++ {
				i := row + x*4
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 230, 232, 236
			}
		}
	}

	enc := newFrameEncoder(w, h, 68)
	defer enc.close()
	if enc.kind() != "ffmpeg" {
		t.Fatalf("没能起 ffmpeg 编码器，实际用 %s", enc.kind())
	}

	const n = 10
	var total time.Duration
	size := 0
	for i := 0; i < n; i++ {
		t0 := time.Now()
		jpg, err := enc.encode(img)
		if err != nil {
			t.Fatalf("第 %d 帧编码失败：%v", i+1, err)
		}
		total += time.Since(t0)
		size = len(jpg)
		if len(jpg) < 4 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
			t.Fatalf("第 %d 帧不是 JPEG 开头：% X", i+1, jpg[:4])
		}
		if jpg[len(jpg)-2] != 0xFF || jpg[len(jpg)-1] != 0xD9 {
			t.Fatalf("第 %d 帧没有 EOI 结尾：% X", i+1, jpg[len(jpg)-4:])
		}
		if i == 0 {
			_ = os.WriteFile("mjpegff_test_out.jpg", jpg, 0o644)
		}
	}
	t.Logf("ffmpeg mjpeg：%.2f ms/帧，%d 字节/帧（%dx%d 质量 68）",
		float64(total.Microseconds())/n/1000, size, w, h)

	// 尺寸对不上时不能崩，要当场退回纯 Go 那一帧
	small := image.NewRGBA(image.Rect(0, 0, 640, 360))
	jpg, err := enc.encode(small)
	if err != nil {
		t.Fatalf("尺寸不符时应当退回纯 Go，却报错：%v", err)
	}
	if len(jpg) == 0 || jpg[0] != 0xFF {
		t.Fatalf("退回纯 Go 的那帧不是 JPEG")
	}
	if enc.kind() != "Go" {
		t.Fatalf("尺寸不符后应当退回纯 Go，实际还是 %s", enc.kind())
	}
	t.Logf("尺寸不符时已退回纯 Go 编码，回退路径正常")
}
