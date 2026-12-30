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
		}
		if req.Monitor < 0 {
			req.Monitor = 0
		}

		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()

		var (
			stream *media.Stream
			err    error
		)
		self, code := a.wantSelf(q.Get("code"))
		if self {
			stream, err = media.OpenLocal(ctx, req, a.logf)
		} else {
			// 和对端观看同一套权限：账号里没给这台设备观看权，就不给画面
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
			stream, err = media.Open(ctx, tun, req)
			if err != nil {
				a.dropTun()
			}
		}
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		defer stream.Close()

		rep := stream.Reply()
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", rep.MIME)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-YR-Codec", rep.Codec)
		w.Header().Set("X-YR-Encoder", rep.Encoder)
		w.Header().Set("X-YR-Width", strconv.Itoa(rep.Width))
		w.Header().Set("X-YR-Height", strconv.Itoa(rep.Height))
		w.Header().Set("X-YR-FPS", strconv.Itoa(rep.FPS))
		w.Header().Set("X-YR-HW", map[bool]string{true: "1", false: "0"}[rep.HW])
		w.WriteHeader(200)
		if flusher != nil {
			flusher.Flush()
		}
		a.logf("远控媒体：画面流已连通（%s/%s %dx%d@%d，%s）",
			rep.Codec, rep.Encoder, rep.Width, rep.Height, rep.FPS,
			map[bool]string{true: "硬件编码", false: "软件编码"}[rep.HW])

		buf := make([]byte, 64<<10)
		var total int64
		start := time.Now()
		for {
			n, rerr := stream.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					break
				}
				total += int64(n)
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
		if el := time.Since(start).Seconds(); el > 1 {
			a.logf("远控媒体：画面流结束，%.1f MB / 平均 %.0f kbps", float64(total)/1048576, float64(total)*8/1000/el)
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
