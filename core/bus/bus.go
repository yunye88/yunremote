// Package bus 是核心模块的「功能挂载点」。
//
// 5.0 的分层里，核心模块负责把连接建立起来（组网 + 路径选择），
// 具体业务（远控、文件、剪贴板、代理）作为独立功能模块挂到这条连接上：
// 每条进来/出去的流按命令字交给对应模块处理。
//
// 这样新增功能只是往总线上挂一个处理器，不需要动核心，也不需要动界面。
package bus

import (
	"io"
	"sort"
	"sync"
)

// Handler 处理一条流；返回 true 表示已接管。
type Handler func(cmd byte, st io.ReadWriteCloser) bool

// Module 一个挂载的功能模块。
type Module struct {
	// Name 模块名（诊断与日志用）。
	Name string
	// Priority 越小越先问。文件/远控放 10，剪贴板放 20。
	Priority int
	// Handle 处理流。
	Handle Handler
}

// Bus 功能总线。
type Bus struct {
	mu    sync.RWMutex
	mods  []Module
	names []string
}

// New 建一条空总线。
func New() *Bus { return &Bus{} }

// Mount 挂载一个模块；同名模块会被替换（重复装配不会叠加）。
func (b *Bus) Mount(m Module) {
	if m.Handle == nil || m.Name == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.mods {
		if b.mods[i].Name == m.Name {
			b.mods[i] = m
			return
		}
	}
	b.mods = append(b.mods, m)
	sort.SliceStable(b.mods, func(i, j int) bool { return b.mods[i].Priority < b.mods[j].Priority })
	b.names = nil
}

// Names 已挂载模块名（按优先级）。
func (b *Bus) Names() []string {
	b.mu.RLock()
	if b.names != nil {
		out := make([]string, len(b.names))
		copy(out, b.names)
		b.mu.RUnlock()
		return out
	}
	b.mu.RUnlock()

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.names == nil {
		b.names = make([]string, 0, len(b.mods))
		for _, m := range b.mods {
			b.names = append(b.names, m.Name)
		}
	}
	out := make([]string, len(b.names))
	copy(out, b.names)
	return out
}

// Serve 按优先级把一条流交给各模块，第一个接管的胜出。
func (b *Bus) Serve(cmd byte, st io.ReadWriteCloser) bool {
	b.mu.RLock()
	mods := append([]Module(nil), b.mods...)
	b.mu.RUnlock()
	for _, m := range mods {
		if m.Handle(cmd, st) {
			return true
		}
	}
	return false
}

// Len 已挂载模块数量。
func (b *Bus) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.mods)
}
