// MJPEG 兜底路径的编码器：优先用 ffmpeg 的 mjpeg 编码器，拿不到就退回 Go 自带的 image/jpeg。
//
// 为什么值得多挂一个进程（本机实测 1080p 单帧）：
//
//	Go image/jpeg q55   33.7 ms / 39,681 字节
//	Go image/jpeg q85   35.3 ms / 45,431 字节
//	ffmpeg mjpeg q:v 5  14.5 ms / 35,576 字节
//
// 也就是快 2.3 倍、体积还小 10%。批量挂 15 帧/秒时省下来的那半个核挺明显，
// 而且每帧那几十 KB 的分配搬到子进程里，Go 这边的 GC 压力也一起消失。
// 这条兜底路径就是给老手机、弱网、硬件解码不通时用的，编码越省越好。
//
// 为什么走管道而不是链 ffmpeg 的静态库：项目现在靠 CGO_ENABLED=0 一条命令交叉编三平台，
// 链任何 C 库都会毁掉这一点（还得多装一套 C 工具链）。子进程 + 管道是零依赖方案，
// 编出来的还是单个静态 exe，飞牛那边交叉编译也不受影响。
//
// 两个实测出来的坑，都写在这里免得以后有人重踩：
//  1. ffmpeg 从 stdin 读 rawvideo 是「滞后一帧」输出的——喂 1 帧 0 字节出来，喂到第 2 帧
//     才吐出第 1 帧（rawvideo 没有帧分隔标记，解复用器看到下一帧的开头才敢确认上一帧结束）。
//     -flush_packets、-avioflags direct、-blocksize 都改不掉，只有关 stdin 才冲最后一帧。
//     所以这里第一次多写一遍同一帧把它推起来；之后拿到的每帧都是「上一帧」，15 帧下滞后 66 ms。
//  2. 必须有一个常驻的读循环把 stdout 一直读空。管道缓冲只有几十 KB 装不下一帧 JPEG，
//     「写一帧、读一帧」这种同步用法会让 ffmpeg 卡在写输出、我们卡在写输入，两边一起死。
package rd

import (
	"bufio"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ffJPEGMaxBytes 单帧上限：超过就是数据错位了，宁可退回纯 Go 重来。
const ffJPEGMaxBytes = 8 << 20

// frameEncoder 一帧编码器。尺寸或质量一变就得换一个（ffmpeg 的 -s / -q:v 是启动参数）。
type frameEncoder struct {
	w, h, q int
	ff      *ffJPEG // nil = 用 Go 自带的 image/jpeg
}

// newFrameEncoder 按目标尺寸和质量建一个编码器；ffmpeg 找不到就只建纯 Go 那半个。
func newFrameEncoder(w, h, quality int) *frameEncoder {
	e := &frameEncoder{w: w, h: h, q: quality}
	if w > 0 && h > 0 {
		e.ff = startFFJPEG(w, h, quality)
	}
	return e
}

// kind 报告这一路实际用的是谁，给日志看。
func (e *frameEncoder) kind() string {
	if e.ff != nil {
		return "ffmpeg"
	}
	return "Go"
}

// encode 编一帧。ffmpeg 这一路出任何问题（启不来、进程崩了、尺寸对不上、超时）
// 都当场退回纯 Go：画面流断掉的代价远大于编码慢一点。
func (e *frameEncoder) encode(img *image.RGBA) ([]byte, error) {
	if e.ff != nil {
		if jpg, err := e.ff.encode(img); err == nil {
			return jpg, nil
		}
		e.ff.close()
		e.ff = nil
	}
	return encodeJPEG(img, e.q)
}

func (e *frameEncoder) close() {
	if e.ff != nil {
		e.ff.close()
		e.ff = nil
	}
}

// ---- ffmpeg 那一路 ----

type ffJPEG struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	w, h  int
	prime bool          // 第一帧写过没有
	out   chan []byte   // 编码好的 JPEG（容量 2，满了丢旧，远控只关心最新）
	dead  bool
	mu    sync.Mutex
}

func startFFJPEG(w, h, quality int) *ffJPEG {
	bin := ffmpegPath()
	if bin == "" {
		return nil
	}
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pix_fmt", "rgba",
		"-s", strconv.Itoa(w) + "x" + strconv.Itoa(h),
		"-i", "pipe:0",
		"-c:v", "mjpeg", "-q:v", strconv.Itoa(qualityToQV(quality)),
		"-f", "image2pipe", "-flush_packets", "1",
		"pipe:1",
	}
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = hideWindow()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	raw, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	// ffmpeg 的报错没人看也不该把管道堵死，直接丢掉；真出问题时 stdout 会 EOF，那就够判断了。
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil
	}
	f := &ffJPEG{cmd: cmd, in: in, w: w, h: h, out: make(chan []byte, 2)}
	go f.readLoop(bufio.NewReaderSize(raw, 256<<10))
	return f
}

// qualityToQV 把界面上的 20~95 质量换成 ffmpeg 的 -q:v（2 最好、31 最差，反向）。
func qualityToQV(q int) int {
	if q > 95 {
		q = 95
	}
	if q < 20 {
		q = 20
	}
	v := 31 - (q-20)*29/75
	if v < 2 {
		v = 2
	}
	if v > 31 {
		v = 31
	}
	return v
}

// readLoop 常驻排空 stdout：切出完整 JPEG 就往队列里塞，满了丢最旧的。
func (f *ffJPEG) readLoop(br *bufio.Reader) {
	for {
		jpg, err := readJPEGFrom(br)
		if err != nil {
			close(f.out)
			return
		}
		select {
		case f.out <- jpg:
		default:
			// 编码比抓屏快的时候队列会冒出来：丢最旧的一帧，别把延迟越攒越大
			select {
			case <-f.out:
			default:
			}
			select {
			case f.out <- jpg:
			default:
			}
		}
	}
}

func (f *ffJPEG) encode(img *image.RGBA) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dead {
		return nil, fmt.Errorf("编码进程已退出")
	}
	// 第一帧写两遍：第一遍把流水线推起来（见文件头第 1 个坑），第二遍才是要读回的。
	if !f.prime {
		f.prime = true
		if err := f.write(img); err != nil {
			f.dead = true
			return nil, err
		}
	}
	if err := f.write(img); err != nil {
		f.dead = true
		return nil, err
	}
	select {
	case jpg, ok := <-f.out:
		if !ok {
			return nil, fmt.Errorf("编码进程已退出")
		}
		return jpg, nil
	case <-time.After(2 * time.Second):
		// 2 秒还出不了一帧，说明这进程已经不能用了；调用方会退回纯 Go
		return nil, fmt.Errorf("编码超时")
	}
}

// write 把一帧 RGBA 塞进 ffmpeg 的 stdin。
// 抓屏回来的行间距不一定是 4×宽（DIB 会按扫描线对齐），ffmpeg 只认紧凑排列，所以要按行搬。
func (f *ffJPEG) write(img *image.RGBA) error {
	b := img.Bounds()
	if b.Dx() != f.w || b.Dy() != f.h {
		return fmt.Errorf("帧尺寸 %dx%d 与编码器 %dx%d 不符", b.Dx(), b.Dy(), f.w, f.h)
	}
	need := f.w * 4
	if img.Stride == need {
		off := img.PixOffset(b.Min.X, b.Min.Y)
		_, err := f.in.Write(img.Pix[off : off+need*f.h])
		return err
	}
	row := make([]byte, need)
	for y := 0; y < f.h; y++ {
		off := img.PixOffset(b.Min.X, b.Min.Y+y)
		copy(row, img.Pix[off:off+need])
		if _, err := f.in.Write(row); err != nil {
			return err
		}
	}
	return nil
}

// readJPEGFrom 从流里切出一个完整 JPEG。
// JPEG 一定以 FF D8 开头、FF D9 结尾，而数据里的 FF 一律转义成 FF 00，
// 所以扫 FF D9 当帧边界不会撞上假结尾（裸 JPEG 流没有缩略图之类的嵌套结构）。
func readJPEGFrom(br *bufio.Reader) ([]byte, error) {
	buf := make([]byte, 0, 64<<10)
	for { // 对齐到 SOI
		c, err := br.ReadByte()
		if err != nil {
			return nil, err
		}
		if c != 0xFF {
			continue
		}
		c2, err := br.ReadByte()
		if err != nil {
			return nil, err
		}
		if c2 == 0xD8 {
			buf = append(buf, 0xFF, 0xD8)
			break
		}
	}
	prev := byte(0xD8)
	for { // 等 EOI
		c, err := br.ReadByte()
		if err != nil {
			return nil, err
		}
		buf = append(buf, c)
		if prev == 0xFF && c == 0xD9 {
			return buf, nil
		}
		prev = c
		if len(buf) > ffJPEGMaxBytes {
			return nil, fmt.Errorf("单帧超过 %d 字节，数据可能错位", ffJPEGMaxBytes)
		}
	}
}

func (f *ffJPEG) close() {
	f.mu.Lock()
	if f.dead {
		f.mu.Unlock()
		return
	}
	f.dead = true
	f.mu.Unlock()

	_ = f.in.Close() // 关 stdin，ffmpeg 读完就自己收尾
	done := make(chan struct{})
	go func() {
		_ = f.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		if f.cmd.Process != nil {
			_ = f.cmd.Process.Kill()
		}
		<-done
	}
}

// ---- 找一个能用的 ffmpeg ----
//
// 和 media 包的 FFmpegPath 是同一套查找顺序，但这里不能直接引用它：
// media 依赖 rd（它自己那条高清管线要用这里的抓屏与输入注入），rd 再反向依赖 media 就成环了。
// 所以这段小的查找逻辑在底层包里自己留一份。

var ffLookup struct {
	once sync.Once
	path string
}

func ffmpegPath() string {
	ffLookup.once.Do(func() { ffLookup.path = findFFmpeg() })
	return ffLookup.path
}

func findFFmpeg() string {
	if p := strings.TrimSpace(os.Getenv("YUNREMOTE_FFMPEG")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(d, "ffmpeg"), d, filepath.Join(d, "vendor", "ffmpeg"))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, "vendor", "ffmpeg"), filepath.Join(wd, "ffmpeg"))
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}
