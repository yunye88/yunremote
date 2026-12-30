package main

// 文件页的左半边：本机磁盘。
//
//	GET  /api/files/roots     本机盘符与用户目录
//	GET  /api/files/list      列本机目录（结构和对端 ListResp 一致，前端两栏共用一套渲染）
//	GET  /api/files/download  从本机取一个文件（浏览器直接存盘）
//	POST /api/files/upload    把浏览器选的文件写进本机目录
//	POST /api/files/mkdir     在本机建目录
//	POST /api/files/push      本机 → 对端（服务端直接顺着通道搬，不过浏览器）
//	POST /api/files/pull      对端 → 本机（同上）
//
// push / pull 是双栏拖放真正干活的接口：字节在两台机器之间直传，
// 浏览器只负责递一句「把这个搬到那里」，所以千兆局域网能跑满通道带宽。
// 本机这半边同样受「允许的根目录」约束，避免手滑写到系统目录里去。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"yunremote/channel"
	"yunremote/xfer"
)

func (a *App) localRoots() []string {
	var out []string
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			p := string(c) + ":\\"
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				out = append(out, p)
			}
		}
	} else {
		out = append(out, "/")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, home)
	}
	return out
}

type moveReq struct {
	Code string `json:"code"`
	Src  string `json:"src"`
	Path string `json:"path"`
	Dir  string `json:"dir"`
}

func (a *App) registerLocalFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/files/roots", func(w http.ResponseWriter, r *http.Request) {
		home, _ := os.UserHomeDir()
		writeJSON(w, 200, map[string]any{"ok": true, "roots": a.localRoots(), "home": home})
	})

	mux.HandleFunc("GET /api/files/list", func(w http.ResponseWriter, r *http.Request) {
		roots := a.localRoots()
		raw := strings.TrimSpace(r.URL.Query().Get("path"))
		if raw == "" {
			if home, err := os.UserHomeDir(); err == nil {
				raw = home
			}
		}
		target, err := xfer.Resolve(roots, raw)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "roots": roots})
			return
		}
		st, serr := os.Stat(target)
		if serr != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "打不开：" + serr.Error(), "roots": roots, "path": target})
			return
		}
		if !st.IsDir() {
			target = filepath.Dir(target)
		}
		ents, derr := os.ReadDir(target)
		if derr != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": derr.Error(), "roots": roots, "path": target})
			return
		}
		resp := xfer.ListResp{Path: target, Roots: roots}
		if parent := filepath.Dir(target); parent != target {
			if _, err := xfer.Resolve(roots, parent); err == nil {
				resp.Parent = parent
			}
		}
		for _, e := range ents {
			info, ierr := e.Info()
			if ierr != nil {
				continue
			}
			it := xfer.Entry{Name: e.Name(), Dir: e.IsDir(), Size: info.Size(), Mod: info.ModTime()}
			if e.Type()&os.ModeSymlink != 0 {
				it.Link = true
			}
			if !it.Dir && !it.Link && !e.Type().IsRegular() {
				continue
			}
			resp.Entries = append(resp.Entries, it)
		}
		sort.Slice(resp.Entries, func(i, j int) bool {
			if resp.Entries[i].Dir != resp.Entries[j].Dir {
				return resp.Entries[i].Dir
			}
			return strings.ToLower(resp.Entries[i].Name) < strings.ToLower(resp.Entries[j].Name)
		})
		writeJSON(w, 200, map[string]any{"ok": true, "list": resp})
	})

	mux.HandleFunc("GET /api/files/download", func(w http.ResponseWriter, r *http.Request) {
		roots := a.localRoots()
		target, err := xfer.Resolve(roots, r.URL.Query().Get("path"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		f, oerr := os.Open(target)
		if oerr != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": oerr.Error()})
			return
		}
		defer f.Close()
		st, serr := f.Stat()
		if serr != nil || st.IsDir() {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "这不是一个文件"})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+pathEscape(filepath.Base(target)))
		http.ServeContent(w, r, filepath.Base(target), st.ModTime(), f)
	})

	mux.HandleFunc("POST /api/files/upload", func(w http.ResponseWriter, r *http.Request) {
		roots := a.localRoots()
		dir := strings.TrimSpace(r.URL.Query().Get("dir"))
		name := filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
		if name == "" || name == "." || name == ".." {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少文件名"})
			return
		}
		target, err := xfer.Resolve(roots, filepath.Join(dir, name))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := xfer.Writable(roots, target); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		tmp := target + ".part"
		f, cerr := os.Create(tmp)
		if cerr != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": cerr.Error()})
			return
		}
		n, cpErr := io.Copy(f, r.Body)
		f.Close()
		if cpErr != nil {
			os.Remove(tmp)
			writeJSON(w, 200, map[string]any{"ok": false, "error": "写入中断：" + cpErr.Error()})
			return
		}
		if err := os.Rename(tmp, target); err != nil {
			os.Remove(tmp)
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("文件：本机收到 %s（%.1f MB）", name, float64(n)/1048576)
		writeJSON(w, 200, map[string]any{"ok": true, "size": n, "path": target})
	})

	mux.HandleFunc("POST /api/files/mkdir", func(w http.ResponseWriter, r *http.Request) {
		roots := a.localRoots()
		target, err := xfer.Resolve(roots, r.URL.Query().Get("path"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := xfer.Writable(roots, target); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "path": target})
	})

	mux.HandleFunc("POST /api/files/push", func(w http.ResponseWriter, r *http.Request) {
		var m moveReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&m); err != nil {
			writeJSON(w, 400, map[string]string{"error": "请求格式错误"})
			return
		}
		m.Src = strings.TrimSpace(m.Src)
		if m.Src == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少要传的文件"})
			return
		}
		if _, err := xfer.Resolve(a.localRoots(), m.Src); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx := r.Context()
		tun, _, err := a.tunFor(ctx, m.Code)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		files, bytes, err := a.pushPath(ctx, tun, m.Src, m.Dir)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "files": files, "bytes": bytes})
			return
		}
		a.logf("文件：本机 → 对端 %s（%d 个文件，%.1f MB）", m.Src, files, float64(bytes)/1048576)
		a.addRecord("文件", "本机→对端", filepath.Base(m.Src), "成功",
			fmt.Sprintf("%d 个文件 %.1f MB → %s", files, float64(bytes)/1048576, m.Dir))
		writeJSON(w, 200, map[string]any{"ok": true, "files": files, "bytes": bytes})
	})

	mux.HandleFunc("POST /api/files/pull", func(w http.ResponseWriter, r *http.Request) {
		var m moveReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&m); err != nil {
			writeJSON(w, 400, map[string]string{"error": "请求格式错误"})
			return
		}
		m.Path = strings.TrimSpace(m.Path)
		if m.Path == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少要拉的文件"})
			return
		}
		ctx := r.Context()
		tun, _, err := a.tunFor(ctx, m.Code)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "通道没通：" + err.Error()})
			return
		}
		files, bytes, err := a.pullPath(ctx, tun, m.Path, m.Dir)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "files": files, "bytes": bytes})
			return
		}
		a.logf("文件：对端 → 本机 %s（%d 个文件，%.1f MB）", m.Path, files, float64(bytes)/1048576)
		a.addRecord("文件", "对端→本机", filepath.Base(strings.ReplaceAll(m.Path, "\\", "/")), "成功",
			fmt.Sprintf("%d 个文件 %.1f MB → %s", files, float64(bytes)/1048576, m.Dir))
		writeJSON(w, 200, map[string]any{"ok": true, "files": files, "bytes": bytes})
	})
}

// pushPath 把一个文件或整个目录从本机送到对端的 dir 下。
func (a *App) pushPath(ctx context.Context, tun *channel.Tunnel, src, dir string) (int, int64, error) {
	st, err := os.Stat(src)
	if err != nil {
		return 0, 0, err
	}
	if st.IsDir() {
		dst := joinSlash(dir, st.Name())
		if err := xfer.Mkdir(ctx, tun, dst); err != nil {
			return 0, 0, err
		}
		ents, err := os.ReadDir(src)
		if err != nil {
			return 0, 0, err
		}
		var files int
		var bytes int64
		for _, e := range ents {
			n, b, err := a.pushPath(ctx, tun, filepath.Join(src, e.Name()), dst)
			files += n
			bytes += b
			if err != nil {
				return files, bytes, err
			}
		}
		return files, bytes, nil
	}
	f, err := os.Open(src)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	if err := xfer.Put(ctx, tun, dir, st.Name(), st.Size(), f); err != nil {
		return 0, 0, err
	}
	return 1, st.Size(), nil
}

// pullPath 把对端一个文件或整个目录拉到本机 dir 下。
func (a *App) pullPath(ctx context.Context, tun *channel.Tunnel, remote, dir string) (int, int64, error) {
	if isDir, err := a.remoteIsDir(ctx, tun, remote); err == nil && isDir {
		list, lerr := xfer.List(ctx, tun, remote)
		if lerr != nil {
			return 0, 0, lerr
		}
		base := baseSlash(remote)
		localDir := filepath.Join(dir, base)
		if err := os.MkdirAll(localDir, 0o755); err != nil {
			return 0, 0, err
		}
		var files int
		var bytes int64
		for _, e := range list.Entries {
			if e.Link {
				continue
			}
			n, b, err := a.pullPath(ctx, tun, joinSlash(remote, e.Name), localDir)
			files += n
			bytes += b
			if err != nil {
				return files, bytes, err
			}
		}
		return files, bytes, nil
	}

	rc, _, err := xfer.Open(ctx, tun, remote)
	if err != nil {
		return 0, 0, err
	}
	defer rc.Close()
	name := baseSlash(remote)
	if name == "" {
		name = "download.bin"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, 0, err
	}
	target := filepath.Join(dir, name)
	tmp := target + ".part"
	f, cerr := os.Create(tmp)
	if cerr != nil {
		return 0, 0, cerr
	}
	n, cpErr := io.Copy(f, rc)
	f.Close()
	if cpErr != nil {
		os.Remove(tmp)
		return 0, n, cpErr
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return 0, n, err
	}
	return 1, n, nil
}

// remoteIsDir 判断对端路径是目录还是文件。
func (a *App) remoteIsDir(ctx context.Context, tun *channel.Tunnel, path string) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := xfer.List(cctx, tun, path)
	if err != nil {
		return false, err
	}
	if list == nil || list.Path == "" {
		return false, nil
	}
	return strings.EqualFold(trimSlash(list.Path), trimSlash(path)), nil
}

func joinSlash(dir, name string) string {
	d := strings.TrimRight(strings.TrimSpace(dir), "/\\")
	if d == "" {
		return name
	}
	return d + "/" + name
}

func baseSlash(p string) string {
	p = trimSlash(p)
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func trimSlash(p string) string {
	return strings.TrimRight(strings.TrimSpace(p), "/\\")
}

func pathEscape(s string) string { return url.PathEscape(s) }
