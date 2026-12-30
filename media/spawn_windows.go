//go:build windows

package media

// spawn_windows.go —— 起 ffmpeg 子进程的 Windows 细节：不弹黑框、收一段 stderr 好排错。

import (
	"io"
	"net"
	"os/exec"
	"strings"
	"syscall"
)

// hideWindow 编码子进程不弹控制台窗口。
func hideWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

// netPipe 进程内一对管道，本机直出画面用。
func netPipe() (net.Conn, net.Conn) { return net.Pipe() }

// execCmd 带 stderr 尾巴的 ffmpeg 进程。
// Stdout 保留为管道读取端：编码出来的 fMP4 就从这个口出来。
type execCmd struct {
	*exec.Cmd
	stdout    io.ReadCloser
	stderrBuf *strings.Builder
}

// capWriter 只留前 max 字节，防止 ffmpeg 刷日志把内存吃光。
type capWriter struct {
	b   *strings.Builder
	max int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.b.Len() < w.max {
		w.b.Write(p)
	}
	return len(p), nil
}

// newFF 起一个 ffmpeg，stdout 走管道给调用方读。
func newFF(ff string, args []string) (*execCmd, error) {
	c := exec.Command(ff, args...)
	c.SysProcAttr = hideWindow()
	sb := &strings.Builder{}
	c.Stderr = &capWriter{b: sb, max: 16 << 10}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return &execCmd{Cmd: c, stdout: out, stderrBuf: sb}, nil
}
