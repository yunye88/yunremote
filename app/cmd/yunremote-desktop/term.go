package main

// term.go —— 远程终端（5.2）：界面 ↔ 一条真 shell。
//
//	GET  /api/term/shells   可选 shell（本机真实列表；远端只有一个「默认」）
//	POST /api/term/open     开一个会话（同 code 会先关掉旧的）
//	GET  /api/term/stream   会话输出（chunked 裸字节，UTF-8）
//	POST /api/term/input    键盘输入（裸字节）
//	POST /api/term/resize   改窗口大小
//	POST /api/term/state    会话状态（有没有会话、降级原因）
//	POST /api/term/close    关掉会话
//
// 为什么输出走 chunked、输入走 POST：桌面界面本身就是本机 HTTP，
// 不用为终端另造一套 WebSocket 握手；浏览器 fetch 的 ReadableStream
// 直接消费字节，输入一条 POST 几十字节，开销可以忽略。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"yunremote/app/internal/core"
	"yunremote/channel"
	"yunremote/terminal"
)

// ---- 本机直连（本机界面点「这台电脑」时用，不经通道，也不走帧协议） ----

type termConn interface {
	Send([]byte) error
	Resize(cols, rows int) error
	Read() (byte, []byte, error)
	Close() error
	Meta() terminal.Meta
}

type localTerm struct {
	s  *terminal.Session
	mu sync.Mutex
}

func openLocalTerm(h terminal.Hello) (*localTerm, error) {
	s, err := terminal.OpenLocal(h)
	if err != nil {
		return nil, err
	}
	return &localTerm{s: s}, nil
}

func (l *localTerm) Send(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err := l.s.Write(p)
	return err
}

func (l *localTerm) Resize(cols, rows int) error { return l.s.Resize(cols, rows) }

func (l *localTerm) Read() (byte, []byte, error) {
	buf := make([]byte, 32<<10)
	n, err := l.s.Read(buf)
	if n > 0 {
		return terminal.FrameData, buf[:n], err
	}
	return terminal.FrameData, nil, err
}

func (l *localTerm) Close() error {
	l.s.Kill()
	return nil
}

func (l *localTerm) Meta() terminal.Meta {
	return terminal.Meta{Name: l.s.Name, Mode: l.s.Mode, Note: l.s.Note}
}

// ---- 会话 ----

type termSession struct {
	code string
	self bool
	name string
	mode string // pty / pipe
	note string
	conn termConn

	mu     sync.Mutex
	buf    []byte
	closed bool
	why    string
	notify chan struct{}
}

func newTermSession(code string, self bool, conn termConn, name string) *termSession {
	s := &termSession{code: code, self: self, conn: conn, name: name, notify: make(chan struct{}, 1)}
	go s.pump()
	return s
}

func (s *termSession) pump() {
	for {
		typ, p, err := s.conn.Read()
		s.mu.Lock()
		if len(p) > 0 {
			if typ == terminal.FrameExit {
				var ex terminal.Exit
				_ = json.Unmarshal(p, &ex)
				s.why = strings.TrimSpace(fmt.Sprintf("会话已退出（%d）%s", ex.Code, ex.Msg))
				s.closed = true
			} else {
				s.buf = append(s.buf, p...)
				// 界面长时间不看（切到别的页）时不能把内存吃满：只留最后 512KB
				if len(s.buf) > 1<<20 {
					s.buf = append([]byte(nil), s.buf[len(s.buf)-(512<<10):]...)
				}
			}
		}
		if err != nil {
			s.closed = true
			if s.why == "" {
				s.why = "连接已断开"
			}
		}
		done := s.closed
		s.mu.Unlock()
		select {
		case s.notify <- struct{}{}:
		default:
		}
		if done {
			return
		}
	}
}

// drain 取出新数据；没有就最多等 wait。
func (s *termSession) drain(wait time.Duration) ([]byte, bool, string) {
	s.mu.Lock()
	if len(s.buf) == 0 && !s.closed {
		s.mu.Unlock()
		select {
		case <-s.notify:
		case <-time.After(wait):
		}
		s.mu.Lock()
	}
	var out []byte
	if len(s.buf) > 0 {
		out = s.buf
		s.buf = nil
	}
	closed, why := s.closed, s.why
	s.mu.Unlock()
	return out, closed, why
}

func (s *termSession) state() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{
		"open": true, "code": s.code, "self": s.self,
		"name": s.name, "mode": s.mode, "note": s.note,
		"closed": s.closed, "why": s.why,
	}
}

func (s *termSession) Close() {
	_ = s.conn.Close()
	s.mu.Lock()
	s.closed = true
	if s.why == "" {
		s.why = "已关闭"
	}
	s.mu.Unlock()
}

// ---- 通道：按识别码取（多设备预览/批量操作都要按 code 各拿一条） ----

// tunFor 取一条通向 code 的通道；self=true 表示 code 就是本机。
func (a *App) tunFor(ctx context.Context, raw string) (*channel.Tunnel, bool, error) {
	code := strings.TrimSpace(raw)
	if code == "" || code == "self" || code == "本机" || sameCode(code, a.dev.Code) {
		return nil, true, nil
	}
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	if sameCode(code, cfg.DialCode(a.dev.Code)) {
		t, err := a.tun(ctx)
		return t, false, err
	}
	a.peerMu.Lock()
	if a.peerCli == nil {
		a.peerCli = map[string]*core.Client{}
	}
	cl := a.peerCli[code]
	if cl == nil {
		cl = core.NewClient(cfg.Hub, cfg.Token, code, a.logf)
		a.peerCli[code] = cl
	}
	a.peerMu.Unlock()
	if a.net != nil {
		cl.SetMeshRunning(a.net.Running)
	}
	t, err := cl.Tunnel(ctx)
	if err != nil {
		a.peerMu.Lock()
		delete(a.peerCli, code)
		a.peerMu.Unlock()
		return nil, false, err
	}
	return t, false, nil
}

// ---- HTTP ----

func (a *App) registerTerm(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/term/shells", func(w http.ResponseWriter, r *http.Request) {
		if self, _ := a.wantSelf(r.URL.Query().Get("code")); self {
			list := terminal.Shells()
			name := make([]map[string]string, 0, len(list))
			for _, s := range list {
				name = append(name, map[string]string{"id": s.ID, "name": s.Name, "path": s.Path})
			}
			writeJSON(w, 200, map[string]any{"ok": true, "self": true, "shells": name,
				"pty_issue": terminal.PtyIssue()})
			return
		}
		// 远端不额外开一条流去问：它用什么 shell 由它自己的默认值决定
		writeJSON(w, 200, map[string]any{"ok": true, "self": false, "pty_issue": "",
			"shells": []map[string]string{{"id": "", "name": "对端默认 shell", "path": ""}}})
	})

	mux.HandleFunc("POST /api/term/open", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := strings.TrimSpace(q.Get("code"))
		cols := atoiOr(q.Get("cols"), 100)
		rows := atoiOr(q.Get("rows"), 30)
		shell := strings.TrimSpace(q.Get("shell"))
		cwd := strings.TrimSpace(q.Get("cwd"))

		self := false
		if v, _ := a.wantSelf(code); v {
			self = true
		}
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		if old := a.terms[key]; old != nil {
			old.Close()
			delete(a.terms, key)
		}
		a.termMu.Unlock()

		h := terminal.Hello{Cols: cols, Rows: rows, Shell: shell, Cwd: cwd}
		var conn termConn
		var name, mode, note string
		if self {
			lt, err := openLocalTerm(h)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			conn = lt
			m := lt.Meta()
			name, mode, note = m.Name, m.Mode, m.Note
		} else {
			// 开终端等于在对方机器上执行命令：账号里这个设备被分配了权限就必须有 shell，
			// 没登记在账号里（老的自建访问码）就走原来的密码流程，不拦。
			if okPerm, permStr, managed := a.peerAuthz(r.Context(), code, "shell"); managed && !okPerm {
				writeJSON(w, 200, map[string]any{"ok": false,
					"error": "账号里这个设备没有给你终端权限（当前：" + permStr + "）"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			tun, _, err := a.tunFor(ctx, code)
			if err != nil {
				cancel()
				writeJSON(w, 200, map[string]any{"ok": false, "error": "通道建立失败：" + err.Error()})
				return
			}
			cli, err := terminal.Open(ctx, tun, h)
			cancel()
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			conn = cli
			name, mode = "对端默认 shell", "remote"
		}

		sess := newTermSession(code, self, conn, name)
		sess.mode, sess.note = mode, note
		a.termMu.Lock()
		a.terms[key] = sess
		a.termMu.Unlock()

		a.logf("终端：已开 %s（%dx%d %s）", name, cols, rows, map[bool]string{true: "本机", false: code}[self])
		a.addRecord("终端", code, name, "开始", fmt.Sprintf("%dx%d", cols, rows))
		writeJSON(w, 200, map[string]any{"ok": true, "name": name, "mode": mode, "note": note, "self": self})
	})

	mux.HandleFunc("GET /api/term/stream", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		self, _ := a.wantSelf(code)
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		sess := a.terms[key]
		a.termMu.Unlock()
		if sess == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "还没有打开终端会话"})
			return
		}
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(200)
		if flusher != nil {
			flusher.Flush()
		}
		for {
			if r.Context().Err() != nil {
				return
			}
			data, closed, why := sess.drain(600 * time.Millisecond)
			if len(data) > 0 {
				if _, err := w.Write(data); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
			if closed && len(data) == 0 {
				if why != "" {
					_, _ = w.Write([]byte("\r\n[雲远程] " + why + "\r\n"))
					if flusher != nil {
						flusher.Flush()
					}
				}
				return
			}
		}
	})

	mux.HandleFunc("POST /api/term/input", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		self, _ := a.wantSelf(code)
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		sess := a.terms[key]
		a.termMu.Unlock()
		if sess == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "会话没了，请重新打开终端"})
			return
		}
		p, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "读输入失败"})
			return
		}
		if err := sess.conn.Send(p); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": len(p)})
	})

	mux.HandleFunc("POST /api/term/resize", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		self, _ := a.wantSelf(code)
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		sess := a.terms[key]
		a.termMu.Unlock()
		if sess == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "没有会话"})
			return
		}
		_ = sess.conn.Resize(atoiOr(r.URL.Query().Get("cols"), 100), atoiOr(r.URL.Query().Get("rows"), 30))
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/term/state", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		self, _ := a.wantSelf(code)
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		sess := a.terms[key]
		a.termMu.Unlock()
		if sess == nil {
			writeJSON(w, 200, map[string]any{"ok": true, "open": false})
			return
		}
		st := sess.state()
		st["ok"] = true
		writeJSON(w, 200, st)
	})

	mux.HandleFunc("POST /api/term/close", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		self, _ := a.wantSelf(code)
		key := termKey(code, self, a.dev.Code)
		a.termMu.Lock()
		sess := a.terms[key]
		delete(a.terms, key)
		a.termMu.Unlock()
		if sess != nil {
			sess.Close()
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/term/selftest", func(w http.ResponseWriter, r *http.Request) {
		mark := fmt.Sprintf("YUNREMOTE_SELFTEST_%d", time.Now().UnixNano()%1000000)
		lt, err := openLocalTerm(terminal.Hello{Cols: 100, Rows: 30})
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s := newTermSession("self", true, lt, "本机")
		m := lt.Meta()
		s.mode, s.note = m.Mode, m.Note
		defer s.Close()

		var got []byte
		collect := func(d time.Duration) {
			deadline := time.Now().Add(d)
			for time.Now().Before(deadline) {
				p, _, _ := s.drain(120 * time.Millisecond)
				got = append(got, p...)
			}
		}
		collect(900 * time.Millisecond)
		_ = s.conn.Send([]byte("echo " + mark + "\r\n"))
		collect(1600 * time.Millisecond)

		writeJSON(w, 200, map[string]any{
			"ok": strings.Contains(string(got), mark), "mode": m.Mode, "name": m.Name,
			"note": m.Note, "mark": mark, "output": string(tailBytes(got, 3000)),
		})
	})

	mux.HandleFunc("POST /api/uierr", func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Msg string `json:"msg"`
			At  string `json:"at"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&m)
		if strings.TrimSpace(m.Msg) != "" {
			a.logf("[界面] 脚本错误：%s %s", m.Msg, m.At)
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
}

func termKey(code string, self bool, own string) string {
	if self || strings.TrimSpace(code) == "" {
		return "self:" + own
	}
	var b strings.Builder
	for _, r := range code {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return "code:" + b.String()
}

func atoiOr(s string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && v > 0 {
		return v
	}
	return def
}

// tailBytes 只留最后 n 字节：诊断回包不把整屏都吐出去。
func tailBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	return append([]byte(nil), b[len(b)-n:]...)
}
