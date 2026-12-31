package main

// media.go —— 高清画面（H.265 / H.264 / AV1 硬编）的对外接口。
//
// 老路子 /api/rd/stream 还是 MJPEG，一帧一帧给图片；这里是「真视频」：
// 被控端 ffmpeg 抓屏 → 显卡编码 → fMP4 分片顺着通道推回来，
// 页面用 MediaSource 播，帧率能到 60~144，码率也可调。
//
//	GET /api/media/caps              本机能用哪些编码器、几块屏、能抓哪些声音
//	GET /api/media/stream?code=...   高清画面流（video/mp4 分片，边收边播）

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"yunremote/media"
	"yunremote/rd"
)

func (a *App) registerMedia(mux *http.ServeMux) {
	// 能力探测：界面上的编码器下拉、帧率上限、音频设备都由这里决定
	mux.HandleFunc("GET /api/media/caps", func(w http.ResponseWriter, r *http.Request) {
		force := r.URL.Query().Get("force") == "1"
		caps := media.Probe(force)
		mons := rd.Monitors()
		writeJSON(w, 200, map[string]any{
			"ok":       true,
			"ffmpeg":   caps.FFmpeg,
			"version":  caps.Version,
			"codecs":   caps.Codecs,
			"max_fps":  caps.MaxFPS,
			"audio":    caps.Audio,
			"monitors": mons,
			"error":    caps.Err,
		})
	})

	// 高清画面：协商编码后把 fMP4 分片原样吐给浏览器
	mux.HandleFunc("GET /api/media/stream", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		atoi := func(key string, def int) int {
			if v := q.Get(key); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					return n
				}
			}
			return def
		}
		req := media.Request{
			Accept:   splitList(q.Get("accept")),
			Codec:    strings.TrimSpace(q.Get("codec")),
			FPS:      atoi("fps", 60),
			Bitrate:  atoi("bitrate", 8000),
			MaxWidth: atoi("maxw", 0),
			Monitor:  atoi("mon", 1) - 1,
			Audio:    q.Get("audio") == "1",
			AudioDev: strings.TrimSpace(q.Get("audio_dev")),
			// raw=annexb：裸 H.264，给手机原生硬解用（浏览器仍然走 fMP4 + MSE）
			Raw: strings.TrimSpace(q.Get("raw")),
		}
		if req.Monitor < 0 {
			req.Monitor = 0
		}

		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()

		self, code := a.wantSelf(q.Get("code"))
		flusher, _ := w.(http.Flusher)
		buf := make([]byte, 64<<10)

		writeHead := func(rep media.Reply) {
			w.Header().Set("Content-Type", rep.MIME)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-YR-Codec", rep.Codec)
			w.Header().Set("X-YR-Encoder", rep.Encoder)
			w.Header().Set("X-YR-Width", strconv.Itoa(rep.Width))
			w.Header().Set("X-YR-Height", strconv.Itoa(rep.Height))
			w.Header().Set("X-YR-FPS", strconv.Itoa(rep.FPS))
			w.Header().Set("X-YR-HW", map[bool]string{true: "1", false: "0"}[rep.HW])
			if rep.Raw != "" {
				w.Header().Set("X-YR-Raw", rep.Raw)
			}
			w.WriteHeader(200)
			if flusher != nil {
				flusher.Flush()
			}
		}

		if !self {
			// 对端观看：同一套权限，一条流走到底（对端自己有它的重连逻辑）
			{
				actx, acancel := context.WithTimeout(r.Context(), 8*time.Second)
				allow, perms, managed := a.peerAuthz(actx, code, "view")
				acancel()
				if managed && !allow {
					writeJSON(w, 200, map[string]any{"ok": false, "error": "账号里没有这台设备的观看权限（当前：" + perms + "）"})
					return
				}
			}
			tun, terr := a.tun(ctx)
			if terr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "通道建立失败：" + terr.Error()})
				return
			}
			stream, err := media.Open(ctx, tun, req)
			if err != nil {
				a.dropTun()
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			defer stream.Close()
			rep := stream.Reply()
			writeHead(rep)
			a.logf("远控媒体：画面流已连通（%s/%s %dx%d@%d，%s）",
				rep.Codec, rep.Encoder, rep.Width, rep.Height, rep.FPS,
				map[bool]string{true: "硬件编码", false: "软件编码"}[rep.HW])
			for {
				n, rerr := stream.Read(buf)
				if n > 0 {
					if _, werr := w.Write(buf[:n]); werr != nil {
						break
					}
					if flusher != nil {
						flusher.Flush()
					}
				}
				if rerr != nil {
					if rerr != io.EOF {
						a.logf("远控媒体：画面流中断 %v", rerr)
					}
					break
				}
			}
			return
		}

		// 本机直出：锁屏不该把连接断掉。
		// Windows 锁屏或弹 UAC 时，系统不再给桌面画面，ffmpeg 抓屏会直接退出。
		// 老做法是跟着关连接，手机端就只看到「画面流断开 + 点这里重试」，人要亲自跑一趟电脑。
		// 这里改成：连接一直留着，锁屏期间发保活帧，桌面回来就无缝换一个新的 ffmpeg。
		stopAwake := rd.KeepAwake()
		defer stopAwake()

		// 保活帧用 AUD（NAL 9）：客户端切 NAL 时会把它当「与画面无关」忽略掉，
		// 但足以让它的读超时不过期，连接就不会断。
		keepAlive := func() bool {
			if _, err := w.Write([]byte{0, 0, 0, 1, 9, 0xF0}); err != nil {
				return false
			}
			if flusher != nil {
				flusher.Flush()
			}
			return true
		}

		var (
			wrote  bool
			locked int
			failed int
		)
		for {
			if r.Context().Err() != nil {
				return
			}
			if !rd.UserDesktopAvailable() {
				if wrote && !keepAlive() {
					return
				}
				locked++
				if locked == 1 || locked%15 == 0 {
					a.logf("远控媒体：电脑锁屏中，画面暂停，等解锁（已 %d 秒）", locked*2)
				}
				if locked > 900 { // 约 30 分钟：人走了，别把连接和 goroutine 挂着
					a.logf("远控媒体：锁屏超过 30 分钟，收掉这条画面流")
					return
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(2 * time.Second):
				}
				continue
			}
			stream, err := media.OpenLocal(ctx, req, a.logf)
			if err != nil {
				failed++
				if !wrote {
					writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				a.logf("远控媒体：重新起流失败（第 %d 次）%v", failed, err)
				if failed >= 5 {
					a.logf("远控媒体：连续起流失败，收掉画面流")
					return
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(1500 * time.Millisecond):
				}
				continue
			}
			failed = 0
			rep := stream.Reply()
			if !wrote {
				writeHead(rep)
				wrote = true
				a.logf("远控媒体：画面流已连通（%s/%s %dx%d@%d，%s）",
					rep.Codec, rep.Encoder, rep.Width, rep.Height, rep.FPS,
					map[bool]string{true: "硬件编码", false: "软件编码"}[rep.HW])
			} else {
				locked = 0
				a.logf("远控媒体：画面已恢复（%s/%s %dx%d@%d）",
					rep.Codec, rep.Encoder, rep.Width, rep.Height, rep.FPS)
			}
			for {
				n, rerr := stream.Read(buf)
				if n > 0 {
					if _, werr := w.Write(buf[:n]); werr != nil {
						stream.Close()
						return
					}
					if flusher != nil {
						flusher.Flush()
					}
				}
				if rerr != nil {
					if rerr != io.EOF {
						a.logf("远控媒体：这一段画面流结束 %v", rerr)
					}
					break
				}
			}
			stream.Close()
			if r.Context().Err() != nil {
				return
			}
			// 客户端还连着：多半是锁屏或切换桌面把 ffmpeg 顶掉了，歇一下就重来
			select {
			case <-r.Context().Done():
				return
			case <-time.After(700 * time.Millisecond):
			}
		}
	})

	// 媒体诊断：把探测结果原样吐出来，出问题时好对日志
	mux.HandleFunc("GET /api/media/diag", func(w http.ResponseWriter, r *http.Request) {
		caps := media.Probe(true)
		raw, _ := json.MarshalIndent(caps, "", "  ")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(raw)
	})
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var _ = fmt.Sprintf
