package main

// 多设备：一屏预览、分组、分组输入、批处理分发。
//
//	GET  /api/rd/shot?code=&w=&q=   抓一张对端当前画面当缩略图（预览网格用）
//	GET  /api/groups                读本机记的设备分组
//	POST /api/groups                改一台设备的分组（空组名＝移出分组）
//	POST /api/multi/key             把一段文字＋回车同时打进多台设备（分组输入，只打字不碰鼠标）
//	POST /api/multi/files           把本机一个文件/文件夹同时发到多台设备
//
// 预览走的是「开一条画面流→拿一帧→立刻关掉」，而不是常驻多路流：
// 二十台设备同时推流会把上行打死，缩略图不需要连贯画面。
// 分组输入刻意只做键盘文字：鼠标坐标在不同分辨率上换算必然点歪，
// 一按下去就是十几台机器同时点错地方，不能做成功能。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"yunremote/rd"
)

func (a *App) registerMulti(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rd/shot", func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" {
			http.Error(w, "缺 code", 400)
			return
		}
		if okPerm, permStr, managed := a.peerAuthz(r.Context(), code, "view"); managed && !okPerm {
			http.Error(w, "账号里这个设备没有给你画面权限（"+permStr+"）", 403)
			return
		}
		wd := atoiOr(r.URL.Query().Get("w"), 360)
		ql := atoiOr(r.URL.Query().Get("q"), 45)
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		tun, _, err := a.tunFor(ctx, code)
		if err != nil {
			http.Error(w, "通道没通："+err.Error(), 200)
			return
		}
		if tun == nil {
			http.Error(w, "抓图要对端：先选一台设备", 200)
			return
		}
		h := rd.Hello{Width: wd, Quality: ql, FPS: 1, Adapt: true}
		rc, err := rd.OpenScreen(ctx, tun, h)
		if err != nil {
			http.Error(w, err.Error(), 200)
			return
		}
		defer rc.Close()
		frame, err := rd.ReadFrame(rc)
		if err != nil || len(frame) == 0 {
			http.Error(w, "没拿到画面", 200)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(frame)
	})

	mux.HandleFunc("GET /api/groups", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		g := map[string]string{}
		for k, v := range a.cfg.Groups {
			g[k] = v
		}
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "groups": g})
	})

	mux.HandleFunc("POST /api/groups", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code  string `json:"code"`
			Group string `json:"group"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		in.Code = strings.TrimSpace(in.Code)
		if in.Code == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺识别码"})
			return
		}
		in.Group = strings.TrimSpace(in.Group)
		a.mu.Lock()
		if a.cfg.Groups == nil {
			a.cfg.Groups = map[string]string{}
		}
		if in.Group == "" {
			delete(a.cfg.Groups, in.Code)
		} else {
			a.cfg.Groups[in.Code] = in.Group
		}
		cfg := a.cfg
		a.mu.Unlock()
		if err := cfg.Save(); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "保存失败：" + err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "groups": cfg.Groups})
	})

	mux.HandleFunc("POST /api/multi/key", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Codes []string `json:"codes"`
			Text  string   `json:"text"`
			Enter bool     `json:"enter"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		text := strings.TrimSpace(in.Text)
		if text == "" || len(in.Codes) == 0 {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "要有文字和目标设备"})
			return
		}
		type res struct {
			Code string `json:"code"`
			OK   bool   `json:"ok"`
			Err  string `json:"err,omitempty"`
		}
		out := make([]res, 0, len(in.Codes))
		for _, code := range in.Codes {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			if okPerm, permStr, managed := a.peerAuthz(r.Context(), code, "control"); managed && !okPerm {
				out = append(out, res{Code: code, Err: "没有控制权限（" + permStr + "）"})
				continue
			}
			if err := a.broadcastKey(r.Context(), code, text, in.Enter); err != nil {
				out = append(out, res{Code: code, Err: err.Error()})
				continue
			}
			out = append(out, res{Code: code, OK: true})
		}
		a.logf("多设备：分组输入发往 %d 台机器（%d 字）", len(in.Codes), len([]rune(text)))
		a.addRecord("多设备", "分组输入", text, "已发送", fmt.Sprintf("%d 台", len(in.Codes)))
		writeJSON(w, 200, map[string]any{"ok": true, "results": out})
	})

	mux.HandleFunc("POST /api/multi/files", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Codes []string `json:"codes"`
			Src   string   `json:"src"`
			Dir   string   `json:"dir"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		in.Src = strings.TrimSpace(in.Src)
		if in.Src == "" || len(in.Codes) == 0 {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "要有文件和目标设备"})
			return
		}
		type res struct {
			Code  string `json:"code"`
			OK    bool   `json:"ok"`
			Files int    `json:"files"`
			Bytes int64  `json:"bytes"`
			Err   string `json:"err,omitempty"`
		}
		out := make([]res, 0, len(in.Codes))
		for _, code := range in.Codes {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			if okPerm, permStr, managed := a.peerAuthz(r.Context(), code, "file"); managed && !okPerm {
				out = append(out, res{Code: code, Err: "没有文件权限（" + permStr + "）"})
				continue
			}
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Hour)
			tun, _, err := a.tunFor(ctx, code)
			if err != nil {
				cancel()
				out = append(out, res{Code: code, Err: "通道没通：" + err.Error()})
				continue
			}
			if tun == nil {
				cancel()
				out = append(out, res{Code: code, Err: "这台是本机，跳过"})
				continue
			}
			files, bytes, perr := a.pushPath(ctx, tun, in.Src, in.Dir)
			cancel()
			if perr != nil {
				out = append(out, res{Code: code, Files: files, Bytes: bytes, Err: perr.Error()})
				continue
			}
			out = append(out, res{Code: code, OK: true, Files: files, Bytes: bytes})
		}
		a.logf("多设备：把 %s 分发到 %d 台机器", in.Src, len(in.Codes))
		a.addRecord("多设备", "批量分发", in.Src, "已发送", fmt.Sprintf("%d 台", len(in.Codes)))
		writeJSON(w, 200, map[string]any{"ok": true, "results": out})
	})
}

// broadcastKey 往一台机器的输入流里打一段文字（可选回车）。
func (a *App) broadcastKey(ctx context.Context, code, text string, enter bool) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tun, _, err := a.tunFor(cctx, code)
	if err != nil {
		return fmt.Errorf("通道没通：%w", err)
	}
	if tun == nil {
		return fmt.Errorf("这台是本机，跳过")
	}
	ic, err := rd.OpenInput(cctx, tun)
	if err != nil {
		return err
	}
	defer ic.Close()
	ev := rd.Event{T: "txt", S: text}
	raw, _ := json.Marshal(ev)
	if _, err := ic.Write(append(raw, '\n')); err != nil {
		return err
	}
	if enter {
		er, _ := json.Marshal(rd.Event{T: "k", K: "enter"})
		if _, err := ic.Write(append(er, '\n')); err != nil {
			return err
		}
	}
	return nil
}
