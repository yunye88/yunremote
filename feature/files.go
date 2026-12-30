package feature

// files.go —— 文件传输功能模块（浏览 / 下载 / 上传）。

import (
	"io"

	"yunremote/core/bus"
	"yunremote/xfer"
)

const priorityFiles = 10

func mountFiles(b *bus.Bus, cfg Config) {
	if !cfg.XferOn {
		return
	}
	roots := cfg.XferRoots
	if len(roots) == 0 {
		roots = xfer.DefaultRoots()
	}
	cfg.Log("文件传输已允许：可访问 %d 个根目录", len(roots))
	b.Mount(bus.Module{
		Name:     "文件传输",
		Priority: priorityFiles,
		Handle: func(cmd byte, st io.ReadWriteCloser) bool {
			return xfer.Handle(cmd, st, roots, cfg.Log)
		},
	})
}
