//go:build !windows

package media

// spawn_other.go —— 非 Windows 平台：媒体管线只在被控的 Windows 端有意义，
// 这里给出空实现，保证仓库在 Linux/macOS 上照样能编译（飞牛节点不需要它）。

import (
	"errors"
	"io"
	"net"
	"os/exec"
	"strings"
	"syscall"
)

func hideWindow() *syscall.SysProcAttr { return nil }

func netPipe() (net.Conn, net.Conn) { return net.Pipe() }

type execCmd struct {
	*exec.Cmd
	stdout    io.ReadCloser
	stderrBuf *strings.Builder
}

var errUnsupported = errors.New("这台机器不是 Windows，高清画面不可用")

func newFF(ff string, args []string) (*execCmd, error) { return nil, errUnsupported }
