// Package xfer 是「文件传输」这一层：主控端能浏览被控端的目录、下载文件、上传文件，
// 全部顺着已经建立的同一条通道走，不额外开端口、不依赖 SMB/FTP。
//
// 流内协议（每条 QUIC 流 = 一次操作），和远控一样以 [1B 版本][1B 命令] 开头：
//
//	浏览 [0x13][JSON 请求\n] → [4B 长度][JSON 目录清单]
//	下载 [0x14][JSON 请求\n] → [1B 状态][8B 大小] 然后裸字节
//	上传 [0x15][JSON 请求\n] → [1B 状态] 然后裸字节 → 最后 [1B 结果][2B 消息长度][消息]
//
// 安全边界是这一层自己守的：所有路径必须先落进「允许的根目录」，
// 而且系统目录只读不写，避免一次误操作把被控端的 Windows 目录写坏。
package xfer

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"yunremote/channel"
)

// 流内命令字。
const (
	protoVer byte = 1
	CmdList  byte = 0x13
	CmdGet   byte = 0x14
	CmdPut   byte = 0x15
	CmdMkdir byte = 0x18

	statusOK   byte = 0
	statusDeny byte = 1
	statusErr  byte = 2
)

// Entry 目录里的一项。
type Entry struct {
	Name  string    `json:"name"`
	Dir   bool      `json:"dir"`
	Size  int64     `json:"size"`
	Mod   time.Time `json:"mod"`
	Link  bool      `json:"link,omitempty"`
	Drive string    `json:"drive,omitempty"`
}

// Req 一条请求。
type Req struct {
	Path string `json:"path,omitempty"` // 浏览/下载的目标
	Dir  string `json:"dir,omitempty"`  // 上传落到哪个目录
	Name string `json:"name,omitempty"` // 上传的文件名
	Size int64  `json:"size,omitempty"` // 上传字节数
}

// ListResp 目录清单。
type ListResp struct {
	Path    string   `json:"path"`
	Parent  string   `json:"parent"`
	Roots   []string `json:"roots"`
	Entries []Entry  `json:"entries"`
	Free    int64    `json:"free,omitempty"`
}

// Handle 被控端：接管一条文件流；返回 true 表示这条流归我管。
func Handle(cmd byte, st io.ReadWriteCloser, roots []string, log func(string, ...any)) bool {
	switch cmd {
	case CmdList:
		go serveList(st, roots, log)
		return true
	case CmdGet:
		go serveGet(st, roots, log)
		return true
	case CmdPut:
		go servePut(st, roots, log)
		return true
	case CmdMkdir:
		go serveMkdir(st, roots, log)
		return true
	}
	return false
}

func logf(log func(string, ...any), format string, args ...any) {
	if log != nil {
		log(format, args...)
	}
}

func readReq(br *bufio.Reader) (Req, error) {
	var r Req
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return r, err
	}
	if len(line) == 0 {
		return r, fmt.Errorf("空请求")
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return r, fmt.Errorf("请求格式错误: %w", err)
	}
	return r, nil
}

func writeJSONBlob(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(raw)))
	if _, err := w.Write(l[:]); err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func readJSONBlob(r io.Reader, v any) error {
	var l [4]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(l[:])
	if n == 0 || n > 16<<20 {
		return fmt.Errorf("清单长度异常：%d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, v)
}

func writeMsg(w io.Writer, s string) {
	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(s)))
	_, _ = w.Write(l[:])
	_, _ = w.Write([]byte(s))
}

func readMsg(r io.Reader) string {
	var l [2]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return ""
	}
	buf := make([]byte, binary.BigEndian.Uint16(l[:]))
	if _, err := io.ReadFull(r, buf); err != nil {
		return ""
	}
	return string(buf)
}

// ---- 被控端 ----

func serveList(st io.ReadWriteCloser, roots []string, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 64<<10)
	req, err := readReq(br)
	if err != nil {
		_ = writeJSONBlob(st, ListResp{})
		return
	}
	target, err := Resolve(roots, req.Path)
	if err != nil {
		_ = writeJSONBlob(st, ListResp{Roots: roots})
		logf(log, "文件：拒绝浏览 %s（%v）", req.Path, err)
		return
	}
	stt, err := os.Stat(target)
	if err != nil || !stt.IsDir() {
		_ = writeJSONBlob(st, ListResp{Path: target, Roots: roots})
		return
	}
	ents, err := os.ReadDir(target)
	if err != nil {
		_ = writeJSONBlob(st, ListResp{Path: target, Roots: roots})
		return
	}
	resp := ListResp{Path: target, Roots: roots}
	if parent := filepath.Dir(target); parent != target {
		if _, err := Resolve(roots, parent); err == nil {
			resp.Parent = parent
		}
	}
	for _, e := range ents {
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		it := Entry{Name: e.Name(), Dir: e.IsDir(), Size: info.Size(), Mod: info.ModTime()}
		if e.Type()&os.ModeSymlink != 0 {
			it.Link = true
		}
		if !it.Dir && !it.Link && e.Type().IsRegular() == false {
			continue // 跳过管道、设备这类没意义的东西
		}
		resp.Entries = append(resp.Entries, it)
	}
	sort.Slice(resp.Entries, func(i, j int) bool {
		if resp.Entries[i].Dir != resp.Entries[j].Dir {
			return resp.Entries[i].Dir
		}
		return strings.ToLower(resp.Entries[i].Name) < strings.ToLower(resp.Entries[j].Name)
	})
	_ = writeJSONBlob(st, resp)
}

func serveGet(st io.ReadWriteCloser, roots []string, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 64<<10)
	req, err := readReq(br)
	if err != nil {
		return
	}
	p, err := Resolve(roots, req.Path)
	if err != nil {
		_, _ = st.Write([]byte{statusDeny})
		logf(log, "文件：拒绝下载 %s", req.Path)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		_, _ = st.Write([]byte{statusErr})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		_, _ = st.Write([]byte{statusErr})
		return
	}
	var sz [8]byte
	binary.BigEndian.PutUint64(sz[:], uint64(info.Size()))
	if _, err := st.Write(append([]byte{statusOK}, sz[:]...)); err != nil {
		return
	}
	n, _ := io.Copy(st, f)
	logf(log, "文件：已送出 %s（%.1f MB）", filepath.Base(p), float64(n)/1048576)
}

func servePut(st io.ReadWriteCloser, roots []string, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 64<<10)
	req, err := readReq(br)
	if err != nil {
		return
	}
	name := filepath.Base(strings.TrimSpace(req.Name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, "文件名不合法")
		return
	}
	dir, err := Resolve(roots, req.Dir)
	if err != nil {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, err.Error())
		return
	}
	if err := Writable(roots, dir); err != nil {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, err.Error())
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, "建目录失败："+err.Error())
		return
	}
	dst := filepath.Join(dir, name)
	if err := Writable(roots, dst); err != nil {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, err.Error())
		return
	}
	tmp := dst + ".yrtmp"
	f, err := os.Create(tmp)
	if err != nil {
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, "写不了："+err.Error())
		return
	}
	if _, err := st.Write([]byte{statusOK}); err != nil {
		f.Close()
		os.Remove(tmp)
		return
	}
	// 先写 .yrtmp 再改名：中途断了不会留下半截同名文件骗人
	var src io.Reader = br
	if req.Size > 0 {
		src = io.LimitReader(br, req.Size)
	}
	n, cerr := io.Copy(f, src)
	cerr2 := f.Close()
	if cerr != nil || cerr2 != nil || (req.Size > 0 && n != req.Size) {
		os.Remove(tmp)
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, fmt.Sprintf("接收不完整（%d/%d）", n, req.Size))
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, "改名失败："+err.Error())
		return
	}
	_, _ = st.Write([]byte{statusOK})
	writeMsg(st, dst)
	logf(log, "文件：收到 %s（%.1f MB）", name, float64(n)/1048576)
}

// ---- 主控端 ----

// serveMkdir 被控端：建目录（整目录传输时先建再传文件）。
func serveMkdir(st io.ReadWriteCloser, roots []string, log func(string, ...any)) {
	defer st.Close()
	br := bufio.NewReaderSize(st, 64<<10)
	req, err := readReq(br)
	if err != nil {
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, "请求格式错误")
		return
	}
	target, err := Resolve(roots, req.Path)
	if err != nil {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, err.Error())
		return
	}
	if err := Writable(roots, target); err != nil {
		_, _ = st.Write([]byte{statusDeny})
		writeMsg(st, err.Error())
		return
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		_, _ = st.Write([]byte{statusErr})
		writeMsg(st, "建目录失败："+err.Error())
		return
	}
	_, _ = st.Write([]byte{statusOK})
	writeMsg(st, target)
	logf(log, "文件：建目录 %s", target)
}

func open(ctx context.Context, tun *channel.Tunnel, cmd byte, req Req) (io.ReadWriteCloser, error) {
	st, err := tun.OpenStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("开文件流失败: %w", err)
	}
	body, _ := json.Marshal(req)
	hdr := append([]byte{protoVer, cmd}, append(body, '\n')...)
	if _, err := st.Write(hdr); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("发请求失败: %w", err)
	}
	return st, nil
}

// List 主控端：列对端某个目录。
func List(ctx context.Context, tun *channel.Tunnel, path string) (*ListResp, error) {
	st, err := open(ctx, tun, CmdList, Req{Path: path})
	if err != nil {
		return nil, err
	}
	defer st.Close()
	var resp ListResp
	if err := readJSONBlob(st, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Open 主控端：打开对端一个文件，返回内容和大小。
func Open(ctx context.Context, tun *channel.Tunnel, path string) (io.ReadCloser, int64, error) {
	st, err := open(ctx, tun, CmdGet, Req{Path: path})
	if err != nil {
		return nil, 0, err
	}
	var hdr [9]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		_ = st.Close()
		return nil, 0, fmt.Errorf("读应答失败: %w", err)
	}
	if hdr[0] != statusOK {
		_ = st.Close()
		if hdr[0] == statusDeny {
			return nil, 0, fmt.Errorf("对端不允许读取这个路径")
		}
		return nil, 0, fmt.Errorf("对端打不开这个文件")
	}
	size := int64(binary.BigEndian.Uint64(hdr[1:]))
	return st, size, nil
}

// Put 主控端：把 r 里的字节写成对端 dir 下的 name。
func Put(ctx context.Context, tun *channel.Tunnel, dir, name string, size int64, r io.Reader) error {
	st, err := open(ctx, tun, CmdPut, Req{Dir: dir, Name: name, Size: size})
	if err != nil {
		return err
	}
	defer st.Close()
	var b [1]byte
	if _, err := io.ReadFull(st, b[:]); err != nil {
		return fmt.Errorf("读应答失败: %w", err)
	}
	if b[0] != statusOK {
		return fmt.Errorf("%s", orDefault(readMsg(st), "对端不接受这次上传"))
	}
	if _, err := io.Copy(st, r); err != nil {
		return fmt.Errorf("发送中断: %w", err)
	}
	// 关掉写方向，对端才知道字节发完了（ReadFrom 侧不受影响）
	if cw, ok := st.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	var res [1]byte
	if _, err := io.ReadFull(st, res[:]); err != nil {
		return fmt.Errorf("没等到对端确认: %w", err)
	}
	if res[0] != statusOK {
		return fmt.Errorf("%s", orDefault(readMsg(st), "对端写入失败"))
	}
	return nil
}

// Mkdir 主控端：在对端建一个目录（已经存在也算成功）。
func Mkdir(ctx context.Context, tun *channel.Tunnel, path string) error {
	st, err := open(ctx, tun, CmdMkdir, Req{Path: path})
	if err != nil {
		return err
	}
	defer st.Close()
	var b [1]byte
	if _, err := io.ReadFull(st, b[:]); err != nil {
		return fmt.Errorf("读应答失败: %w", err)
	}
	if b[0] != statusOK {
		return fmt.Errorf("%s", orDefault(readMsg(st), "对端不允许建这个目录"))
	}
	return nil
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// ---- 路径边界 ----

// Resolve 把用户给的路径落到允许的根目录里；空路径取第一个根。
func Resolve(roots []string, p string) (string, error) {
	if len(roots) == 0 {
		return "", fmt.Errorf("没有可用的目录")
	}
	p = strings.TrimSpace(strings.Trim(p, `"`))
	if p == "" {
		return roots[0], nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(roots[0], p)
	}
	p = filepath.Clean(p)
	for _, r := range roots {
		if within(r, p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("路径不在允许访问的范围内")
}

// Writable 写之前再看一眼：系统目录只读，免得手滑把系统写坏。
func Writable(roots []string, p string) error {
	clean := strings.ToLower(filepath.Clean(p))
	for _, bad := range deniedWrites() {
		b := strings.ToLower(bad)
		if clean == b || strings.HasPrefix(clean, b+string(filepath.Separator)) {
			return fmt.Errorf("系统目录不允许写入：%s", bad)
		}
	}
	return nil
}

func within(root, p string) bool {
	r := filepath.Clean(root)
	c := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		c = strings.ToLower(c)
	}
	if c == r {
		return true
	}
	return strings.HasPrefix(c, strings.TrimRight(r, string(filepath.Separator))+string(filepath.Separator))
}

// DefaultRoots 出厂允许的范围：用户自己的目录 + 各数据盘，够用又不至于把系统盘整个敞开。
func DefaultRoots() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, home)
	}
	if runtime.GOOS == "windows" {
		for c := 'C'; c <= 'Z'; c++ {
			root := string(c) + `:\`
			if st, err := os.Stat(root); err == nil && st.IsDir() {
				out = append(out, root)
			}
		}
	} else {
		for _, d := range []string{"/vol1", "/vol2", "/mnt", "/media", "/home"} {
			if st, err := os.Stat(d); err == nil && st.IsDir() {
				out = append(out, d)
			}
		}
	}
	// 去重（用户目录可能就在 C: 里，两个都要保留：一个方便点进去，一个是盘根）
	seen := map[string]bool{}
	uniq := out[:0]
	for _, r := range out {
		k := strings.ToLower(filepath.Clean(r))
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, filepath.Clean(r))
	}
	return uniq
}

func deniedWrites() []string {
	if runtime.GOOS != "windows" {
		return []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/proc", "/sys", "/dev", "/var/lib"}
	}
	sys := os.Getenv("SystemRoot")
	if sys == "" {
		sys = `C:\Windows`
	}
	pf := os.Getenv("ProgramFiles")
	pf86 := os.Getenv("ProgramFiles(x86)")
	pd := os.Getenv("ProgramData")
	out := []string{sys, filepath.Join(sys, "System32")}
	for _, p := range []string{pf, pf86, pd} {
		if p != "" {
			out = append(out, p)
		}
	}
	for c := 'C'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			out = append(out, root+`$Recycle.Bin`, root+`System Volume Information`, root+`Recovery`, root+`Boot`)
		}
	}
	return out
}
