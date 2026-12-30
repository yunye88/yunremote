// Package terminal 是「远程终端」这一层：主控端在被控端开一个真正的 shell，
// 字节流顺着已经建立的同一条通道走，不额外开端口、不用 SSH、不用装额外程序。
//
// 流内协议（一条 QUIC 流 = 一个终端会话）：
//
//	上行（主控 → 被控）：[Hello JSON\n] 然后循环 [1B 类型][4B 长度][内容]
//	下行（被控 → 主控）：循环 [1B 类型][4B 长度][内容]
//
// 类型 0 = 终端字节（双向），1 = 改变窗口大小（主控发），2 = 结束（被控发）。
// 为什么不做成裸字节流：改窗口大小要能和键盘输入区分开，否则 ConPTY 不知道
// 该按哪个尺寸折行，全屏程序（vim、top）会画花。
package terminal

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"yunremote/channel"
)

// 流内命令字，接在 [1B 版本] 之后（和 rd、xfer、media 同一套约定）。
const (
	protoVer byte = 1
	// CmdTerm 终端会话。0x16 避开已用的 0x11~0x15、0x17。
	CmdTerm byte = 0x16
)

// 帧类型。
const (
	FrameData   byte = 0 // 终端字节，双向
	FrameResize byte = 1 // 主控 → 被控：JSON {c,r}
	FrameExit   byte = 2 // 被控 → 主控：JSON {code,msg}
)

// maxFrame 一帧上限，防对端塞超大长度把内存吃光。
const maxFrame = 4 << 20

// Hello 主控端在第一行发的参数。
type Hello struct {
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Shell string `json:"shell,omitempty"` // 留空用被控端默认 shell
	Cwd   string `json:"cwd,omitempty"`   // 起始目录
	Name  string `json:"name,omitempty"`  // 会话显示名，只为日志好看
}

func (h *Hello) normalize() {
	if h.Cols <= 0 || h.Cols > 1000 {
		h.Cols = 100
	}
	if h.Rows <= 0 || h.Rows > 400 {
		h.Rows = 30
	}
	if len(h.Shell) > 260 {
		h.Shell = h.Shell[:260]
	}
	if len(h.Cwd) > 260 {
		h.Cwd = ""
	}
}

// Resize 改窗口大小。
type Resize struct {
	Cols int `json:"c"`
	Rows int `json:"r"`
}

// Exit 会话结束。
type Exit struct {
	Code int    `json:"code"`
	Msg  string `json:"msg,omitempty"`
}

// ShellInfo 一个可选的 shell，给界面列出来让人选。
type ShellInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// ---- 帧读写 ----

func writeFrame(w io.Writer, typ byte, p []byte) error {
	var h [5]byte
	h[0] = typ
	binary.BigEndian.PutUint32(h[1:], uint32(len(p)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	if len(p) == 0 {
		return nil
	}
	_, err := w.Write(p)
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("终端帧过长：%d", n)
	}
	if n == 0 {
		return h[0], nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return h[0], buf, nil
}

// ---- 被控端 ----

// Handle 接管一条终端流；返回 true 表示这条流归我管。
func Handle(cmd byte, st io.ReadWriteCloser, log func(string, ...any)) bool {
	if cmd != CmdTerm {
		return false
	}
	go serveTerm(st, log)
	return true
}

func serveTerm(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 8<<10)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var h Hello
	_ = json.Unmarshal(line, &h)
	h.normalize()

	sh, err := Start(h.Shell, h.Cwd, h.Cols, h.Rows)
	if err != nil {
		_ = writeFrame(st, FrameExit, mustJSON(Exit{Code: -1, Msg: "起不了终端：" + err.Error()}))
		logf(log, "终端：起不了 shell %q（%v）", h.Shell, err)
		return
	}
	logf(log, "终端：对方开了 %s（%dx%d）", sh.Name, h.Cols, h.Rows)

	var wmu sync.Mutex
	send := func(typ byte, p []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		return writeFrame(st, typ, p)
	}

	done := make(chan struct{})
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, rerr := sh.Read(buf)
			if n > 0 {
				if send(FrameData, buf[:n]) != nil {
					return
				}
			}
			if rerr != nil {
				code, msg := sh.Exit()
				_ = send(FrameExit, mustJSON(Exit{Code: code, Msg: msg}))
				logf(log, "终端：%s 已退出（%d %s）", sh.Name, code, msg)
				close(done)
				return
			}
		}
	}()

	for {
		typ, p, rerr := readFrame(br)
		if rerr != nil {
			break
		}
		switch typ {
		case FrameData:
			if _, werr := sh.Write(p); werr != nil {
				logf(log, "终端：写入 shell 失败（%v）", werr)
				sh.Kill()
				return
			}
		case FrameResize:
			var rs Resize
			if json.Unmarshal(p, &rs) == nil && rs.Cols > 0 && rs.Rows > 0 {
				_ = sh.Resize(rs.Cols, rs.Rows)
			}
		case FrameExit:
			sh.Kill()
			return
		}
	}
	// 主控端断开（关窗口、断网）：把 shell 一起收掉，不留幽灵进程
	select {
	case <-done:
	default:
		sh.Kill()
	}
}

func logf(log func(string, ...any), format string, args ...any) {
	if log != nil {
		log(format, args...)
	}
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return []byte(`{}`)
	}
	return raw
}

// ---- 主控端 ----

// Client 一条终端会话的主控侧。
type Client struct {
	st   io.ReadWriteCloser
	mu   sync.Mutex
	Name string
}

// Meta 会话的实际形态，给界面如实显示（伪终端 / 降级管道）。
type Meta struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
	Note string `json:"note,omitempty"`
}

// OpenLocal 本机直连：不经过通道也不经过帧协议，直接拿到会话。
// 本机界面、手机「连这台电脑」都走这条，省一层中转，也能拿到真实的 Meta。
func OpenLocal(h Hello) (*Session, error) {
	h.normalize()
	s, err := Start(h.Shell, h.Cwd, h.Cols, h.Rows)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Open 主控端：开一条终端流。
func Open(ctx context.Context, tun *channel.Tunnel, h Hello) (*Client, error) {
	h.normalize()
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开终端流失败: %w", err)
	}
	body, _ := json.Marshal(h)
	hdr := append([]byte{protoVer, CmdTerm}, append(body, '\n')...)
	if _, err := st.Write(hdr); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发送终端参数失败: %w", err)
	}
	return &Client{st: st, Name: h.Name}, nil
}

// Send 把键盘输入送过去。
func (c *Client) Send(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return writeFrame(c.st, FrameData, p)
}

// Resize 改窗口大小。
func (c *Client) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return writeFrame(c.st, FrameResize, mustJSON(Resize{Cols: cols, Rows: rows}))
}

// Read 读一帧。
func (c *Client) Read() (byte, []byte, error) { return readFrame(c.st) }

// Meta 远端会话形态：走通道时拿不到（对端没说），返回空值由界面显示「对端」。
func (c *Client) Meta() Meta { return Meta{} }

// Close 关掉会话。
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = writeFrame(c.st, FrameExit, nil)
	return c.st.Close()
}

// Shells 被控端可选的 shell 列表。
func Shells() []ShellInfo { return availableShells() }

// DefaultShell 默认 shell 的显示名。
func DefaultShell() string {
	for _, s := range availableShells() {
		return s.Name
	}
	return "shell"
}

// normalizeName 把路径裁成好看的名字（只用日志与界面）。
func normalizeName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if i := strings.LastIndexAny(p, `\/`); i >= 0 && i < len(p)-1 {
		return p[i+1:]
	}
	return p
}
