// Package rd 是「远程控制」这一层：把被控端的屏幕压成 JPEG 顺着通道推给主控端，
// 再把主控端的鼠标键盘事件送回去注入。
//
// 为什么不塞一个外部远控客户端：那要多装一个几十 MB 的 exe，还要另配服务器与口令，
// 出问题时分不清是哪一层断的。我们要的东西很小——看得到画面、点得动鼠标，两条 QUIC 流就够：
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
	protoVer  byte = 1
	CmdScreen byte = 0x11
	CmdInput  byte = 0x12
)

// Hello 主控端在第一行发的参数。
type Hello struct {
	Width   int  `json:"w"`             // 期望画面宽度，0 = 原尺寸
	Quality int  `json:"q"`             // JPEG 质量 30~90
	FPS     int  `json:"fps"`           // 目标帧率 1~30
	Adapt   bool `json:"adapt"`         // 3.1：允许被控端按实际链路自动降档（质量/分辨率/帧率）
	Monitor int  `json:"mon,omitempty"` // 看第几块屏（0 起），默认主屏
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
// 3.1：开了 Adapt 之后按实际耗时自动降档，链路慢时先降质量、再降分辨率，恢复后逐级升回去。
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
	// 有人看画面期间按住「不关屏、不休眠」：否则人一走开就自动锁屏，
	// 手机这边立刻变成「点了没反应」，还会因为锁屏抓屏受限而反复断流。
	stopAwake := KeepAwake()
	defer stopAwake()

	// 码率阶梯：0=原设置，1=质量-20，2=质量-20 且宽度 80%，3=质量-25 且宽度 62%（最省）。
	// 升档比降档慢，避免在临界点来回跳。
	ladder := newLadder(h)
	interval := time.Second / time.Duration(h.FPS)
	tk := time.NewTicker(interval)
	defer tk.Stop()

	var sent, bytes int64
	fail := 0
	start := time.Now()
	// 只在画面真的变了才编码发送：远控绝大部分时间是静止画面，
	// 每帧都压都传会把链路占满，一动起来就卡。静止时每 600ms 补一帧保活。
	var prev []byte
	var prevW, prevH int
	var lastSent time.Time
	var lastJPG []byte
	// 编码器跟着「宽度 + 质量」走：Adapt 降档会换尺寸，ffmpeg 那一路是启动参数定尺寸的，得重建进程。
	var enc *frameEncoder
	defer func() {
		if enc != nil {
			enc.close()
		}
	}()
	for {
		begin := time.Now()
		img, grabErr := grabScreen(h.Monitor)
		if grabErr != nil {
			// 抓屏偶发失败（锁屏、UAC 安全桌面、切换虚拟桌面）不该把整条流断掉：
			// 断了手机端只会看到一个 EOF，然后重连、再断。这里一直重试，等桌面回来画面自己接上。
			fail++
			if fail == 1 {
				if UserDesktopAvailable() {
					logf(log, "远控：截屏失败（第 1 次，继续重试）%v", grabErr)
				} else {
					logf(log, "远控：截屏失败（第 1 次，继续重试）%v；此刻不在用户桌面（锁屏 / UAC），Windows 下抓不到画面", grabErr)
				}
			} else if fail%50 == 0 {
				if UserDesktopAvailable() {
					logf(log, "远控：仍在重试截屏（已 %d 秒）%v", fail/10, grabErr)
				} else {
					logf(log, "远控：仍在等桌面解锁（已 %d 秒）", fail/10)
				}
			}
			if fail > 600 { // 约 60 秒：手机端早该自己断了，别把 goroutine 挂在这
				logf(log, "远控：连续 %d 次截屏失败，放弃这条画面流", fail)
				return
			}
			// 抓不到新画面（锁屏 / 切换桌面）时把上一帧当保活帧重发：
			// 手机端读超时是 20 秒，不发东西它就断线重连，看起来就是「一会儿就掉线」。
			if lastJPG != nil && time.Since(lastSent) >= 600*time.Millisecond {
				var lenbuf [4]byte
				binary.BigEndian.PutUint32(lenbuf[:], uint32(len(lastJPG)))
				if _, err := st.Write(lenbuf[:]); err != nil {
					break
				}
				if _, err := st.Write(lastJPG); err != nil {
					break
				}
				lastSent = time.Now()
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		fail = 0
		level := ladder.current()
		frame := scale(img, level.Width)
		if !frameChanged(prev, prevW, prevH, frame) && time.Since(lastSent) < 600*time.Millisecond {
			<-tk.C
			continue
		}
		fw, fh := frame.Bounds().Dx(), frame.Bounds().Dy()
		if enc == nil || enc.w != fw || enc.h != fh || enc.q != level.Quality {
			if enc != nil {
				enc.close()
			}
			enc = newFrameEncoder(fw, fh, level.Quality)
			logf(log, "远控：画面编码器用 %s（%d×%d 质量 %d）", enc.kind(), fw, fh, level.Quality)
		}
		jpg, encErr := enc.encode(frame)
		if encErr != nil {
			logf(log, "远控：编码失败 %v", encErr)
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
		lastJPG = jpg
		if len(prev) != len(frame.Pix) {
			prev = make([]byte, len(frame.Pix))
		}
		copy(prev, frame.Pix)
		prevW, prevH = frame.Bounds().Dx(), frame.Bounds().Dy()
		lastSent = time.Now()

		// 这一帧「抓+压+发」花了多少，和允许的间隔比
		spent := time.Since(begin)
		if h.Adapt {
			if lv, changed, why := ladder.observe(spent, interval); changed {
				interval = time.Second / time.Duration(lv.FPS)
				tk.Reset(interval)
				logf(log, "远控：链路%s，降到第 %d 档（%d 宽 / 质量 %d / %d 帧，%s）",
					why, lv.Index+1, lv.Width, lv.Quality, lv.FPS, spent.Round(time.Millisecond))
			}
		}
		<-tk.C
	}
	el := time.Since(start).Seconds()
	if el > 0 {
		logf(log, "远控：画面结束，共 %d 帧 / %.1f MB / 平均 %.1f 帧每秒", sent, float64(bytes)/1048576, float64(sent)/el)
	}
}

// Level 一档画质。
type Level struct {
	Index   int
	Width   int
	Quality int
	FPS     int
}

// ladder 码率阶梯：按单帧耗时升/降档。
type ladder struct {
	h        Hello
	levels   []Level
	idx      int
	slowRuns int
	fastRuns int
}

func newLadder(h Hello) *ladder {
	w := h.Width
	base := h.Quality
	lv := []Level{
		{Index: 0, Width: w, Quality: base, FPS: h.FPS},
		{Index: 1, Width: w, Quality: clampInt(base-20, 30, 90), FPS: clampInt(h.FPS, 5, 15)},
		{Index: 2, Width: int(float64(w) * 0.8), Quality: clampInt(base-20, 28, 85), FPS: clampInt(h.FPS-2, 5, 12)},
		{Index: 3, Width: int(float64(w) * 0.62), Quality: clampInt(base-25, 25, 80), FPS: clampInt(h.FPS-4, 4, 10)},
	}
	return &ladder{h: h, levels: lv}
}

func (l *ladder) current() Level { return l.levels[l.idx] }

// observe 用一帧的耗时决定要不要换档；返回新档与是否变化。
func (l *ladder) observe(spent, interval time.Duration) (Level, bool, string) {
	if spent > interval*13/10 { // 明显跟不上：连续 3 帧降一档
		l.slowRuns++
		l.fastRuns = 0
		if l.slowRuns >= 3 && l.idx < len(l.levels)-1 {
			l.idx++
			l.slowRuns = 0
			return l.current(), true, "跟不上"
		}
		return l.current(), false, ""
	}
	if spent < interval/2 { // 余量一大截：连续 45 帧才升一档
		l.fastRuns++
		l.slowRuns = 0
		if l.fastRuns >= 45 && l.idx > 0 {
			l.idx--
			l.fastRuns = 0
			return l.current(), true, "有余量"
		}
		return l.current(), false, ""
	}
	l.slowRuns, l.fastRuns = 0, 0
	return l.current(), false, ""
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

// frameChanged 判断这一帧和上一帧有没有肉眼可见的差别。
// 只采样 1/16 的像素、只看 RGB 三个通道：远控里静止画面占绝大多数，
// 每帧都编码发送只是白占带宽，真正动起来反而更卡。
func frameChanged(prev []byte, pw, ph int, cur *image.RGBA) bool {
	b := cur.Bounds()
	cw, ch := b.Dx(), b.Dy()
	if prev == nil || pw != cw || ph != ch {
		return true
	}
	pix := cur.Pix
	stride := cur.Stride
	diff, total := 0, 0
	for y := 0; y < ch; y += 4 {
		row := y * stride
		for x := 0; x < cw; x += 4 {
			i := row + x*4
			j := (y*cw + x) * 4
			total++
			if absDiff(int(pix[i]), int(prev[j])) > 6 ||
				absDiff(int(pix[i+1]), int(prev[j+1])) > 6 ||
				absDiff(int(pix[i+2]), int(prev[j+2])) > 6 {
				diff++
				if diff*1000 > total*8 { // 千分之八的采样点变了，就算画面动了
					return true
				}
			}
		}
	}
	return diff*1000 > total*8
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// scale 等比缩到目标宽度（box 采样，够快也够清楚）。
// 5.2.1：原来的写法在每个像素、每个源行里都算一遍浮点区间，1920→1080 要几十毫秒；
// 改成整数步进 + 预先算好每列覆盖的源区间，纯整数累加，一帧降到几毫秒级。
func scale(src *image.RGBA, targetW int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	if targetW <= 0 || targetW >= sw {
		return src
	}
	tw := targetW
	th := sh * tw / sw
	if th <= 0 {
		th = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))

	type span struct{ a, b int }
	cols := make([]span, tw)
	for x := 0; x < tw; x++ {
		a := x * sw / tw
		bb := (x + 1) * sw / tw
		if bb <= a {
			bb = a + 1
		}
		if bb > sw {
			bb = sw
		}
		cols[x] = span{a, bb}
	}

	for y := 0; y < th; y++ {
		sy0 := y * sh / th
		sy1 := (y + 1) * sh / th
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > sh {
			sy1 = sh
		}
		drow := y * dst.Stride
		for x := 0; x < tw; x++ {
			c := cols[x]
			var r, g, bl, n uint32
			for yy := sy0; yy < sy1; yy++ {
				row := yy * src.Stride
				for xx := c.a; xx < c.b; xx++ {
					i := row + xx*4
					r += uint32(src.Pix[i])
					g += uint32(src.Pix[i+1])
					bl += uint32(src.Pix[i+2])
					n++
				}
			}
			if n == 0 {
				continue
			}
			di := drow + x*4
			dst.Pix[di] = uint8(r / n)
			dst.Pix[di+1] = uint8(g / n)
			dst.Pix[di+2] = uint8(bl / n)
			dst.Pix[di+3] = 0xFF
		}
	}
	return dst
}
