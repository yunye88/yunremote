package main

// 日志落盘：程序已经没有控制台窗口了（双击不会再弹黑框），
// 出问题要能查，所以每天用到的这份日志跟着写进用户目录。
//
//	%LOCALAPPDATA%\YunRemote\logs\desktop.log（超过 2 MB 自动滚一份 .1）

import (
	"os"
	"path/filepath"
	"sync"
)

var logOnce sync.Once
var logFile *os.File

func logPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "YunRemote", "logs", "desktop.log")
}

func appendLogFile(line string) {
	logOnce.Do(func() {
		p := logPath()
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if st, err := os.Stat(p); err == nil && st.Size() > 2<<20 {
			_ = os.Rename(p, p+".1")
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			logFile = f
		}
	})
	if logFile == nil {
		return
	}
	_, _ = logFile.WriteString(line + "\n")
}
