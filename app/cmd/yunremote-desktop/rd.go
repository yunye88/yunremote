package main

// 远控（主控侧）在桌面端界面里的接线：
//
//	GET  /api/rd/info    这台机器作为「被控」时的远控参数
//	GET  /api/rd/stream  对着配置里的对端开画面流，转成 MJPEG 喂给浏览器
//	POST /api/rd/input   把浏览器的鼠标键盘事件写进输入流
//	POST /api/rd/reset   关掉两条流（下次重新连）
//
// 为什么用 MJPEG 而不是 WebRTC：浏览器 <img> 就能吃 multipart/x-mixed-replace，
// 一路 HTTP 长连接，不用信令、不用 ICE，局域网和穿透后的链路上都稳。
// 代价是延迟比 WebRTC 高一些（每帧一次 JPEG 编码），12 帧下够看够点。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"yunremote/rd"
)

// inputWriter 输入流的复用句柄：一次远控会话只开一条，事件往上叠。
type inputWriter struct {
	mu sync.Mutex
	w  io.WriteCloser
}

var rdIn = &inputWriter{}

// selfIn 本机直出时的输入流：手机把事件 POST /api/rd/input?code=self 灌进来，
// 这里在本进程里直接喂给 rd 的注入逻辑，不走通道。
var selfIn = &inputWriter{}

// 本机直出画面流同一时刻只留一条：手机断线重连时，旧的那条还在重试抓屏，
// 两条同时抢 GDI 会把单帧耗时拖上去，越拖越抓不到，看起来就是一直掉线。
var selfScreen struct {
	mu   sync.Mutex
	cur  net.Conn
}

// claimSelfScreen 新流上来时踢掉旧的，返回一个「收工时把自己摘掉」的函数。
func claimSelfScreen(c net.Conn) (release func()) {
	selfScreen.mu.Lock()
	old := selfScreen.cur
	selfScreen.cur = c
	selfScreen.mu.Unlock()
	if old != nil {
		_ = old.Close() // 旧流的 serveScreen 会因写失败自己退出
	}
	return func() {
		selfScreen.mu.Lock()
		if selfScreen.cur == c {
			selfScreen.cur = nil
		}
		selfScreen.mu.Unlock()
	}
}

// wantSelf 判断这次请求要看的到底是谁：
//   - code 为空 → 沿用配置里的对端（老界面不改也照旧）
//   - code=self、code=本机识别码 → 本机直出（手机「控制这台电脑」走这条）
//   - 其它 → 按识别码走通道
func (a *App) wantSelf(raw string) (self bool, code string) {
	code = strings.TrimSpace(raw)
	if code == "" {
		code = strings.TrimSpace(a.cfg.PeerCode)
	}
	if code == "" || strings.EqualFold(code, "self") || code == "本机" || sameCode(code, a.dev.Code) {
		return true, code
	}
	return false, code
}

// serveSelfStream 本机当被控端：在同一个进程里跑一条 rd 画面流，不经通道、不用配对码。
// 为什么加这条路：手机只能走 HTTP，它没有 QUIC 那套；而 /api/rd/stream 原来是「看着对端」，
// 于是手机点「控制这台电脑」实际打的是桌面端配置里的另一台设备，次次落空。
func (a *App) serveSelfStream(w http.ResponseWriter, r *http.Request, hello rd.Hello) {
	a.mu.Lock()
	rd.SetInputAllowed(a.cfg.RdInput)
	a.mu.Unlock()

	near, far := net.Pipe()
	if !rd.Handle(rd.CmdScreen, far, a.logf) {
		near.Close()
		writeJSON(w, 200, map[string]any{"ok": false, "error": "本机没打开「允许远程观看」"})
		return
	}
	defer near.Close()
	defer claimSelfScreen(near)()

	body, _ := json.Marshal(hello)
	if _, err := near.Write(append(body, '\n')); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "画面参数没送出去：" + err.Error()})
		return
	}
	// 第一帧先拿到再写响应头：桌面端没抓到屏就直接给 JSON，别让手机卡在空白页
	first, err := rd.ReadFrame(near)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "本机没抓到画面：" + err.Error()})
		return
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	writeFrame(w, first)
	if flusher != nil {
		flusher.Flush()
	}
	a.addRecord("观看", "本机", "", "开始", fmt.Sprintf("%d 宽 · %d 帧 · 质量 %d", hello.Width, hello.FPS, hello.Quality))
	a.logf("远控：本机直出画面流已连通（%d 宽 / %d 帧 / 质量 %d）", hello.Width, hello.FPS, hello.Quality)

	for {
		frame, err := rd.ReadFrame(near)
		if err != nil {
			a.logf("远控：本机直出画面流结束（%v）", err)
			return
		}
		writeFrame(w, frame)
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// selfInput 把一组事件写进「本机直出」那条输入流，没有就现开一条。
func (a *App) selfInput(evs []rd.Event) error {
	selfIn.mu.Lock()
	defer selfIn.mu.Unlock()
	if selfIn.w == nil {
		near, far := net.Pipe()
		rd.SetInputAllowed(a.cfg.RdInput)
		if !rd.Handle(rd.CmdInput, far, a.logf) {
			near.Close()
			return fmt.Errorf("本机没打开「允许操作」")
		}
		selfIn.w = near
	}
	for _, ev := range evs {
		line, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		if _, err := selfIn.w.Write(append(line, '\n')); err != nil {
			_ = selfIn.w.Close()
			selfIn.w = nil
			return err
		}
	}
	return nil
}

func (a *App) sendEvents(ctx context.Context, evs []rd.Event) error {
	rdIn.mu.Lock()
	defer rdIn.mu.Unlock()
	if rdIn.w == nil {
		tun, err := a.tun(ctx)
		if err != nil {
			return err
		}
		w, err := rd.OpenInput(ctx, tun)
		if err != nil {
			return err
		}
		rdIn.w = w
	}
	for _, ev := range evs {
		line, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		if _, err := rdIn.w.Write(append(line, '\n')); err != nil {
			_ = rdIn.w.Close()
			rdIn.w = nil
			return err
		}
	}
	return nil
}

func (iw *inputWriter) close() {
	iw.mu.Lock()
	if iw.w != nil {
		_ = iw.w.Close()
		iw.w = nil
	}
	iw.mu.Unlock()
}

// registerRD 挂上远控三件套。
func (a *App) registerRD(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rd/info", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{
			"ok":         true,
			"peer":       cfg.PeerCode,
			"rd_on":      cfg.RdOn,
			"rd_input":   cfg.RdInput,
			"width":      cfg.RdWidth,
			"fps":        cfg.RdFPS,
			"quality":    cfg.RdQuality,
			"input_alwd": rd.InputAllowed(),
			// 锁屏/未登录时 GDI 抓不到用户桌面，手机那边只会看到画面冻住、点什么都没反应。
			// 把这个状态给客户端，让它能直接告诉用户「去电脑上解锁」。
			"locked": !rd.UserDesktopAvailable(),
		})
	})

	mux.HandleFunc("GET /api/rd/stream", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()

		want := func(key string, def int) int {
			if v := r.URL.Query().Get(key); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					return n
				}
			}
			return def
		}
		hello := rd.Hello{
			Width:   want("w", cfg.RdWidth),
			Quality: want("q", cfg.RdQuality),
			FPS:     want("fps", cfg.RdFPS),
			Monitor: want("mon", 0) - 1,
			Adapt:   true,
		}
		if hello.Monitor < 0 {
			hello.Monitor = 0
		}

		// 手机/网页问「看这台机器自己」时直接本机出画，省掉通道与配对码
		if self, _ := a.wantSelf(r.URL.Query().Get("code")); self {
			a.serveSelfStream(w, r, hello)
			return
		}

		// 3.1：账号里登记着对端时，先确认这个账号有「观看」权限
		{
			actx, acancel := context.WithTimeout(r.Context(), 8*time.Second)
			allow, perms, managed := a.peerAuthz(actx, cfg.PeerCode, "view")
			acancel()
			if managed && !allow {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "账号里没有这台设备的观看权限（当前：" + perms + "）"})
				return
			}
		}

		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		a.addRecord("观看", cfg.PeerCode, "", "开始", fmt.Sprintf("%d 宽 · %d 帧 · 质量 %d", hello.Width, hello.FPS, hello.Quality))
		defer cancel()

		tun, err := a.tun(ctx)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道建立失败：" + err.Error()})
			return
		}
		stream, err := rd.OpenScreen(ctx, tun, hello)
		if err != nil {
			a.dropTun() // 缓存的通道可能已经死掉，下次重拨
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		defer stream.Close()

		// 第一帧先拿到再写响应头：连不上就直接给 JSON 错误，别让页面卡在空白图
		first, err := rd.ReadFrame(stream)
		if err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": "对端没给画面：" + err.Error()})
			return
		}

		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		writeFrame(w, first)
		if flusher != nil {
			flusher.Flush()
		}
		a.logf("远控：画面流已连通（%d 宽 / %d 帧 / 质量 %d）", hello.Width, hello.FPS, hello.Quality)

		frames := 1
		for {
			frame, err := rd.ReadFrame(stream)
			if err != nil {
				a.logf("远控：画面流结束，共 %d 帧（%v）", frames, err)
				return
			}
			writeFrame(w, frame)
			if flusher != nil {
				flusher.Flush()
			}
			frames++
		}
	})

	mux.HandleFunc("POST /api/rd/input", func(w http.ResponseWriter, r *http.Request) {
		var evs []rd.Event
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "读请求失败"})
			return
		}
		// 既接受数组也接受单个事件，前端发批更好，单发也不报错
		if len(body) > 0 && body[0] == '[' {
			if err := json.Unmarshal(body, &evs); err != nil {
				writeJSON(w, 400, map[string]string{"error": "事件格式错误"})
				return
			}
		} else {
			var ev rd.Event
			if err := json.Unmarshal(body, &ev); err != nil {
				writeJSON(w, 400, map[string]string{"error": "事件格式错误"})
				return
			}
			evs = []rd.Event{ev}
		}
		a.mu.Lock()
		allow := a.cfg.RdInput
		peer := a.cfg.PeerCode
		a.mu.Unlock()
		if !allow {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "本机没打开「允许操作」，事件未发送"})
			return
		}
		// 本机直出：事件直接注入本机，不经过账号权限那套
		if self, _ := a.wantSelf(r.URL.Query().Get("code")); self {
			if err := a.selfInput(evs); err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "本机注入失败：" + err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "n": len(evs)})
			return
		}
		// 3.1：账号里管着对端时，动手必须有 control 权限
		{
			actx, acancel := context.WithTimeout(r.Context(), 6*time.Second)
			okControl, perms, managed := a.peerAuthz(actx, peer, "control")
			acancel()
			if managed && !okControl {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "账号里只给了「" + perms + "」，不能操作键鼠"})
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := a.sendEvents(ctx, evs); err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": len(evs)})
	})

	// 显示器列表：主控端先问「你有哪些屏」，再在画面参数里指定第几块
	mux.HandleFunc("GET /api/rd/monitors", func(w http.ResponseWriter, r *http.Request) {
		if self, _ := a.wantSelf(r.URL.Query().Get("code")); self {
			// 本机直出只有一块屏，交给被控端自己按主屏处理
			writeJSON(w, 200, map[string]any{"ok": true, "monitors": []any{}})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		tun, err := a.tun(ctx)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		list, err := rd.OpenMonitors(ctx, tun)
		if err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "monitors": list})
	})

	mux.HandleFunc("POST /api/rd/reset", func(w http.ResponseWriter, r *http.Request) {
		rdIn.close()
		selfIn.close()
		writeJSON(w, 200, map[string]string{"result": "ok"})
	})
}

func writeFrame(w io.Writer, jpg []byte) {
	fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpg))
	_, _ = w.Write(jpg)
	_, _ = w.Write([]byte("\r\n"))
}
