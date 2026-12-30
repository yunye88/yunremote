package feature

// remote.go —— 远程控制功能模块（画面 + 输入 + 高清媒体）。

import (
	"io"

	"yunremote/core/bus"
	"yunremote/media"
	"yunremote/rd"
)

const (
	priorityRemote = 10
)

func mountRemote(b *bus.Bus, cfg Config) {
	// 开关先落到远控包上：只读/可操作两种模式由它判定
	rd.SetInputAllowed(cfg.RdInput)
	if !cfg.RdOn {
		return
	}
	cfg.Log("远控已允许：对方可以看画面%s",
		map[bool]string{true: "并操作鼠标键盘", false: "（只读，不能操作）"}[cfg.RdInput])
	b.Mount(bus.Module{
		Name:     "远程控制",
		Priority: priorityRemote,
		Handle: func(cmd byte, st io.ReadWriteCloser) bool {
			return rd.Handle(cmd, st, cfg.Log)
		},
	})
	// 5.1：同一条通道上多认一种流——高清画面（被控端 ffmpeg 硬编，fMP4 输出）。
	// 和上面那条并存：浏览器认得了 H.265 就走这条，认不了就回落到 JPEG。
	b.Mount(bus.Module{
		Name:     "高清画面",
		Priority: priorityRemote + 1,
		Handle: func(cmd byte, st io.ReadWriteCloser) bool {
			return media.Handle(cmd, st, cfg.Log)
		},
	})
}
