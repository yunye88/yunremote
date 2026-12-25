//go:build windows

package clip

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"
)

func servePipe(t *testing.T, c net.Conn) {
	t.Helper()
	br := bufio.NewReader(c)
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil {
		t.Errorf("读头失败: %v", err)
		return
	}
	Handle(hdr[1], &pipeConn{Conn: c, r: br}, t.Logf)
}

type pipeConn struct {
	net.Conn
	r io.Reader
}

func (p *pipeConn) Read(b []byte) (int, error) { return p.r.Read(b) }

func roundTrip(t *testing.T, req Req) (string, error) {
	t.Helper()
	a, b := net.Pipe()
	go servePipe(t, b)
	body, _ := json.Marshal(req)
	if _, err := a.Write(append([]byte{protoVer, CmdClip}, append(body, '\n')...)); err != nil {
		t.Fatalf("写请求失败: %v", err)
	}
	_ = a.SetDeadline(time.Now().Add(5 * time.Second))
	var hdr [5]byte
	if _, err := io.ReadFull(a, hdr[:]); err != nil {
		t.Fatalf("读应答失败: %v", err)
	}
	n := int(hdr[1])<<24 | int(hdr[2])<<16 | int(hdr[3])<<8 | int(hdr[4])
	buf := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(a, buf); err != nil {
			t.Fatalf("读正文失败: %v", err)
		}
	}
	a.Close()
	if hdr[0] != statusOK {
		return "", errText(string(buf))
	}
	return string(buf), nil
}

type errText string

func (e errText) Error() string { return string(e) }

func TestClipLocalRoundTrip(t *testing.T) {
	want := "雲远程剪贴板自测 · clipboard self-test"
	if _, err := roundTrip(t, Req{Op: "set", Text: want}); err != nil {
		t.Fatalf("写本机剪贴板失败: %v", err)
	}
	got, err := roundTrip(t, Req{Op: "get"})
	if err != nil {
		t.Fatalf("读本机剪贴板失败: %v", err)
	}
	if got != want {
		t.Fatalf("读回来的不对：%q", got)
	}
}

func TestClipUnknownOp(t *testing.T) {
	if _, err := roundTrip(t, Req{Op: "什么"}); err == nil {
		t.Fatal("不认识的操作应该报错")
	}
}
