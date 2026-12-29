package main

// 设备（4.0）：界面从「设备目录」点进某台设备后，把要连的那台记下来，
// 再把它自己的访问码记在本机（访问码只在被控端那边有效，账号库里不放这种东西）。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (a *App) registerDeviceRoutes(mux *http.ServeMux) {
	// 选中一台设备：写进配置的 peer_code，之后看画面/传文件都打它
	mux.HandleFunc("POST /api/device/select", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		code := strings.TrimSpace(in.Code)
		a.mu.Lock()
		a.cfg.PeerCode = code
		cfg := a.cfg
		a.mu.Unlock()
		if err := cfg.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		a.logf("已选中设备：%s", code)
		writeJSON(w, 200, map[string]any{"ok": true, "peer_code": code})
	})

	// 记一台设备的访问码（本机自己那台直接用 access_code，不经过这里）
	mux.HandleFunc("POST /api/device/access", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code   string `json:"code"`
			Access string `json:"access"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		code := strings.TrimSpace(in.Code)
		if code == "" {
			writeJSON(w, 400, map[string]string{"error": "缺少设备识别码"})
			return
		}
		a.mu.Lock()
		if a.cfg.PeerCodes == nil {
			a.cfg.PeerCodes = map[string]string{}
		}
		if v := strings.TrimSpace(in.Access); v == "" {
			delete(a.cfg.PeerCodes, code)
		} else {
			a.cfg.PeerCodes[code] = v
		}
		cfg := a.cfg
		a.mu.Unlock()
		if err := cfg.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "access": cfg.PeerCodes[code]})
	})
}
