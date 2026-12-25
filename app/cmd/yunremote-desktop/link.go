package main

// 连线码直连：界面里「直连」页的后端。
//
//	GET  /api/link            当前状态（有没有生成连码、连上没有）
//	POST /api/link/prepare    绑端口 + 问 STUN + 出连码
//	POST /api/link/connect    拿对方连码开始打洞，成功后这条路同时当被控通道
//	POST /api/link/close      收摊
//
// 一条直连通道是双向的：谁发起谁就是主控端，但对面的远控/文件/剪贴板流
// 也要能过来，所以连上之后这里顺手把「被控端」也挂上去。

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"yunremote/channel"
	"yunremote/app/internal/core"
)

type linkMgr struct {
	mu     sync.Mutex
	srv    *channel.LinkServer
	tun    *channel.Tunnel
	ctx    context.Context
	cancel context.CancelFunc
	state  string // idle / prepared / connecting / connected
	err    string
	listen string
}

func newLinkMgr() *linkMgr {
	return &linkMgr{state: "idle"}
}

func (m *linkMgr) info() (channel.LinkInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.srv == nil {
		return channel.LinkInfo{}, false
	}
	return m.srv.Info(), true
}

// prepare 生成一段新连码。旧的那段立刻作废（端口要还回去）。
func (m *linkMgr) prepare(listen string, log func(string, ...any)) (channel.LinkInfo, error) {
	m.close()
	if listen == "" {
		listen = ":43100"
	}
	srv, err := channel.NewLinkServer(listen, log)
	if err != nil {
		m.mu.Lock()
		m.state = "idle"
		m.err = err.Error()
		m.mu.Unlock()
		return channel.LinkInfo{}, err
	}
	m.mu.Lock()
	m.srv = srv
	m.listen = listen
	m.state = "prepared"
	m.err = ""
	m.mu.Unlock()
	return srv.Info(), nil
}

// connect 拿着对方连码开始打洞；连上后清掉「已用过」的连码状态。
func (m *linkMgr) connect(ctx context.Context, code string, onTunnel func(context.Context, *channel.Tunnel), log func(string, ...any)) error {
	m.mu.Lock()
	srv := m.srv
	if srv == nil {
		m.mu.Unlock()
		return errText("先点「生成我的连码」")
	}
	m.state = "connecting"
	m.err = ""
	m.mu.Unlock()

	t, err := srv.Connect(ctx, code)
	if err != nil {
		m.mu.Lock()
		m.state = "prepared"
		m.err = err.Error()
		m.mu.Unlock()
		log("直连失败：%v", err)
		return err
	}

	cctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.tun = t
	m.ctx = cctx
	m.cancel = cancel
	m.state = "connected"
	m.mu.Unlock()

	// 这条通道双向用：自己发起的这侧既能开流，也要能接对方的流
	go onTunnel(cctx, t)
	go func() {
		<-cctx.Done()
		m.mu.Lock()
		if m.tun == t {
			m.tun = nil
			m.state = "prepared"
		}
		m.mu.Unlock()
	}()
	log("直连通道已就绪：%s", t.Kind())
	return nil
}

func (m *linkMgr) tunnel() *channel.Tunnel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tun
}

// close 断通道、放端口、清状态。
func (m *linkMgr) close() {
	m.mu.Lock()
	t := m.tun
	cancel := m.cancel
	srv := m.srv
	m.tun = nil
	m.cancel = nil
	m.ctx = nil
	m.srv = nil
	m.state = "idle"
	m.err = ""
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if t != nil {
		_ = t.Close()
	}
	if srv != nil {
		_ = srv.Close()
	}
}

type errText string

func (e errText) Error() string { return string(e) }

// linkState 给 /api/state 用的一小段状态，界面顶部要显示「直连」徽标。
func (a *App) linkState() map[string]any {
	if a.link == nil {
		return map[string]any{"state": "idle"}
	}
	a.link.mu.Lock()
	st, errText, has := a.link.state, a.link.err, a.link.srv != nil
	a.link.mu.Unlock()
	out := map[string]any{"state": st, "error": errText, "prepared": has}
	if t := a.link.tunnel(); t != nil {
		out["running"] = true
		out["kind"] = t.Kind()
	}
	return out
}

// fail 直连断了：整段收摊，界面提示重新生成连码。
func (m *linkMgr) fail() {
	m.close()
	m.mu.Lock()
	m.err = "直连已断开，请重新生成连码再连"
	m.mu.Unlock()
}

// registerLink 挂上直连相关的接口。
func (a *App) registerLink(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/link", func(w http.ResponseWriter, r *http.Request) {
		if a.link == nil {
			writeJSON(w, 200, map[string]any{"ok": true, "state": "idle"})
			return
		}
		info, has := a.link.info()
		a.link.mu.Lock()
		st, errText := a.link.state, a.link.err
		a.link.mu.Unlock()
		resp := map[string]any{"ok": true, "prepared": has, "state": st, "error": errText}
		if has {
			resp["info"] = info
		}
		if t := a.link.tunnel(); t != nil {
			resp["running"] = true
			resp["kind"] = t.Kind()
		}
		writeJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /api/link/prepare", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Listen string `json:"listen"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		if in.Listen == "" {
			in.Listen = cfg.LinkListen
		}
		if a.link == nil {
			a.link = newLinkMgr()
		}
		info, err := a.link.prepare(in.Listen, a.logf)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "info": info})
	})

	mux.HandleFunc("POST /api/link/connect", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Code == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "请先粘贴对方的连码"})
			return
		}
		if a.link == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "先点「生成我的连码」"})
			return
		}
		// 记住这段连码，下次打开页面不用重贴
		a.mu.Lock()
		a.cfg.LinkCode = in.Code
		cfg := a.cfg
		a.mu.Unlock()
		_ = cfg.Save()

		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		err := a.link.connect(ctx, in.Code, func(c context.Context, t *channel.Tunnel) {
			a.serveOnTunnel(c, t)
		}, a.logf)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/link/close", func(w http.ResponseWriter, r *http.Request) {
		if a.link != nil {
			a.link.close()
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
}

// serveOnTunnel 把一条进来的通道当被控端用（远控/文件/剪贴板都能被对方拉起来）。
func (a *App) serveOnTunnel(ctx context.Context, t *channel.Tunnel) {
	a.mu.Lock()
	cfg := a.cfg
	code := a.dev.Code
	a.mu.Unlock()
	core.NewServer(cfg, code, a.logf).HandleTunnel(ctx, t)
}
