//go:build !windows && !linux

package terminal

// spawn_other.go —— 其它平台（macOS 等）暂不支持远程终端，保持仓库可编译。
// 雲远程只做 Windows / Linux / 安卓三端，这里只兜底。

import "os"

func spawn(shell, cwd string, cols, rows int) (*Session, error) {
	return nil, errNoShell
}

func availableShells() []ShellInfo { return nil }

func defaultShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/sh"
}
