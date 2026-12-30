package rd

// 多显示器：主控端先问「你有哪些屏」，再指定第几块看。
// 以前只抓主屏，副屏上的窗口永远看不到，双屏的人一上手就知道不对。

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"

	"yunremote/channel"
)

// CmdMonitors 显示器列表流。
const CmdMonitors byte = 0x17

// Monitor 一块显示器。
type Monitor struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Label   string `json:"label"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary"`
}

// Monitors 本机显示器清单。给上层（高清画面管线、界面）直接用，不必再走一遍通道。
func Monitors() []Monitor { return monitors() }

// OpenMonitors 主控端：拿对端的显示器列表。
func OpenMonitors(ctx context.Context, tun *channel.Tunnel) ([]Monitor, error) {
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开显示器流失败: %w", err)
	}
	defer st.Close()
	if _, err := st.Write([]byte{protoVer, CmdMonitors}); err != nil {
		return nil, fmt.Errorf("发请求失败: %w", err)
	}
	var hdr [5]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		return nil, fmt.Errorf("读应答失败: %w", err)
	}
	if hdr[0] != 0 {
		return nil, fmt.Errorf("对端没给显示器列表")
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n == 0 || n > 1<<20 {
		return nil, fmt.Errorf("清单长度异常：%d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return nil, fmt.Errorf("读清单失败: %w", err)
	}
	var list []Monitor
	if err := json.Unmarshal(buf, &list); err != nil {
		return nil, fmt.Errorf("清单解析失败: %w", err)
	}
	return list, nil
}

// serveMonitors 被控端：把本机显示器列表回给对方。
func serveMonitors(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	// 客户端只发了两个字节的命令，没有别的请求体；用 bufio 只是为了不阻塞
	_ = bufio.NewReaderSize(st, 512)
	list := monitors()
	raw, err := json.Marshal(list)
	if err != nil {
		raw = []byte("[]")
	}
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(raw)))
	_, _ = st.Write(append([]byte{0}, l[:]...))
	_, _ = st.Write(raw)
	logf(log, "远控：对方查询显示器，共 %d 块", len(list))
}
