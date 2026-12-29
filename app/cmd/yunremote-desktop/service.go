package main

// 后台服务（4.0）：设置页要能看到"这台电脑上的雲远程现在是什么状态"，
// 并且能一键重启后台（重连账号、重建通道、重载被控/文件服务），不用退出软件。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"yunremote/app/internal/core"
)

// serviceStatus 汇总一次状态，字段名直接对应界面上的行。
func (a *App) serviceStatus(ctx context.Context) map[string]any {
	a.mu.Lock()
	cfg := a.cfg
	logs := append([]string(nil), a.logs...)
	startAt := a.startAt
	lastKind := a.lastKind
	serveOn := a.serveOn
	lastErr := a.lastErr
	a.mu.Unlock()

	acctBase, acctWAN := a.acctBase()
	acctHealth := "未登录"
	if cfg.AccountToken != "" {
		cl := &http.Client{Timeout: 2 * time.Second}
		if resp, err := cl.Get(acctBase + "/api/health"); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<10))
			resp.Body.Close()
			var h struct {
				OK      bool   `json:"ok"`
				Mode    string `json:"mode"`
				Version string `json:"version"`
			}
			if json.Unmarshal(body, &h) == nil && h.OK {
				acctHealth = "在线（" + h.Mode + " v" + h.Version + "）"
			} else {
				acctHealth = "应答异常"
			}
		} else {
			acctHealth = "连不上：" + err.Error()
		}
	}

	hubHealth := "未知"
	if cfg.Hub != "" {
		cl := &http.Client{Timeout: 2 * time.Second}
		if resp, err := cl.Get(cfg.Hub + "/api/health"); err == nil {
			resp.Body.Close()
			hubHealth = "在线"
		} else {
			hubHealth = "连不上"
		}
	}

	tail := logs
	if len(tail) > 12 {
		tail = tail[len(tail)-12:]
	}
	up := int64(0)
	if !startAt.IsZero() {
		up = int64(time.Since(startAt).Seconds())
	}

	return map[string]any{
		"ok":         true,
		"version":    core.Version,
		"uptime":     up,
		"code":       a.dev.Code,
		"name":       cfg.DeviceName,
		"account":    map[string]any{"base": acctBase, "wan": acctWAN, "health": acctHealth, "user": cfg.AccountUser, "role": cfg.AccountRole},
		"hub":        map[string]any{"url": cfg.Hub, "health": hubHealth, "last_kind": lastKind},
		"serve":      map[string]any{"on": serveOn, "rd_on": cfg.RdOn, "rd_input": cfg.RdInput},
		"xfer":       map[string]any{"on": cfg.XferOn},
		"lan":        map[string]any{"on": cfg.LanOn, "access_code": cfg.AccessCode},
		"last_error": lastErr,
		"logs":       tail,
	}
}

// restartService 一键重启后台：重连会合服务器、重建被控/文件服务、清掉设备缓存。
// 界面里的窗口和本地 HTTP 不动，所以不会闪退，只是后台各部件重新来一遍。
func (a *App) restartService(ctx context.Context) map[string]any {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()

	a.applyServe(ctx, cfg, cfg.ServeOn)
	a.applySocks(ctx, cfg, cfg.SocksOn)
	a.applyForwards(ctx, cfg)
	a.client = core.NewClient(cfg.Hub, cfg.Token, cfg.DialCode(a.dev.Code), a.logf)
	acctDevCache.invalidate()
	acctBaseCache.mu.Lock()
	acctBaseCache.base, acctBaseCache.at = "", time.Time{}
	acctBaseCache.mu.Unlock()

	a.logf("后台服务已重启（被控 %v / 文件 %v / 通道 %s）", cfg.ServeOn, cfg.XferOn, cfg.Hub)
	a.addRecord("后台", a.dev.Code, cfg.DeviceName, "成功", "后台服务已重启")
	return map[string]any{"ok": true, "note": "后台服务已重启"}
}

// registerService 挂 /api/service/* 与 /api/records。
func (a *App) registerService(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/service/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		writeJSON(w, 200, a.serviceStatus(ctx))
	})

	mux.HandleFunc("POST /api/service/restart", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		writeJSON(w, 200, a.restartService(ctx))
	})

	mux.HandleFunc("GET /api/records", func(w http.ResponseWriter, r *http.Request) {
		limit := 60
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limit = n
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "records": loadRecords(limit)})
	})
}
