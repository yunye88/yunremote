package feature

// terminal.go —— 远程终端功能模块（在被控端开一个真 shell）。
//
// 这和远控是两件事：远控给的是「画面 + 键鼠」，终端给的是「命令行」。
// 分开挂有实际意义：只允许看画面、不允许开终端的机器（比如前台演示机），
// 把开关关掉就成，不用连带把远控也关。

import (
	"io"

	"yunremote/core/bus"
	"yunremote/terminal"
)

const priorityTerminal = 15

func mountTerminal(b *bus.Bus, cfg Config) {
	if !cfg.TermOn {
		return
	}
	cfg.Log("远程终端已允许：对方可以开 %d 种 shell", len(terminal.Shells()))
	b.Mount(bus.Module{
		Name:     "远程终端",
		Priority: priorityTerminal,
		Handle: func(cmd byte, st io.ReadWriteCloser) bool {
			return terminal.Handle(cmd, st, cfg.Log)
		},
	})
}
