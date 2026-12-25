package main

// 摄像头录像在桌面端/手机端的入口。
//
// 录像本体在飞牛的 /vol1/1000/camera 下，由 node 用 ffmpeg 切片。
// 面板接口带令牌，浏览器不该看见令牌，所以这里做一层代理：
// 页面只认 /api/cam/list 与 /api/cam/file?cam=&file=，真正的鉴权在服务端完成。

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"yunremote/app/internal/core"
)

func (a *App) registerCam(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cam/list", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		root, cams, err := core.GetCameras(ctx, cfg.Hub, cfg.Token)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "root": root, "cameras": cams})
	})

	// 回放：原样把 Range 透给面板，浏览器才能拖进度条
	mux.HandleFunc("GET /api/cam/file", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		cam := r.URL.Query().Get("cam")
		file := r.URL.Query().Get("file")
		if cam == "" || file == "" {
			http.Error(w, "缺少参数", http.StatusBadRequest)
			return
		}
		url := core.CamFileURL(cfg.Hub, cfg.Token, cam, file)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
		if err != nil {
			http.Error(w, "请求构造失败", http.StatusInternalServerError)
			return
		}
		if rg := r.Header.Get("Range"); rg != "" {
			req.Header.Set("Range", rg)
		}
		client := &http.Client{Timeout: 0}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "连不上飞牛面板："+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "video/") {
			ct = "video/mp4"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}
