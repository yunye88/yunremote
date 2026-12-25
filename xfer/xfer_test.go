package xfer

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// pipeServer 模拟 gateway 的分流：先吃掉两个字节的头，再把流交给 Handle。
func pipeServer(t *testing.T, c net.Conn, roots []string) {
	t.Helper()
	br := bufio.NewReader(c)
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil {
		t.Errorf("读头失败: %v", err)
		return
	}
	Handle(hdr[1], &bufConn{Conn: c, r: br}, roots, nil)
}

// bufConn 让服务端能用已经被 bufio 预读过的连接。
type bufConn struct {
	net.Conn
	r io.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func startPipe(t *testing.T, roots []string) net.Conn {
	t.Helper()
	a, b := net.Pipe()
	go pipeServer(t, b, roots)
	return a
}

func TestListAndGet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("雲远程"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	roots := []string{dir}

	// 浏览
	c := startPipe(t, roots)
	req, _ := json.Marshal(Req{Path: dir})
	fmtWrite(t, c, append([]byte{1, CmdList}, append(req, '\n')...))
	var resp ListResp
	if err := readJSONBlob(c, &resp); err != nil {
		t.Fatalf("读清单失败: %v", err)
	}
	if len(resp.Entries) != 2 {
		t.Fatalf("条目数不对：%d（%+v）", len(resp.Entries), resp.Entries)
	}
	if !resp.Entries[0].Dir || resp.Entries[0].Name != "sub" {
		t.Fatalf("目录应该排在最前面：%+v", resp.Entries)
	}
	c.Close()

	// 下载
	c = startPipe(t, roots)
	req, _ = json.Marshal(Req{Path: filepath.Join(dir, "hello.txt")})
	fmtWrite(t, c, append([]byte{1, CmdGet}, append(req, '\n')...))
	var hdr [9]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		t.Fatalf("读下载头失败: %v", err)
	}
	if hdr[0] != statusOK {
		t.Fatalf("下载被拒：%d", hdr[0])
	}
	size := int64(binary.BigEndian.Uint64(hdr[1:]))
	buf := make([]byte, size)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("读内容失败: %v", err)
	}
	if string(buf) != "雲远程" {
		t.Fatalf("内容不对：%q", string(buf))
	}
	c.Close()
}

func TestPut(t *testing.T) {
	dir := t.TempDir()
	roots := []string{dir}
	c := startPipe(t, roots)
	body := "被控端写进来的内容"
	req, _ := json.Marshal(Req{Dir: dir, Name: "up.txt", Size: int64(len(body))})
	fmtWrite(t, c, append([]byte{1, CmdPut}, append(req, '\n')...))
	var st [1]byte
	if _, err := io.ReadFull(c, st[:]); err != nil || st[0] != statusOK {
		t.Fatalf("上传被拒：%v / %d", err, st[0])
	}
	fmtWrite(t, c, []byte(body))
	var res [1]byte
	if _, err := io.ReadFull(c, res[:]); err != nil || res[0] != statusOK {
		t.Fatalf("上传确认失败：%v / %d", err, res[0])
	}
	got, err := os.ReadFile(filepath.Join(dir, "up.txt"))
	if err != nil || string(got) != body {
		t.Fatalf("落盘内容不对：%q / %v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "up.txt.yrtmp")); err == nil {
		t.Fatalf("临时文件应该已改名")
	}
	c.Close()
}

func TestResolveBounds(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	other := filepath.Clean(t.TempDir())
	if _, err := Resolve([]string{root}, filepath.Join(other, "x")); err == nil {
		t.Fatalf("越界路径应该被拒")
	}
	if got, err := Resolve([]string{root}, ""); err != nil || filepath.Clean(got) != root {
		t.Fatalf("空路径应取根目录：%q %v", got, err)
	}
	if _, err := Resolve([]string{root}, filepath.Join(root, "a", "..", "b")); err != nil {
		t.Fatalf("根内路径不该被拒: %v", err)
	}
	// 前缀攻击：/tmp/abc-evil 不在 /tmp/abc 里
	if _, err := Resolve([]string{root}, root+"-evil"); err == nil {
		t.Fatalf("同前缀的兄弟目录应该被拒")
	}
}

func TestWritableDenied(t *testing.T) {
	roots := DefaultRoots()
	if len(roots) == 0 {
		t.Skip("没有可用根目录")
	}
	bad := filepath.Join(os.Getenv("SystemRoot"), "x.txt")
	if os.Getenv("SystemRoot") == "" {
		bad = "/etc/x.conf"
	}
	if err := Writable(roots, bad); err == nil {
		t.Fatalf("系统目录应禁止写入: %s", bad)
	}
	if err := Writable(roots, filepath.Join(roots[0], "ok.txt")); err != nil {
		t.Fatalf("用户目录不该被拒: %v", err)
	}
}

func TestNameSanitizing(t *testing.T) {
	dir := t.TempDir()
	c := startPipe(t, []string{dir})
	req, _ := json.Marshal(Req{Dir: dir, Name: "../../evil.txt", Size: 1})
	fmtWrite(t, c, append([]byte{1, CmdPut}, append(req, '\n')...))
	var st [1]byte
	_, _ = io.ReadFull(c, st[:])
	if st[0] == statusOK {
		// 名字被 filepath.Base 收成 evil.txt 是允许的，但不能跳出目录
		fmtWrite(t, c, []byte("x"))
		var res [1]byte
		_, _ = io.ReadFull(c, res[:])
		if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err != nil {
			t.Fatalf("文件应落在目标目录里: %v", err)
		}

	}
	c.Close()
}


func fmtWrite(t *testing.T, w io.Writer, b []byte) {
	t.Helper()
	if _, err := w.Write(b); err != nil {
		t.Fatalf("写失败: %v", err)
	}
}
