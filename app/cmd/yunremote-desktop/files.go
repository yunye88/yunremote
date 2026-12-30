package main

// 文件页的后端：本机界面 ↔ 对端文件系统，中间靠 xfer 模块顺着通道搬字节。
//
//	GET  /api/xfer/roots      对端允许的范围（其实和本机配置同源，先给界面兜底用）
//	GET  /api/xfer/list       列对端目录
//	GET  /api/xfer/download   从对端下载一个文件（浏览器直接存盘）
//	POST /api/xfer/upload     把浏览器选的文件写进对端目录
//
// 为什么浏览器那条路走本机 HTTP：手机上只有浏览器，没有原生客户端，
// 让浏览器对着本机界面收发，再由本机顺着通道搬，是唯一不用额外协议的做法。

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"yunremote/xfer"
)

func (a *App) xferRoots() []string {
	a.mu.Lock()
	roots := append([]string(nil), a.cfg.XferRoots...)
	a.mu.Unlock()
	if len(roots) == 0 {
		roots = xfer.DefaultRoots()
	}
	return roots
}

func (a *App) registerXfer(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/xfer/roots", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		on := a.cfg.XferOn
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "roots": a.xferRoots(), "on": on})
	})

	mux.HandleFunc("GET /api/xfer/list", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "这个接口要对端：先选一台设备（本机内容走本机文件页）"})
			return
		}
		resp, err := xfer.List(ctx, tun, path)
		if err != nil {
			a.dropTun()
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "list": resp})
	})

	mux.HandleFunc("GET /api/xfer/download", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSON(w, 400, map[string]string{"error": "缺少 path"})
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "这个接口要对端：先选一台设备（本机内容走本机文件页）"})
			return
		}
		rc, size, err := xfer.Open(ctx, tun, path)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		defer rc.Close()
		name := filepath.Base(path)
		w.Header().Set("Content-Type", "application/octet-stream")
		if size > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		n, _ := io.Copy(w, rc)
		a.logf("文件：下载 %s（%.1f MB）", name, float64(n)/1048576)
		a.addRecord("文件", "下载", name, "成功", fmt.Sprintf("%.1f MB", float64(n)/1048576))
	})

	mux.HandleFunc("POST /api/xfer/upload", func(w http.ResponseWriter, r *http.Request) {
		dir := r.URL.Query().Get("dir")
		name := filepath.Base(r.URL.Query().Get("name"))
		if name == "" || name == "." {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少文件名"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "这个接口要对端：先选一台设备（本机内容走本机文件页）"})
			return
		}
		var body io.Reader = r.Body
		size := r.ContentLength
		var tmp string
		if size <= 0 {
			// 浏览器没给长度（分块上传）：先落到本机临时文件，拿到准确字节数再发
			f, terr := os.CreateTemp("", "yr-up-*")
			if terr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "写临时文件失败：" + terr.Error()})
				return
			}
			tmp = f.Name()
			n, cerr := io.Copy(f, r.Body)
			f.Close()
			defer os.Remove(tmp)
			if cerr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "读上传内容失败：" + cerr.Error()})
				return
			}
			rf, oerr := os.Open(tmp)
			if oerr != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": oerr.Error()})
				return
			}
			defer rf.Close()
			body = rf
			size = n
		}
		if err := xfer.Put(ctx, tun, dir, name, size, body); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("文件：已上传 %s（%.1f MB）到 %s", name, float64(size)/1048576, dir)
		a.addRecord("文件", "上传", name, "成功", fmt.Sprintf("%.1f MB → %s", float64(size)/1048576, dir))
		writeJSON(w, 200, map[string]any{"ok": true, "size": size})
	})

	mux.HandleFunc("POST /api/xfer/mkdir", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少 path"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		tun, _, err := a.tunFor(ctx, r.URL.Query().Get("code"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		if tun == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "这个接口要对端：先选一台设备（本机内容走本机文件页）"})
			return
		}
		if err := xfer.Mkdir(ctx, tun, path); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "path": path})
	})
}
