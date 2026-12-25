// Package rd 是「远程控制」这一层：把被控端的屏幕压成 JPEG 顺着通道推给主控端，
// 再把主控端的鼠标键盘事件送回去注入。
//
// 为什么不直接塞一个 RustDesk 客户端：那是另一个 40MB 的 exe、还有商标与 AGPL 分发问题。
// 我们要的东西很小——看得到画面、点得动鼠标，两条 QUIC 流就够：
//
//	画面流：[CmdScreen][JSON 头\n] → 循环 [4B 长度][JPEG]
//	输入流：[CmdInput][JSON 事件\n] → 循环注入
//
// 坐标一律用 0~1 的归一化值传，主控端窗口多大都不影响落点。
package rd

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"sync/atomic"
	"time"

	"yunremote/channel"
)

// 流内命令字，接在 gateway 的 [1B 版本] 之后。
const (
	// protoVer 必须和 gateway 的流内版本号一致：通道上每条流都以 [版本][命令] 开头。
	protoVer   byte = 1
	CmdScreen byte = 0x11
	CmdInput  byte = 0x12
)

// Hello 主控端在第一行发的参数。
type Hello struct {
	Width   int `json:"w"`       // 期望画面宽度，0 = 原尺寸
	Quality int `json:"q"`       // JPEG 质量 30~90
	FPS     int `json:"fps"`     // 目标帧率 1~30
	Monitor int `json:"mon,omitempty"` // 看第几块屏（0 起），默认主屏
}

func (h *Hello) normalize() {
	if h.Width <= 0 || h.Width > 3840 {
		h.Width = 1280
	}
	if h.Quality < 20 || h.Quality > 95 {
		h.Quality = 55
	}
	if h.FPS < 1 || h.FPS > 30 {
		h.FPS = 12
	}
	if h.Monitor < 0 || h.Monitor > 15 {
		h.Monitor = 0
	}
}

// Event 一条输入事件。
type Event struct {
	T string  `json:"t"`           // m 移动 / d 按下 / u 抬起 / w 滚轮 / k 按键 / txt 文本
	X float64 `json:"x,omitempty"` // 0~1
	Y float64 `json:"y,omitempty"`
	B int     `json:"b,omitempty"` // 1 左 2 中 3 右
	D int     `json:"d,omitempty"` // 滚轮增量，向下为正
	K string  `json:"k,omitempty"` // 键名：Enter / Tab / Ctrl / F5 / a ...
	S string  `json:"s,omitempty"` // 文本
}

var inputAllowed atomic.Bool

// SetInputAllowed 控制是否接受对方注入的鼠标键盘（被控端开关）。
func SetInputAllowed(on bool) { inputAllowed.Store(on) }

// InputAllowed 当前是否允许注入。
func InputAllowed() bool { return inputAllowed.Load() }

// Handle 处理一条远控流；返回 true 表示这条流归我管。
func Handle(cmd byte, st io.ReadWriteCloser, log func(string, ...any)) bool {
	switch cmd {
	case CmdScreen:
		go serveScreen(st, log)
		return true
	case CmdInput:
		go serveInput(st, log)
		return true
	case CmdMonitors:
		go serveMonitors(st, log)
		return true
	}
	return false
}

func logf(log func(string, ...any), format string, args ...any) {
	if log != nil {
		log(format, args...)
	}
}

// serveScreen 被控端：按对方要求的尺寸与帧率持续推帧。
func serveScreen(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 4096)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var h Hello
	_ = json.Unmarshal(line, &h)
	h.normalize()
	logf(log, "远控：对方开始看画面（%d 宽 / %d 质量 / %d 帧 / 第 %d 块屏）", h.Width, h.Quality, h.FPS, h.Monitor+1)

	interval := time.Second / time.Duration(h.FPS)
	tk := time.NewTicker(interval)
	defer tk.Stop()
	var sent, bytes int64
	start := time.Now()
	for {
		img, err := grabScreen(h.Monitor)
		if err != nil {
			logf(log, "远控：截屏失败 %v", err)
			return
		}
		frame := scale(img, h.Width)
		jpg, err := encodeJPEG(frame, h.Quality)
		if err != nil {
			logf(log, "远控：编码失败 %v", err)
			return
		}
		var lenbuf [4]byte
		binary.BigEndian.PutUint32(lenbuf[:], uint32(len(jpg)))
		if _, err := st.Write(lenbuf[:]); err != nil {
			break
		}
		if _, err := st.Write(jpg); err != nil {
			break
		}
		sent++
		bytes += int64(len(jpg))
		<-tk.C
	}
	el := time.Since(start).Seconds()
	if el > 0 {
		logf(log, "远控：画面结束，共 %d 帧 / %.1f MB / 平均 %.1f 帧每秒", sent, float64(bytes)/1048576, float64(sent)/el)
	}
}

// serveInput 被控端：收事件并注入。
func serveInput(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	sc := bufio.NewScanner(st)
	sc.Buffer(make([]byte, 0, 8192), 1<<20)
	warned := false
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if !inputAllowed.Load() {
			if !warned {
				logf(log, "远控：对方想操作本机，但「允许操作」没打开，已忽略")
				warned = true
			}
			continue
		}
		inject(ev)
	}
}

// ---- 主控端 ----

// OpenScreen 主控端：开一条画面流。
func OpenScreen(ctx context.Context, tun *channel.Tunnel, h Hello) (io.ReadCloser, error) {
	h.normalize()
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开画面流失败: %w", err)
	}
	body, _ := json.Marshal(h)
	if _, err := st.Write(append([]byte{protoVer, CmdScreen}, append(body, '\n')...)); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发送画面参数失败: %w", err)
	}
	return st, nil
}

// ReadFrame 读一帧 JPEG。
func ReadFrame(r io.Reader) ([]byte, error) {
	var lenbuf [4]byte
	if _, err := io.ReadFull(r, lenbuf[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lenbuf[:])
	if n == 0 || n > 8<<20 {
		return nil, fmt.Errorf("帧长度异常：%d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// OpenInput 主控端：开一条输入流，返回的 writer 每行一个 Event JSON。
func OpenInput(ctx context.Context, tun *channel.Tunnel) (io.WriteCloser, error) {
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开输入流失败: %w", err)
	}
	if _, err := st.Write([]byte{protoVer, CmdInput}); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发送输入通道失败: %w", err)
	}
	return st, nil
}

// ---- 图像处理 ----

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf byteBuffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.b, nil
}

type byteBuffer struct{ b []byte }

func (w *byteBuffer) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}

// scale 等比缩到目标宽度（box 采样，够快也够清楚）。
func scale(src *image.RGBA, targetW int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	if targetW <= 0 || targetW >= sw {
		return src
	}
	ratio := float64(sw) / float64(targetW)
	tw := targetW
	th := int(float64(sh) / ratio)
	if th <= 0 {
		th = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		sy0 := int(float64(y) * ratio)
		sy1 := int(float64(y+1) * ratio)
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > sh {
			sy1 = sh
		}
		for x := 0; x < tw; x++ {
			sx0 := int(float64(x) * ratio)
			sx1 := int(float64(x+1) * ratio)
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > sw {
				sx1 = sw
			}
			var r, g, bl, a, n uint32
			for yy := sy0; yy < sy1; yy++ {
				row := yy * src.Stride
				for xx := sx0; xx < sx1; xx++ {
					i := row + xx*4
					r += uint32(src.Pix[i])
					g += uint32(src.Pix[i+1])
					bl += uint32(src.Pix[i+2])
					a += uint32(src.Pix[i+3])
					n++
				}
			}
			if n == 0 {
				continue
			}
			di := y*dst.Stride + x*4
			dst.Pix[di] = uint8(r / n)
			dst.Pix[di+1] = uint8(g / n)
			dst.Pix[di+2] = uint8(bl / n)
			dst.Pix[di+3] = uint8(a / n)
		}
	}
	return dst
}
