package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 管理台接口：只有 admin 令牌能用。桌面端「账号」页用的是同源接口，
// 这里补的是"管理整个节点"的那一套——全量设备、全量会话、设置项、备份、清理。

// adminRoutes 把管理台的接口挂到 mux 上（在 Handler 里调用）。
func (s *Server) adminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/overview", s.admin(s.adminOverview))
	mux.HandleFunc("GET /api/admin/devices", s.admin(s.adminDevices))
	mux.HandleFunc("DELETE /api/admin/devices/{id}", s.admin(s.adminDeleteDevice))
	mux.HandleFunc("GET /api/admin/sessions", s.admin(s.adminSessions))
	mux.HandleFunc("DELETE /api/admin/sessions/{id}", s.admin(s.adminKillSession))
	mux.HandleFunc("GET /api/admin/grants", s.admin(s.adminGrants))
	mux.HandleFunc("DELETE /api/admin/grants/{id}", s.admin(s.adminDeleteGrant))
	mux.HandleFunc("GET /api/admin/settings", s.admin(s.adminGetSettings))
	mux.HandleFunc("POST /api/admin/settings", s.admin(s.adminSetSettings))
	mux.HandleFunc("POST /api/admin/password", s.admin(s.adminSetOwnPassword))
	mux.HandleFunc("POST /api/admin/purge", s.admin(s.adminPurge))
	mux.HandleFunc("GET /api/admin/backups", s.admin(s.adminListBackups))
	mux.HandleFunc("POST /api/admin/backups", s.admin(s.adminMakeBackup))
	mux.HandleFunc("GET /api/admin/backups/{name}", s.admin(s.adminDownloadBackup))
	// 4.0：管理员给成员补发恢复码（成员忘了恢复码时用）
	mux.HandleFunc("POST /api/admin/users/{id}/recovery", s.admin(s.adminRotateRecovery))
}

// backupDir 备份落在账号库同级目录的 backups/ 下，卸载重装也不丢。
func (s *Server) backupDir() string {
	dir := filepath.Dir(s.st.DBFilePath())
	if dir == "" || dir == "." {
		dir = "."
	}
	return filepath.Join(dir, "backups")
}

// adminOverview 概览：节点是谁、开了多久、库里有多少东西。
func (s *Server) adminOverview(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	stats, _ := s.st.Stats()
	auditN, _ := s.st.CountAudit()
	settings, _ := s.allSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  s.ver,
		"mode":     s.mode,
		"master":   s.masterURL,
		"listen":   s.listen,
		"tls":      s.tlsAddr,
		"uptime":   int64(time.Since(s.started).Seconds()),
		"db_path":  s.st.DBFilePath(),
		"db_size":  s.st.DBSize(),
		"audit":    auditN,
		"stats":    stats,
		"settings": settings,
		"now":      time.Now().Unix(),
	})
}

// allSettings 一次读全，前端不用挨个问。
func (s *Server) allSettings() (map[string]string, error) {
	keys := []string{"node_name", "node_mode", "master_url", "allow_register", "allow_claim", "allow_signup", "audit_keep"}
	out := map[string]string{}
	for _, k := range keys {
		v, err := s.st.GetSetting(k)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func (s *Server) adminDevices(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	list, err := s.st.ListAllDevices()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取设备失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

func (s *Server) adminDeleteDevice(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "设备 id 不正确")
		return
	}
	if err := s.st.DeleteDevice(id, 0); err != nil { // ownerID=0 → 不校验归属，管理员可删任意设备
		if errors.Is(err, ErrNotFound) {
			fail(w, http.StatusNotFound, "设备不存在")
			return
		}
		fail(w, http.StatusInternalServerError, "删除设备失败")
		return
	}
	s.st.Audit(u.ID, "admin_device_delete", strconv.FormatInt(id, 10), clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminSessions(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	list, err := s.st.ListAllSessions(limit)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取会话失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "now": time.Now().Unix()})
}

func (s *Server) adminKillSession(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "会话 id 不正确")
		return
	}
	if err := s.st.RevokeSessionByIDActor(id); err != nil {
		fail(w, http.StatusNotFound, "会话不存在或已失效")
		return
	}
	s.st.Audit(u.ID, "admin_session_kill", strconv.FormatInt(id, 10), clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminGrants(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.URL.Query().Get("device"))
	if !ok {
		fail(w, http.StatusBadRequest, "要带 ?device=<设备 id>")
		return
	}
	list, err := s.st.ListGrants(id)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取授权失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": list})
}

func (s *Server) adminDeleteGrant(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "授权 id 不正确")
		return
	}
	if err := s.st.DeleteGrant(id); err != nil {
		fail(w, http.StatusNotFound, "授权不存在")
		return
	}
	s.st.Audit(u.ID, "admin_grant_delete", strconv.FormatInt(id, 10), clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminGetSettings(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	all, err := s.allSettings()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取设置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": all})
}

func (s *Server) adminSetSettings(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var req map[string]string
	if err := decodeLen(r, &req, 8<<10); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	writable := map[string]bool{
		"node_name": true, "master_url": true, "allow_register": true,
		"allow_claim": true, "audit_keep": true, "allow_signup": true,
	}
	for k, v := range req {
		if !writable[k] {
			continue // node_mode 不让在界面上改，避免把节点角色改残；改角色用启动参数
		}
		v = strings.TrimSpace(v)
		if k == "master_url" && v != "" && !strings.HasPrefix(v, "http") {
			fail(w, http.StatusBadRequest, "主节点地址要以 http:// 或 https:// 开头")
			return
		}
		if err := s.st.SetSetting(k, v); err != nil {
			fail(w, http.StatusInternalServerError, "保存设置失败")
			return
		}
		s.masterURL = mergeMaster(s, k, v)
	}
	s.st.Audit(u.ID, "admin_settings", "", clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// mergeMaster 改主节点地址时同步内存里的那份，成员节点立即生效。
func mergeMaster(s *Server, k, v string) string {
	if k == "master_url" {
		return v
	}
	return s.masterURL
}

// adminSetOwnPassword 管理员直接设自己的新口令，不要求原口令（忘记口令走 CLI 重置）。
func (s *Server) adminSetOwnPassword(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetUserPassword(u.ID, hash, hashToken(bearer(r))); err != nil {
		fail(w, http.StatusInternalServerError, "改口令失败")
		return
	}
	s.st.Audit(u.ID, "admin_password_set", u.Username, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// adminPurge 清过期会话/绑定码，按 audit_keep 裁审计。
func (s *Server) adminPurge(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	_ = s.st.PurgeExpired()
	keep := 5000
	if v, _ := s.st.GetSetting("audit_keep"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			keep = n
		}
	}
	trimmed, _ := s.st.TrimAudit(keep)
	s.st.Audit(u.ID, "admin_purge", "", clientIP(r), "audit_trimmed="+strconv.FormatInt(trimmed, 10))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audit_trimmed": trimmed})
}

func (s *Server) adminListBackups(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	list, err := ListBackups(s.backupDir())
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取备份目录失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list, "dir": s.backupDir()})
}

// adminMakeBackup 立刻做一份一致性快照，返回文件名和大小。
func (s *Server) adminMakeBackup(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	name := "account-" + time.Now().Format("20060102-150405") + ".db"
	dst := filepath.Join(s.backupDir(), name)
	if err := s.st.BackupTo(dst); err != nil {
		fail(w, http.StatusInternalServerError, "备份失败："+err.Error())
		return
	}
	fi, _ := os.Stat(dst)
	var size int64
	if fi != nil {
		size = fi.Size()
	}
	s.st.Audit(u.ID, "admin_backup", name, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "size": size})
}

// adminDownloadBackup 下载某份备份（只允许 backups 目录下的 .db，防路径穿越）。
func (s *Server) adminDownloadBackup(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	name := filepath.Base(strings.TrimSpace(r.PathValue("name")))
	if name == "" || filepath.Ext(name) != ".db" || strings.Contains(name, "..") {
		fail(w, http.StatusBadRequest, "备份文件名不正确")
		return
	}
	path := filepath.Join(s.backupDir(), name)
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		fail(w, http.StatusNotFound, "备份不存在")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, path)
}
