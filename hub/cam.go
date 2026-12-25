package main

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 摄像头录像的浏览与回放。
//
// 录像由飞牛上的 yunremote-node 用 ffmpeg 切片写到 CamRoot/<摄像头名>/*.mp4，
// 面板这边只负责列目录、把文件以支持 Range 的方式吐出去（这样浏览器能拖进度条）。
// 面板本身不碰摄像头，node 停了录像就停，互不影响。

type camClip struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

type camEntry struct {
	Name  string    `json:"name"`
	Files int       `json:"files"`
	Bytes int64     `json:"bytes"`
	Last  string    `json:"last,omitempty"`
	Clips []camClip `json:"clips"`
}

func camRoot() string {
	if strings.TrimSpace(cfg.CamRoot) != "" {
		return cfg.CamRoot
	}
	return "/vol1/1000/camera"
}

func safeJoin(root, name string) (string, bool) {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	p := filepath.Join(root, name)
	// 再确认落点没跑出根目录（防 ../ 之类）
	rel, err := filepath.Rel(root, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return p, true
}

func listCameras(root string) []camEntry {
	ents, err := os.ReadDir(root)
	if err != nil {
		return []camEntry{}
	}
	out := make([]camEntry, 0, len(ents))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		files, _ := os.ReadDir(dir)
		entry := camEntry{Name: e.Name(), Clips: []camClip{}}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".mp4") {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			entry.Files++
			entry.Bytes += info.Size()
			entry.Clips = append(entry.Clips, camClip{Name: f.Name(), Size: info.Size(), Mod: info.ModTime().Unix()})
		}
		sort.Slice(entry.Clips, func(i, j int) bool { return entry.Clips[i].Mod > entry.Clips[j].Mod })
		if len(entry.Clips) > 200 { // 界面只看最近 200 段
			entry.Clips = entry.Clips[:200]
		}
		if len(entry.Clips) > 0 {
			entry.Last = entry.Clips[0].Name
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func registerCam(mux *http.ServeMux) {
	// 列摄像头与最近录像
	mux.HandleFunc("GET /api/cam/list", guard(func(w http.ResponseWriter, r *http.Request) {
		root := camRoot()
		writeJSON(w, http.StatusOK, map[string]any{
			"root":    root,
			"cameras": listCameras(root),
		})
	}))

	// 回放单个文件（支持 Range，浏览器能拖进度）
	mux.HandleFunc("GET /api/cam/file", guard(func(w http.ResponseWriter, r *http.Request) {
		root := camRoot()
		cam := r.URL.Query().Get("cam")
		file := r.URL.Query().Get("file")
		dir, ok := safeJoin(root, cam)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "摄像头名不合法"})
			return
		}
		p, ok := safeJoin(dir, file)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "文件名不合法"})
			return
		}
		if _, err := os.Stat(p); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "录像不存在"})
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeFile(w, r, p)
	}))

	// 按月统计占用，界面用来提示容量
	mux.HandleFunc("GET /api/cam/usage", guard(func(w http.ResponseWriter, r *http.Request) {
		root := camRoot()
		var total int64
		var files int
		for _, c := range listCameras(root) {
			total += c.Bytes
			files += c.Files
		}
		writeJSON(w, http.StatusOK, map[string]any{"root": root, "bytes": total, "files": files})
	}))
}
