package main

// 剪贴板页的后端：本机 ↔ 对端，一段纯文本。
//
//	POST /api/clip/read   读对端剪贴板
//	POST /api/clip/write  把一段文本写进对端剪贴板

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"yunremote/clip"
)

func (a *App) registerClip(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/clip/read", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "剪贴板要选一台对端设备（本机的剪贴板直接 Ctrl+V 就行）"})
			return
		}
		text, err := clip.Get(ctx, tun)
		if err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("剪贴板：已取回对端内容（%d 字）", len([]rune(text)))
		writeJSON(w, 200, map[string]any{"ok": true, "text": text})
	})

	mux.HandleFunc("POST /api/clip/write", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text string `json:"text"`
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, clip.MaxBytes+1024))
		if err := json.Unmarshal(body, &in); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "请求格式错误"})
			return
		}
		if len(in.Text) > clip.MaxBytes {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "内容超过 1 MB，请走「文件」页"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "剪贴板要选一台对端设备（本机的剪贴板直接 Ctrl+V 就行）"})
			return
		}
		if err := clip.Set(ctx, tun, in.Text); err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("剪贴板：已写入对端（%d 字）", len([]rune(in.Text)))
		writeJSON(w, 200, map[string]any{"ok": true})
	})
}
