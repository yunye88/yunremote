package media

// media.go —— 远程桌面的高清画面管线。
//
// 以前远控画面是「截屏 → JPEG → 一帧一帧塞进通道」，能看、但帧率和清晰度被 JPEG 卡死。
// 这里换成被控端直接起 ffmpeg：屏幕抓成一帧，交给显卡编成 H.265 / H.264 / AV1，
// 输出切成 fMP4 分片顺着同一条通道推给主控端，浏览器用 MSE 当普通视频播。
//
//	媒体流：[CmdMedia][JSON 请求\n] → [JSON 应答\n] → 循环 [4B 长度][fMP4 分片]
//
// 好处是编码在硬件里做（nvenc/qsv/amf），被控端 CPU 几乎不动；
// 客户端只要 MediaSource.isTypeSupported 能认这个 codec 就能播。
//
// 兼容没断：原来的 MJPEG 那条路还在，老客户端、没显卡编码器、或者浏览器不支持 H.265 时自动用。

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"yunremote/channel"
	"yunremote/rd"
)

// 流内命令字，接在 [protoVer] 之后。
const (
	protoVer byte = 1
	// CmdMedia 高清画面流（fMP4）。
	CmdMedia byte = 0x13
)

// Request 主控端要的画面参数。
type Request struct {
	Accept   []string `json:"accept,omitempty"` // 可接受的编码，按偏好排序：h265,h264,av1
	Codec    string   `json:"codec,omitempty"`  // 强制某种编码（auto/空=按 Accept 协商）
	FPS      int      `json:"fps,omitempty"`    // 目标捕获帧率，最高 144
	Bitrate  int      `json:"bitrate,omitempty"`// 目标码率 kbps
	MaxWidth int      `json:"maxw,omitempty"`   // 编码最大宽度，0=原分辨率
	Monitor  int      `json:"mon,omitempty"`    // 第几块屏，从 0 起
	Audio    bool     `json:"audio,omitempty"`  // 是否带远程声音
	AudioDev string   `json:"audio_dev,omitempty"`

	// Raw 输出裸流而不是 fMP4 分片：
	//   ""        = fMP4（浏览器 MediaSource 播）
	//   "annexb"  = 裸 H.264 Annex-B，交给手机原生 MediaCodec 硬解
	// 为什么要它：手机上没有 MediaSource，但它有为视频而生的硬解码器；
	// 把 fMP4 拆开喂解码器等于在手机上又实现一遍 MP4 解析，不如直接给 Annex-B。
	Raw string `json:"raw,omitempty"`
}

// rawAnnexB 这次是不是要裸流。
func (r *Request) rawAnnexB() bool { return strings.EqualFold(strings.TrimSpace(r.Raw), "annexb") }

// Reply 被控端答复：协商结果与服务端实际参数。
type Reply struct {
	OK      bool   `json:"ok"`
	Err     string `json:"err,omitempty"`
	Codec   string `json:"codec,omitempty"`
	Encoder string `json:"encoder,omitempty"`
	HW      bool   `json:"hw,omitempty"`
	MIME    string `json:"mime,omitempty"`
	Width   int    `json:"w,omitempty"`
	Height  int    `json:"h,omitempty"`
	FPS     int    `json:"fps,omitempty"`
	Bitrate int    `json:"bitrate,omitempty"`
	Audio   string `json:"audio,omitempty"` // aac / none
	Raw     string `json:"raw,omitempty"`   // annexb 表示这是裸 H.264（不是 fMP4）
}

// normalize 把参数收进合理范围。
func (r *Request) normalize() {
	if r.FPS <= 0 {
		r.FPS = 60
	}
	if r.FPS > 144 {
		r.FPS = 144
	}
	if r.Bitrate <= 0 {
		r.Bitrate = 8000
	}
	if r.Bitrate > 80000 {
		r.Bitrate = 80000
	}
	if r.MaxWidth < 0 {
		r.MaxWidth = 0
	}
	if r.MaxWidth > 7680 {
		r.MaxWidth = 7680
	}
	if len(r.Accept) == 0 {
		r.Accept = []string{"h265", "h264"}
	}
	// 客户端可能把 "h265,h264,av1" 整串塞进一个元素里，这里统一拆开并去重
	var flat []string
	for _, a := range r.Accept {
		for _, p := range strings.Split(a, ",") {
			c := normCodec(p)
			if c == "" {
				continue
			}
			dup := false
			for _, f := range flat {
				if f == c {
					dup = true
					break
				}
			}
			if !dup {
				flat = append(flat, c)
			}
		}
	}
	if len(flat) == 0 {
		flat = []string{"h265", "h264"}
	}
	r.Accept = flat
	r.Codec = normCodec(r.Codec)
}

func normCodec(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return ""
	case "h265", "hevc", "h.265", "hvc1":
		return "h265"
	case "h264", "avc", "h.264", "avc1":
		return "h264"
	case "av1", "av01":
		return "av1"
	}
	return ""
}

// MIME 浏览器 MSE 需要精确的 codecs 串，编错就播不出来。
func MIME(codec string) string {
	switch codec {
	case "h265":
		return `video/mp4; codecs="hvc1.1.6.L123.B0"`
	case "av1":
		return `video/mp4; codecs="av01.0.08M.08"`
	default:
		return `video/mp4; codecs="avc1.640028"`
	}
}

// pick 在双方能力之间挑一个编码：客户端偏好顺序优先，服务端只能给跑得通的。
func pick(req Request, caps Caps) (CodecCap, bool) {
	want := req.Accept
	if req.Codec != "" {
		want = []string{req.Codec}
	}
	for _, w := range want {
		for _, cc := range caps.Codecs {
			if cc.Codec == w && cc.Encoder != "" {
				return CodecCap{Codec: cc.Codec, Encoder: cc.Encoder, HW: cc.HW}, true
			}
		}
	}
	return CodecCap{}, false
}

// ---- 被控端 ----

// Handle 接住高清画面流；返回 true 表示这条流归我管。
func Handle(cmd byte, st io.ReadWriteCloser, log func(string, ...any)) bool {
	if cmd != CmdMedia {
		return false
	}
	go serveMedia(st, log)
	return true
}

func serveMedia(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 4096)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeReply(st, Reply{Err: "画面参数看不懂：" + err.Error()})
		return
	}
	req.normalize()
	if req.rawAnnexB() {
		// 裸流只做 H.264：手机的 MediaCodec 里 avc 支持最普遍，H.265 老机型不一定有，
		// 而这条路本来是给手机用的，所以不走协商、直接钉死。
		req.Codec = "h264"
		req.Accept = []string{"h264"}
	}

	caps := Probe(false)
	if caps.FFmpeg == "" {
		writeReply(st, Reply{Err: "被控端没有可用的 ffmpeg，请用兼容画面"})
		return
	}
	cc, ok := pick(req, caps)
	if !ok {
		writeReply(st, Reply{Err: "被控端没有双方都支持的编码器"})
		return
	}

	mon := pickMonitor(req.Monitor)
	// 要声音但没点名设备时，用本机第一个可抓的（多数机器上是「立体声混音」）
	if req.Audio && req.AudioDev == "" && len(caps.Audio) > 0 {
		req.AudioDev = caps.Audio[0]
	}
	cmd, logbuf, err := startFFmpeg(caps.FFmpeg, req, cc, mon)
	if err != nil {
		writeReply(st, Reply{Err: "启动编码器失败：" + err.Error()})
		logf(log, "远控媒体：启动失败 %v %s", err, trimLog(logbuf.String(), 400))
		return
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	w, h := encodeSize(req, mon)
	rep := Reply{OK: true, Codec: cc.Codec, Encoder: cc.Encoder, HW: cc.HW, MIME: MIME(cc.Codec),
		Width: w, Height: h, FPS: req.FPS, Bitrate: req.Bitrate}
	if req.rawAnnexB() {
		rep.Raw = "annexb"
		rep.MIME = "video/h264"
	}
	if req.Audio && req.AudioDev != "" {
		rep.Audio = "aac"
	} else {
		rep.Audio = "none"
	}
	if err := writeReply(st, rep); err != nil {
		return
	}
	kind := "fMP4"
	if rep.Raw != "" {
		kind = "裸 H.264"
	}
	logf(log, "远控媒体：开始推流 %s/%s %dx%d@%dfps %dkbps 第 %d 块屏（%s）",
		cc.Codec, cc.Encoder, w, h, req.FPS, req.Bitrate, req.Monitor+1, kind)

	// 主控端关页面时，通道那头会读失败；用一条 goroutine 盯住，好及时杀掉 ffmpeg。
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, br)
		close(done)
		_ = cmd.Process.Kill()
	}()

	stdout := cmd.stdout
	buf := make([]byte, 96<<10)
	var sent, bytes int64
	start := time.Now()
	var lenbuf [4]byte
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(lenbuf[:], uint32(n))
			if _, werr := st.Write(lenbuf[:]); werr != nil {
				break
			}
			if _, werr := st.Write(buf[:n]); werr != nil {
				break
			}
			sent++
			bytes += int64(n)
		}
		if rerr != nil {
			break
		}
		select {
		case <-done:
			return
		default:
		}
	}
	if el := time.Since(start).Seconds(); el > 0.5 {
		logf(log, "远控媒体：结束，%d 个分片 / %.1f MB / 平均 %.0f kbps / 错误 %s",
			sent, float64(bytes)/1048576, float64(bytes)*8/1000/el, trimLog(logbuf.String(), 200))
	}
}

func writeReply(w io.Writer, rep Reply) error {
	raw, _ := json.Marshal(rep)
	_, err := w.Write(append(raw, '\n'))
	return err
}

// startFFmpeg 按请求拼参数并起进程。
func startFFmpeg(ff string, req Request, cc CodecCap, mon *rd.Monitor) (*execCmd, *strings.Builder, error) {
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostdin"}

	// 裸 H.264 没有音轨容器，直接忽略音频，避免 ffmpeg 因为「-f h264 不支持音频」退出
	raw := req.rawAnnexB()
	if raw {
		req.Audio = false
	}

	// 输入：屏幕（gdigrab 是设备，必须先声明 -f gdigrab 再给 -i desktop）
	args = append(args, "-f", "gdigrab")
	if mon != nil && (mon.X != 0 || mon.Y != 0 || mon.W > 0) {
		args = append(args, "-offset_x", strconv.Itoa(mon.X), "-offset_y", strconv.Itoa(mon.Y))
		if mon.W > 0 && mon.H > 0 {
			args = append(args, "-video_size", fmt.Sprintf("%dx%d", mon.W, mon.H))
		}
	}
	args = append(args, "-framerate", strconv.Itoa(req.FPS), "-draw_mouse", "1", "-i", "desktop")

	audioOK := false
	if req.Audio && strings.TrimSpace(req.AudioDev) != "" {
		args = append(args, "-f", "dshow", "-i", "audio="+req.AudioDev)
		audioOK = true
	}

	// 画面编码
	br := req.Bitrate
	args = append(args, "-c:v", cc.Encoder)
	switch {
	case strings.HasSuffix(cc.Encoder, "_nvenc"):
		args = append(args, "-preset", "p1", "-tune", "ll", "-rc", "cbr",
			"-b:v", fmt.Sprintf("%dk", br), "-maxrate", fmt.Sprintf("%dk", br),
			"-bufsize", fmt.Sprintf("%dk", br*2), "-zerolatency", "1")
	case strings.HasSuffix(cc.Encoder, "_qsv"):
		args = append(args, "-preset", "veryfast", "-b:v", fmt.Sprintf("%dk", br),
			"-maxrate", fmt.Sprintf("%dk", br), "-low_power", "1")
	case strings.HasSuffix(cc.Encoder, "_amf"):
		args = append(args, "-quality", "speed", "-rc", "cbr", "-b:v", fmt.Sprintf("%dk", br),
			"-maxrate", fmt.Sprintf("%dk", br))
	case strings.Contains(cc.Encoder, "svtav1"):
		args = append(args, "-preset", "10", "-b:v", fmt.Sprintf("%dk", br),
			"-maxrate", fmt.Sprintf("%dk", br), "-bufsize", fmt.Sprintf("%dk", br*2))
	case strings.Contains(cc.Encoder, "libaom"):
		args = append(args, "-cpu-used", "8", "-b:v", fmt.Sprintf("%dk", br))
	case cc.Codec == "h265":
		args = append(args, "-preset", "ultrafast", "-tune", "zerolatency",
			"-b:v", fmt.Sprintf("%dk", br), "-maxrate", fmt.Sprintf("%dk", br),
			"-bufsize", fmt.Sprintf("%dk", br*2))
	default:
		args = append(args, "-preset", "ultrafast", "-tune", "zerolatency",
			"-b:v", fmt.Sprintf("%dk", br), "-maxrate", fmt.Sprintf("%dk", br),
			"-bufsize", fmt.Sprintf("%dk", br*2))
	}

	// 分辨率与像素格式
	if req.MaxWidth > 0 {
		args = append(args, "-vf", fmt.Sprintf("scale=%d:-2:flags=fast_bilinear", req.MaxWidth))
	}
	args = append(args, "-pix_fmt", "yuv420p", "-g", strconv.Itoa(maxInt(req.FPS, 1)))
	if raw {
		// 手机硬解的三个要求：
		//   1. 关键帧要密——一秒一个 IDR，客户端中途接入最多等一秒就出画面，不用重发整条流；
		//   2. 不许 B 帧——B 帧要攒够后续帧才能输出，等于给每一帧都加了一帧的排队延迟；
		//   3. 别用 CBR——远控画面绝大多数时间是静止的，CBR 会把 3 Mbps 一直灌满，
		//      手机走 4G 就是白烧流量。实测同一块静态桌面：CBR 3M 是 342 KB/s，
		//      质量模式（nvenc cq27 / x264 crf26）只有 23~36 KB/s，差了十倍。
		// 各编码器表达这三件事的参数名不一样，写错会直接 Unrecognized option 退出，必须分支。
		g := strconv.Itoa(maxInt(req.FPS, 1))
		if cc.Codec == "h264" {
			args = append(args, "-profile:v", "main")
		}
		switch {
		case strings.HasSuffix(cc.Encoder, "_nvenc"):
			args = append(args, "-rc", "vbr", "-cq", "27", "-b:v", "0",
				"-maxrate", fmt.Sprintf("%dk", br), "-bufsize", fmt.Sprintf("%dk", br*2),
				"-g", g, "-forced-idr", "1", "-bf", "0")
		case strings.HasSuffix(cc.Encoder, "_qsv"):
			args = append(args, "-global_quality", "27", "-g", g)
		case strings.HasSuffix(cc.Encoder, "_amf"):
			args = append(args, "-rc", "vbr_peak", "-qp_i", "26", "-qp_p", "28", "-g", g)
		default: // libx264
			args = append(args, "-crf", "26",
				"-maxrate", fmt.Sprintf("%dk", br), "-bufsize", fmt.Sprintf("%dk", br*2),
				"-g", g, "-keyint_min", g, "-sc_threshold", "0", "-bf", "0")
		}
	}
	if cc.Codec == "h265" {
		args = append(args, "-tag:v", "hvc1")
	}
	if cc.Codec == "av1" {
		args = append(args, "-tag:v", "av01")
	}

	if audioOK {
		args = append(args, "-c:a", "aac", "-b:a", "160k", "-ar", "48000", "-ac", "2")
	}

	// 输出：可增量播放的 fMP4，分片 100ms，方便浏览器边收边播
	if raw {
		// 裸 H.264（Annex-B）：不封装、每包立刻刷出去，
		// 手机拿到就是「SPS/PPS + IDR」打头的连续 NAL，切一切就能直接喂 MediaCodec。
		args = append(args, "-flush_packets", "1", "-f", "h264", "pipe:1")
	} else {
		args = append(args,
			"-movflags", "+frag_keyframe+empty_moov+default_base_moof+omit_tfhd_offset",
			"-frag_duration", "100000",
			"-flush_packets", "1",
			"-f", "mp4", "pipe:1")
	}

	c, err := newFF(ff, args)
	if err != nil {
		return nil, nil, err
	}
	return c, c.stderrBuf, nil
}

func encodeSize(req Request, mon *rd.Monitor) (int, int) {
	w, h := 0, 0
	if mon != nil {
		w, h = mon.W, mon.H
	}
	if w <= 0 || h <= 0 {
		mons := rd.Monitors()
		for _, m := range mons {
			if m.Primary {
				w, h = m.W, m.H
				break
			}
		}
		if w <= 0 && len(mons) > 0 {
			w, h = mons[0].W, mons[0].H
		}
	}
	if w <= 0 {
		return 0, 0
	}
	if req.MaxWidth > 0 && req.MaxWidth < w {
		h = h * req.MaxWidth / w
		w = req.MaxWidth
	}
	// yuv420p 要求偶数
	w &^= 1
	h &^= 1
	return w, h
}

func pickMonitor(idx int) *rd.Monitor {
	mons := rd.Monitors()
	if len(mons) == 0 {
		return nil
	}
	if idx < 0 || idx >= len(mons) {
		idx = 0
	}
	m := mons[idx]
	return &m
}

// ---- 主控端 ----

// Stream 一条高清画面流。
type Stream struct {
	r    io.ReadCloser
	rep  Reply
	tun  *channel.Tunnel
}

// Reply 协商结果（尺寸/编码/是否需要回退）。
func (s *Stream) Reply() Reply { return s.rep }

// Read 读裸的 fMP4 字节（长度前缀已剥掉）。
func (s *Stream) Read(p []byte) (int, error) { return s.r.Read(p) }

// Close 关流。
func (s *Stream) Close() error { return s.r.Close() }

// Open 主控端：经通道向对端要一条高清画面流。
func Open(ctx context.Context, tun *channel.Tunnel, req Request) (*Stream, error) {
	req.normalize()
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开画面流失败: %w", err)
	}
	body, _ := json.Marshal(req)
	if _, err := st.Write(append([]byte{protoVer, CmdMedia}, append(body, '\n')...)); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发送画面参数失败: %w", err)
	}
	br := bufio.NewReaderSize(st, 32<<10)
	line, err := br.ReadBytes('\n')
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("等对端答复失败: %w", err)
	}
	var rep Reply
	if err := json.Unmarshal(line, &rep); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("对端答复解析失败: %w", err)
	}
	if !rep.OK {
		_ = st.Close()
		if rep.Err == "" {
			rep.Err = "对端没能开画面"
		}
		return nil, fmt.Errorf("%s", rep.Err)
	}
	return &Stream{r: &frameReader{br: br, c: st}, rep: rep, tun: tun}, nil
}

// OpenLocal 被控端自己看自己：同一个进程内开一条流，不经通道。
func OpenLocal(ctx context.Context, req Request, log func(string, ...any)) (*Stream, error) {
	near, far := netPipe()
	if !Handle(CmdMedia, far, log) {
		near.Close()
		return nil, fmt.Errorf("本机没打开「允许远程观看」")
	}
	req.normalize()
	body, _ := json.Marshal(req)
	if _, err := near.Write(append(body, '\n')); err != nil {
		near.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(near, 32<<10)
	line, err := br.ReadBytes('\n')
	if err != nil {
		near.Close()
		return nil, fmt.Errorf("本机没答复画面参数: %w", err)
	}
	var rep Reply
	if err := json.Unmarshal(line, &rep); err != nil {
		near.Close()
		return nil, err
	}
	if !rep.OK {
		near.Close()
		return nil, fmt.Errorf("%s", rep.Err)
	}
	return &Stream{r: &frameReader{br: br, c: near}, rep: rep}, nil
}

// frameReader 把 [4B 长度][分片] 剥成连续字节流。
type frameReader struct {
	br *bufio.Reader
	c  io.Closer
	buf []byte
}

func (f *frameReader) Read(p []byte) (int, error) {
	if len(f.buf) == 0 {
		var lb [4]byte
		if _, err := io.ReadFull(f.br, lb[:]); err != nil {
			return 0, err
		}
		n := binary.BigEndian.Uint32(lb[:])
		if n == 0 || n > 4<<20 {
			return 0, fmt.Errorf("分片长度异常：%d", n)
		}
		f.buf = make([]byte, n)
		if _, err := io.ReadFull(f.br, f.buf); err != nil {
			return 0, err
		}
	}
	n := copy(p, f.buf)
	f.buf = f.buf[n:]
	return n, nil
}

func (f *frameReader) Close() error { return f.c.Close() }

func logf(log func(string, ...any), format string, args ...any) {
	if log != nil {
		log(format, args...)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func trimLog(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " | "))
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

var _ = sync.Mutex{}
