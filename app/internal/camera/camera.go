// Package camera 把摄像头（RTSP/HTTP-FLV 等 ffmpeg 认识的一切）录到本机磁盘，
// 按固定时长切片，飞牛上落在 /vol1/1000/camera/<摄像头名>/ 下。
//
// 为什么用 ffmpeg 而不是自己解 RTSP：拉流、时间戳、封装全是坑，
// 系统自带 ffmpeg 就调它，进程挂了自动重拉，这段逻辑反而要结实。
package camera

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultRoot 飞牛上的默认录像根目录（/vol1/1000 是管理员用户的主目录，可写）。
const DefaultRoot = "/vol1/1000/camera"

// Config 一路摄像头。
type Config struct {
	Name       string
	URL        string
	Dir        string
	SegmentSec int
}

// Status 给界面看的运行状态。
type Status struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Dir      string `json:"dir"`
	Running  bool   `json:"running"`
	Since    string `json:"since,omitempty"`
	LastErr  string `json:"last_err,omitempty"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	LastFile string `json:"last_file,omitempty"`
}

// Recorder 一路摄像头的录像器。
type Recorder struct {
	cfg Config
	log func(string, ...any)

	mu      sync.Mutex
	running bool
	lastErr string
	since   time.Time
}

// New 造一个录像器。Dir 为空时用 DefaultRoot/名字。
func New(cfg Config, log func(string, ...any)) *Recorder {
	if log == nil {
		log = func(string, ...any) {}
	}
	if cfg.SegmentSec <= 0 {
		cfg.SegmentSec = 300
	}
	if cfg.Dir == "" {
		cfg.Dir = filepath.Join(DefaultRoot, safeName(cfg.Name))
	}
	return &Recorder{cfg: cfg, log: log}
}

// Dir 录像目录。
func (r *Recorder) Dir() string { return r.cfg.Dir }

// Run 常驻：拉起 ffmpeg，挂了就按退避重来，直到 ctx 取消。
func (r *Recorder) Run(ctx context.Context) {
	if strings.TrimSpace(r.cfg.URL) == "" {
		r.setErr("没填摄像头地址")
		return
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		r.setErr("这台机器没装 ffmpeg")
		return
	}
	if err := os.MkdirAll(r.cfg.Dir, 0o770); err != nil {
		r.setErr("建录像目录失败：" + err.Error())
		return
	}
	backoff := 3 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		start := time.Now()
		cmd := exec.CommandContext(ctx, "ffmpeg", args(r.cfg)...)
		cmd.Stdout = nil
		errBuf := &tailBuf{max: 4000}
		cmd.Stderr = errBuf
		r.mu.Lock()
		r.running = true
		r.since = start
		r.lastErr = ""
		r.mu.Unlock()
		r.log("摄像头「%s」开始录像 → %s", r.cfg.Name, r.cfg.Dir)

		err := cmd.Run()

		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" && err != nil {
			msg = err.Error()
		}
		if msg == "" {
			msg = "ffmpeg 退出了"
		}
		r.setErr(lastLine(msg))
		r.log("摄像头「%s」断了：%s（%s 后重试）", r.cfg.Name, lastLine(msg), backoff)
		// 撑过 1 分钟说明只是偶发断流，快速重连；一直秒退就慢慢来
		if time.Since(start) > time.Minute {
			backoff = 3 * time.Second
		} else if backoff < time.Minute {
			backoff *= 2
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (r *Recorder) setErr(s string) {
	r.mu.Lock()
	r.lastErr = s
	r.running = false
	r.mu.Unlock()
}

// Status 当前状态 + 已经录了多少。
func (r *Recorder) Status() Status {
	r.mu.Lock()
	st := Status{
		Name:    r.cfg.Name,
		URL:     maskURL(r.cfg.URL),
		Dir:     r.cfg.Dir,
		Running: r.running,
		LastErr: r.lastErr,
	}
	if r.running && !r.since.IsZero() {
		st.Since = r.since.Format("2006-01-02 15:04:05")
	}
	r.mu.Unlock()
	if clips, err := List(r.cfg.Dir, 1); err == nil && len(clips) > 0 {
		st.LastFile = clips[0].Name
	}
	if clips, err := List(r.cfg.Dir, 100000); err == nil {
		st.Files = len(clips)
		for _, c := range clips {
			st.Bytes += c.Size
		}
	}
	return st
}

func args(c Config) []string {
	a := []string{"-hide_banner", "-loglevel", "warning", "-nostdin"}
	if strings.HasPrefix(strings.ToLower(c.URL), "rtsp") {
		a = append(a, "-rtsp_transport", "tcp")
	}
	a = append(a,
		"-rw_timeout", "10000000", // 10 秒没数据就当断流，别无限挂着
		"-i", c.URL,
		"-c", "copy",
		"-f", "segment",
		"-segment_time", strconv.Itoa(c.SegmentSec),
		"-reset_timestamps", "1",
		"-strftime", "1",
		filepath.Join(c.Dir, "%Y%m%d-%H%M%S.mp4"),
	)
	return a
}

// Clip 一个录像片段。
type Clip struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

// List 列出目录里的录像，新的在前。
func List(dir string, limit int) ([]Clip, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Clip
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".mp4") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Clip{
			Name: e.Name(),
			Path: filepath.Join(dir, e.Name()),
			Size: info.Size(),
			Mod:  info.ModTime().Unix(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mod > out[j].Mod })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func safeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "camera"
	}
	bad := []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|", " "}
	for _, b := range bad {
		s = strings.ReplaceAll(s, b, "_")
	}
	return s
}

// maskURL 打日志/给界面看时把摄像头密码藏掉。
func maskURL(u string) string {
	if i := strings.Index(u, "@"); i > 0 {
		if j := strings.Index(u, "://"); j > 0 && j+3 < i {
			return u[:j+3] + "***@" + u[i+1:]
		}
	}
	return u
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return s
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if len(last) > 220 {
		last = last[:220] + "…"
	}
	return last
}

// tailBuf 只留最后 max 字节的 stderr，够定位断流原因又不占内存。
type tailBuf struct {
	max int
	b   []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string { return string(t.b) }

// Summary 一句话状态，日志用。
func (s Status) Summary() string {
	if s.Running {
		return fmt.Sprintf("录像中，已存 %d 段 / %s", s.Files, humanSize(s.Bytes))
	}
	if s.LastErr != "" {
		return "未在录：" + s.LastErr
	}
	return "未在录"
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
