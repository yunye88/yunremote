package media

// caps.go —— 这台机器能用哪些编码器。
//
// 为什么要真跑一遍：`ffmpeg -encoders` 只说明这个 exe 编进了 nvenc，
// 但驱动老一点（比如 1050 Ti 上的 576.02 驱动只给到 NVENC API 13.0）就会在
// 真正开编码器时甩一句 "Driver does not support the required nvenc API version"。
// 所以每个候选编码器都拿 256×256 的测试图跑 0.2 秒，跑通才算可用。

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// CodecCap 一个可用编码器。
type CodecCap struct {
	Codec   string `json:"codec"`   // h264 / h265 / av1
	Encoder string `json:"encoder"` // h264_nvenc / libx265 ...
	HW      bool   `json:"hw"`      // 硬件编码
}

// CodecCaps 某种编码格式在本机的最优解。
type CodecCaps struct {
	Codec    string     `json:"codec"`
	Encoder  string     `json:"encoder"` // 空表示本机编不了
	HW       bool       `json:"hw"`
	Tried    []string   `json:"tried"`  // 试过但失败的
	All      []CodecCap `json:"all"`    // 所有跑通的
}

// Caps 本机媒体能力。
type Caps struct {
	FFmpeg  string      `json:"ffmpeg"`
	Version string      `json:"version"`
	Codecs  []CodecCaps `json:"codecs"`
	MaxFPS  int         `json:"max_fps"`
	Audio   []string    `json:"audio"`
	Err     string      `json:"err,omitempty"`
}

var (
	codecOrder = []string{"h265", "h264", "av1"}
	// 候选顺序：先 NVIDIA，再 Intel QSV，再 AMD AMF，最后软件编码。
	candidates = map[string][]struct {
		name string
		hw   bool
	}{
		"h264": {{"h264_nvenc", true}, {"h264_qsv", true}, {"h264_amf", true}, {"libx264", false}},
		"h265": {{"hevc_nvenc", true}, {"hevc_qsv", true}, {"hevc_amf", true}, {"libx265", false}},
		"av1":  {{"av1_nvenc", true}, {"av1_qsv", true}, {"av1_amf", true}, {"libsvtav1", false}, {"libaom-av1", false}},
	}
	cacheMu    = make(chan struct{}, 1)
	cachedCaps *Caps
	probedAt   time.Time
)

func init() { cacheMu <- struct{}{} }

// FFmpegPath 找 ffmpeg.exe：环境变量 → 程序同目录 ffmpeg\ → PATH。
func FFmpegPath() string {
	if p := strings.TrimSpace(os.Getenv("YUNREMOTE_FFMPEG")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(d, "ffmpeg"), d, filepath.Join(d, "vendor", "ffmpeg"))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, "vendor", "ffmpeg"), filepath.Join(wd, "ffmpeg"))
	}
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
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

// Probe 探测能力；force=false 时 10 分钟内复用上次结果。
func Probe(force bool) Caps {
	<-cacheMu
	defer func() { cacheMu <- struct{}{} }()
	if !force && cachedCaps != nil && time.Since(probedAt) < 10*time.Minute {
		return *cachedCaps
	}
	c := probe()
	cachedCaps = &c
	probedAt = time.Now()
	return c
}

// ProbeCached 只读缓存，不做探测（界面首屏用，避免卡住）。
func ProbeCached() (Caps, bool) {
	select {
	case <-cacheMu:
		defer func() { cacheMu <- struct{}{} }()
		if cachedCaps != nil {
			return *cachedCaps, true
		}
		return Caps{}, false
	default:
		if cachedCaps != nil {
			return *cachedCaps, true
		}
		return Caps{}, false
	}
}

func probe() Caps {
	c := Caps{MaxFPS: 144}
	ff := FFmpegPath()
	c.FFmpeg = ff
	if ff == "" {
		c.Err = "没找到 ffmpeg，高清模式不可用（仍可使用兼容画面）"
		return c
	}
	out, err := runFF(ff, 5*time.Second, "-hide_banner", "-version")
	if err != nil {
		c.Err = "ffmpeg 跑不起来：" + err.Error()
		return c
	}
	if len(out) > 0 {
		line := strings.SplitN(string(out), "\n", 2)[0]
		c.Version = strings.TrimSpace(line)
	}

	encOut, err := runFF(ff, 8*time.Second, "-hide_banner", "-encoders")
	if err != nil {
		c.Err = "读编码器清单失败：" + err.Error()
		return c
	}
	have := map[string]bool{}
	for _, line := range strings.Split(string(encOut), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.HasPrefix(f[0], "V") {
			have[f[1]] = true
		}
	}

	for _, codec := range codecOrder {
		cc := CodecCaps{Codec: codec}
		for _, cand := range candidates[codec] {
			if !have[cand.name] {
				continue
			}
			if ok, why := tryEnc(ff, cand.name, codec); ok {
				cc.All = append(cc.All, CodecCap{Codec: codec, Encoder: cand.name, HW: cand.hw})
				if cc.Encoder == "" {
					cc.Encoder = cand.name
					cc.HW = cand.hw
				}
			} else {
				cc.Tried = append(cc.Tried, cand.name+"（"+why+"）")
			}
		}
		if cc.Encoder != "" {
			c.Codecs = append(c.Codecs, cc)
		} else if len(cc.Tried) > 0 {
			c.Codecs = append(c.Codecs, cc) // 保留失败原因给界面看
		}
	}
	c.Audio = audioDevices(ff)
	return c
}

func runFF(ff string, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ff, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.SysProcAttr = hideWindow()
	err := cmd.Run()
	return out.Bytes(), err
}

// tryEnc 拿测试图真跑一次编码，返回是否可用与失败原因。
func tryEnc(ff, enc, codec string) (bool, string) {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc2=size=256x256:rate=30", "-t", "0.2",
		"-pix_fmt", "yuv420p", "-c:v", enc}
	switch {
	case strings.HasSuffix(enc, "_nvenc"):
		args = append(args, "-preset", "p1", "-rc", "cbr", "-b:v", "2M")
	case strings.HasSuffix(enc, "_qsv"):
		args = append(args, "-preset", "veryfast", "-b:v", "2M")
	case strings.HasSuffix(enc, "_amf"):
		args = append(args, "-quality", "speed", "-b:v", "2M")
	case strings.Contains(enc, "svtav1"):
		args = append(args, "-preset", "10", "-b:v", "2M")
	case strings.Contains(enc, "libaom"):
		args = append(args, "-cpu-used", "8", "-b:v", "2M")
	default:
		args = append(args, "-preset", "ultrafast", "-crf", "30")
	}
	args = append(args, "-f", "null", "-")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ff, args...)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	cmd.SysProcAttr = hideWindow()
	if err := cmd.Run(); err != nil {
		return false, shortErr(errBuf.String(), err.Error())
	}
	return true, ""
}

// shortErr 把 ffmpeg 报错压成一句能放到界面上的话。
func shortErr(raw, fallback string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.Index(line, "] "); i > 0 {
			line = strings.TrimSpace(line[i+2:])
		}
		if strings.Contains(line, "Driver does not support") || strings.Contains(line, "minimum required") {
			return "驱动太旧，不支持这个编码器"
		}
		if strings.Contains(line, "Cannot load") || strings.Contains(line, "not found") {
			return "驱动或运行库缺失"
		}
		if strings.Contains(line, "Error") || strings.Contains(line, "error") {
			return line
		}
	}
	if fallback != "" {
		return fallback
	}
	return "不可用"
}

// audioDevices 列出可用来抓系统声音的 dshow 输入设备。
func audioDevices(ff string) []string {
	out, err := runFF(ff, 6*time.Second, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	if err != nil && len(out) == 0 {
		return nil
	}
	var list []string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "(audio)") {
			continue
		}
		// 形如：[dshow @ 0000] "立体声混音 (Realtek(R) Audio)" (audio)
		if i := strings.Index(line, `"`); i >= 0 {
			rest := line[i+1:]
			if j := strings.LastIndex(rest, `"`); j > 0 {
				list = append(list, rest[:j])
			}
		}
	}
	return list
}

// describe 给日志用。
func (c Caps) describe() string {
	raw, _ := json.Marshal(c)
	return string(raw)
}
