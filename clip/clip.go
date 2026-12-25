// Package clip 是「剪贴板互传」：把一段文本从一台机器搬到另一台，
// 走同一条通道，不开额外端口。
//
//	[0x16][JSON 请求\n] → [1B 状态][4B 长度][文本]
//
// 只搬纯文本。图片、文件这类剪贴板内容体积大、格式各异，
// 真需要搬文件请走「文件」页，那边有断点保护也更快。
package clip

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"

	"yunremote/channel"
)

const (
	protoVer byte = 1
	CmdClip  byte = 0x16

	statusOK   byte = 0
	statusDeny byte = 1
	statusErr  byte = 2

	// MaxBytes 一次最多搬 1 MB 文本，超了就让对方走文件传输。
	MaxBytes = 1 << 20
)

// Req 一条剪贴板请求。
type Req struct {
	Op   string `json:"op"`             // get 读对端 / set 写对端
	Text string `json:"text,omitempty"` // set 时的内容
}

// Handle 被控端：接管一条剪贴板流。
func Handle(cmd byte, st io.ReadWriteCloser, log func(string, ...any)) bool {
	if cmd != CmdClip {
		return false
	}
	go serve(st, log)
	return true
}

func serve(st io.ReadWriteCloser, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 64<<10)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Req
	if err := json.Unmarshal(line, &req); err != nil {
		write(st, statusErr, "请求格式错误")
		return
	}
	switch req.Op {
	case "get":
		text, err := getText()
		if err != nil {
			write(st, statusErr, "本机读不到剪贴板："+err.Error())
			return
		}
		if len(text) > MaxBytes {
			write(st, statusErr, "剪贴板内容太大（超过 1 MB）")
			return
		}
		write(st, statusOK, text)
		if log != nil {
			log("剪贴板：对方取走了本机剪贴板（%d 字）", len([]rune(text)))
		}
	case "set":
		if err := setText(req.Text); err != nil {
			write(st, statusErr, "本机写不进剪贴板："+err.Error())
			return
		}
		write(st, statusOK, "")
		if log != nil {
			log("剪贴板：已写入本机剪贴板（%d 字）", len([]rune(req.Text)))
		}
	default:
		write(st, statusErr, "不认识的操作")
	}
}

func write(w io.Writer, status byte, text string) {
	if len(text) > MaxBytes {
		text = text[:MaxBytes]
	}
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(text)))
	_, _ = w.Write(append([]byte{status}, l[:]...))
	_, _ = w.Write([]byte(text))
}

// Get 主控端：读对端剪贴板。
func Get(ctx context.Context, tun *channel.Tunnel) (string, error) {
	return call(ctx, tun, Req{Op: "get"})
}

// Set 主控端：把 text 写到对端剪贴板。
func Set(ctx context.Context, tun *channel.Tunnel, text string) error {
	_, err := call(ctx, tun, Req{Op: "set", Text: text})
	return err
}

func call(ctx context.Context, tun *channel.Tunnel, req Req) (string, error) {
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return "", fmt.Errorf("开剪贴板流失败: %w", err)
	}
	defer st.Close()
	body, _ := json.Marshal(req)
	if _, err := st.Write(append([]byte{protoVer, CmdClip}, append(body, '\n')...)); err != nil {
		return "", fmt.Errorf("发请求失败: %w", err)
	}
	var hdr [5]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		return "", fmt.Errorf("读应答失败: %w", err)
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > MaxBytes+1024 {
		return "", fmt.Errorf("应答过长：%d", n)
	}
	buf := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(st, buf); err != nil {
			return "", fmt.Errorf("读内容失败: %w", err)
		}
	}
	text := string(buf)
	if hdr[0] != statusOK {
		if text == "" {
			text = "对端拒绝了这次操作"
		}
		return "", fmt.Errorf("%s", text)
	}
	return text, nil
}
