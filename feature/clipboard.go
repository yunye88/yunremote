package feature

// clipboard.go —— 剪贴板同步功能模块。

import (
	"io"

	"yunremote/clip"
	"yunremote/core/bus"
)

const priorityClipboard = 20

func mountClipboard(b *bus.Bus, cfg Config) {
	if !cfg.ClipOn {
		return
	}
	b.Mount(bus.Module{
		Name:     "剪贴板",
		Priority: priorityClipboard,
		Handle: func(cmd byte, st io.ReadWriteCloser) bool {
			return clip.Handle(cmd, st, cfg.Log)
		},
	})
}
