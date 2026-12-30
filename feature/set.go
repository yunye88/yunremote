// Package feature 是「雲远程」的功能模块层。
//
// 5.0 的分层：
//
//	UI 层（桌面窗口 / 安卓原生页 / 飞牛管理台）
//	     ↓ 只发指令、只读状态
//	核心模块（core：组网 + 路径选择 + 账号准入）
//	     ↓ 建立连接、把流交给总线
//	功能模块（本包：远控 / 文件 / 剪贴板 / 代理）
//
// 每个功能独立成一格，按配置挂到核心模块的总线上；关掉一个功能只是不挂它，
// 不影响组网，也不影响别的功能。
package feature

import (
	"yunremote/core/bus"
)

// Config 该挂哪些功能、各自的范围。
type Config struct {
	RdOn      bool     // 允许对方看本机画面
	RdInput   bool     // 允许对方操作鼠标键盘
	XferOn    bool     // 允许对方浏览/下载/上传文件
	ClipOn    bool     // 允许对方读写本机剪贴板
	TermOn    bool     // 允许对方在本机开终端（5.2）
	XferRoots []string // 允许访问的根目录，空则用默认
	Log       func(string, ...any)
}

// Set 一次装配的结果。
type Set struct {
	cfg Config
	bus *bus.Bus
}

// Mount 按配置装配功能模块，返回核心模块可以直接使用的总线。
func Mount(cfg Config) *Set {
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	b := bus.New()
	s := &Set{cfg: cfg, bus: b}
	mountRemote(b, cfg)
	mountTerminal(b, cfg)
	mountFiles(b, cfg)
	mountClipboard(b, cfg)
	return s
}

// Bus 核心模块用的功能总线。
func (s *Set) Bus() *bus.Bus { return s.bus }

// Enabled 已挂载的功能名，给诊断与界面显示。
func (s *Set) Enabled() []string { return s.bus.Names() }
