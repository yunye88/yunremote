package terminal

import (
	"fmt"
	"io"
	"sync"
)

// Session 一个跑起来的 shell：字节进出 + 改尺寸 + 收尾。
type Session struct {
	Name string
	Mode string // pty = 真伪终端；pipe = 降级的管道终端
	Note string // 降级原因，给界面看
	In   io.WriteCloser
	Out  io.ReadCloser

	resize func(cols, rows int) error
	wait   func() (int, string)
	kill   func()
	once   sync.Once
}

func (s *Session) Read(p []byte) (int, error)  { return s.Out.Read(p) }
func (s *Session) Write(p []byte) (int, error) { return s.In.Write(p) }

// Resize 改窗口大小；平台不支持时不报错，只是不生效。
func (s *Session) Resize(cols, rows int) error {
	if s.resize == nil {
		return nil
	}
	return s.resize(cols, rows)
}

// Exit 等进程结束，返回退出码与失败原因。
func (s *Session) Exit() (int, string) {
	if s.wait == nil {
		return 0, ""
	}
	return s.wait()
}

// Kill 收掉进程与会话（只做一次）。
func (s *Session) Kill() {
	s.once.Do(func() {
		if s.kill != nil {
			s.kill()
		}
	})
}

// Start 起一个 shell；shell 为空用本机默认的，cwd 为空用当前目录。
func Start(shell, cwd string, cols, rows int) (*Session, error) {
	if shell == "" {
		shell = defaultShell()
	}
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	return spawn(shell, cwdOr(cwd), cols, rows)
}

func cwdOr(cwd string) string {
	if cwd == "" {
		return ""
	}
	return cwd
}

func clampDim(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var errNoShell = fmt.Errorf("这台机器上没有可用的 shell")
