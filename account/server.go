// 雲远程账号服务
//
// 职责：账号、设备归属、授权、会话、审计。
// 不转发任何远控数据，所以它挂了不影响已经能连的会话（局域网/连线码直连照旧）。
package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sessionTTL = 30 * 24 * time.Hour
const bindCodeTTL = 5 * time.Minute

// Server 账号服务的 HTTP 入口。
type Server struct {
	st  *Store
	ver string

	mu    sync.Mutex
	fails map[string]*attempt // 登录失败计数，防在线爆破
}

type attempt struct {
	n     int
	reset int64
}

// NewServer 组装服务。
func NewServer(st *Store, version string) *Server {
	return &Server{st: st, ver: version, fails: map[string]*attempt{}}
}

// Handler 返回带路由与 CORS 的 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/register", s.register)
	mux.HandleFunc("POST /api/login", s.login)

	mux.HandleFunc("POST /api/logout", s.auth(s.logout))
	mux.HandleFunc("GET /api/me", s.auth(s.me))

	mux.HandleFunc("GET /api/users", s.admin(s.listUsers))
	mux.HandleFunc("POST /api/users", s.admin(s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.admin(s.patchUser))

	mux.HandleFunc("POST /api/devices/bind-code", s.auth(s.newBindCode))
	mux.HandleFunc("POST /api/devices/claim", s.claim)
	mux.HandleFunc("GET /api/devices", s.auth(s.listDevices))
	mux.HandleFunc("DELETE /api/devices/{id}", s.auth(s.deleteDevice))
	mux.HandleFunc("POST /api/devices/{id}/touch", s.auth(s.touchDevice))
	mux.HandleFunc("GET /api/devices/{id}/grants", s.auth(s.listGrants))
	mux.HandleFunc("POST /api/devices/{id}/grants", s.auth(s.createGrant))
	mux.HandleFunc("DELETE /api/grants/{id}", s.auth(s.deleteGrant))

	mux.HandleFunc("GET /api/audit", s.admin(s.listAudit))

	return withCORS(mux)
}

// withCORS 允许内嵌页面（WebView2 / 浏览器面板）跨源调用，令牌仍然必须带上。
func withCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// ---------- 中间件 ----------

type authed func(w http.ResponseWriter, r *http.Request, u *User, devID int64)

func (s *Server) auth(next authed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		if tok == "" {
			fail(w, http.StatusUnauthorized, "缺少令牌")
			return
		}
		u, devID, err := s.st.SessionUser(hashToken(tok))
		if err != nil {
			fail(w, http.StatusUnauthorized, "令牌无效或已过期")
			return
		}
		next(w, r, u, devID)
	}
}

func (s *Server) admin(next authed) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
		if u.Role != "admin" {
			fail(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		next(w, r, u, devID)
	})
}

// ---------- 工具 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	if r.Body == nil {
		return io.EOF
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func parseID(s string) (int64, bool) {
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil && v > 0
}

// 登录失败限速：同一 IP+用户名 60 秒内最多 8 次失败。
func (s *Server) throttled(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.fails[key]
	if a == nil {
		return false
	}
	if time.Now().Unix() > a.reset {
		delete(s.fails, key)
		return false
	}
	return a.n >= 8
}

func (s *Server) noteFail(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.fails[key]
	if a == nil || time.Now().Unix() > a.reset {
		s.fails[key] = &attempt{n: 1, reset: time.Now().Unix() + 60}
		return
	}
	a.n++
}

func (s *Server) clearFail(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fails, key)
}

// ---------- 基础接口 ----------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	users, _ := s.st.CountUsers()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": s.ver,
		"users":   users,
		"time":    time.Now().Unix(),
	})
}

type authResp struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	User      *User  `json:"user"`
}

// register 只在库里一个账号都没有时开放：第一个注册的人就是管理员。
// 之后加人必须由管理员在 /api/users 创建，公开注册永久关闭。
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if n, err := s.st.CountUsers(); err != nil {
		fail(w, http.StatusInternalServerError, "读取账号数失败")
		return
	} else if n > 0 {
		fail(w, http.StatusForbidden, "账号库已初始化，请让管理员在账号管理里添加")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Username))
	if !validUsername(name) {
		fail(w, http.StatusBadRequest, "用户名需 3~32 位，只能用字母数字下划线点短横，且不能以符号开头")
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.st.CreateUser(name, hash, "admin")
	if err != nil {
		fail(w, http.StatusConflict, "创建账号失败："+err.Error())
		return
	}
	plain, h, err := newToken()
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成令牌失败")
		return
	}
	_, exp, err := s.st.CreateSession(h, u.ID, 0, sessionTTL)
	if err != nil {
		fail(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.st.Audit(u.ID, "register_admin", u.Username, clientIP(r), "")
	writeJSON(w, http.StatusCreated, authResp{Token: plain, ExpiresAt: exp, User: u})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceCode string `json:"device_code"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Username))
	ip := clientIP(r)
	key := ip + "|" + name
	if s.throttled(key) {
		fail(w, http.StatusTooManyRequests, "失败次数过多，请 1 分钟后再试")
		return
	}
	u, hash, err := s.st.UserByUsername(name)
	if err != nil || !VerifyPassword(hash, req.Password) {
		s.noteFail(key)
		s.st.Audit(0, "login_fail", name, ip, "")
		fail(w, http.StatusUnauthorized, "用户名或口令不正确")
		return
	}
	if u.Status != "active" {
		fail(w, http.StatusForbidden, "账号已停用")
		return
	}
	s.clearFail(key)

	var devID int64
	if code := strings.TrimSpace(req.DeviceCode); code != "" {
		if d, err := s.st.DeviceByCode(code); err == nil && d.OwnerID == u.ID {
			devID = d.ID
			_ = s.st.TouchDevice(code)
		}
	}
	plain, h, err := newToken()
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成令牌失败")
		return
	}
	_, exp, err := s.st.CreateSession(h, u.ID, devID, sessionTTL)
	if err != nil {
		fail(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.st.Audit(u.ID, "login", u.Username, ip, req.DeviceCode)
	writeJSON(w, http.StatusOK, authResp{Token: plain, ExpiresAt: exp, User: u})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	_ = s.st.RevokeSession(hashToken(bearer(r)))
	s.st.Audit(u.ID, "logout", u.Username, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "device_id": devID})
}

// ---------- 账号管理 ----------

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	users, err := s.st.ListUsers()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取账号失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Username))
	if !validUsername(name) {
		fail(w, http.StatusBadRequest, "用户名需 3~32 位，只能用字母数字下划线点短横，且不能以符号开头")
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "user"
	}
	if role != "user" && role != "admin" {
		fail(w, http.StatusBadRequest, "角色只能是 admin 或 user")
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	nu, err := s.st.CreateUser(name, hash, role)
	if errors.Is(err, ErrDuplicate) {
		fail(w, http.StatusConflict, "用户名已存在")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "创建账号失败")
		return
	}
	s.st.Audit(u.ID, "user_create", name, clientIP(r), role)
	writeJSON(w, http.StatusCreated, map[string]any{"user": nu})
}

func (s *Server) patchUser(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "账号 id 不正确")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if id == u.ID && req.Status == "disabled" {
		fail(w, http.StatusBadRequest, "不能停用自己")
		return
	}
	if err := s.st.SetUserStatus(id, req.Status); err != nil {
		if errors.Is(err, ErrNotFound) {
			fail(w, http.StatusNotFound, "账号不存在")
			return
		}
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.st.Audit(u.ID, "user_status", strconv.FormatInt(id, 10), clientIP(r), req.Status)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 设备 ----------

func (s *Server) newBindCode(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	code, exp, err := s.st.NewBindCode(u.ID, bindCodeTTL)
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成绑定码失败")
		return
	}
	s.st.Audit(u.ID, "bind_code", code, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires_at": exp, "ttl": int(bindCodeTTL.Seconds())})
}

// claim 设备端凭 6 位码认领归属，不需要令牌（码本身就是短期凭据）。
func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code       string `json:"code"`
		DeviceCode string `json:"device_code"`
		Name       string `json:"name"`
		Platform   string `json:"platform"`
		Pubkey     string `json:"pubkey"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	code := strings.TrimSpace(req.Code)
	devCode := strings.TrimSpace(req.DeviceCode)
	if code == "" || !validDeviceCode(devCode) {
		fail(w, http.StatusBadRequest, "绑定码或设备识别码不正确")
		return
	}
	ownerID, err := s.st.ConsumeBindCode(code)
	if errors.Is(err, ErrCodeInvalid) {
		fail(w, http.StatusBadRequest, "绑定码无效或已过期")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "校验绑定码失败")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = devCode
	}
	d, err := s.st.BindDevice(ownerID, devCode, name, strings.TrimSpace(req.Platform), strings.TrimSpace(req.Pubkey))
	if errors.Is(err, ErrDeviceTaken) {
		fail(w, http.StatusConflict, "这台设备已被其他账号绑定")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "绑定设备失败")
		return
	}
	u, _ := s.st.UserByID(ownerID)
	uname := ""
	if u != nil {
		uname = u.Username
	}
	s.st.Audit(ownerID, "device_claim", devCode, clientIP(r), name)
	writeJSON(w, http.StatusOK, map[string]any{"device": d, "owner": uname})
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	list, err := s.st.ListDevicesForUser(u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取设备失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "设备 id 不正确")
		return
	}
	if err := s.st.DeleteDevice(id, u.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			fail(w, http.StatusNotFound, "设备不存在或不属于你")
			return
		}
		fail(w, http.StatusInternalServerError, "删除设备失败")
		return
	}
	s.st.Audit(u.ID, "device_delete", strconv.FormatInt(id, 10), clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) touchDevice(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "设备 id 不正确")
		return
	}
	d, err := s.st.DeviceByID(id)
	if err != nil {
		fail(w, http.StatusNotFound, "设备不存在")
		return
	}
	if !s.canUse(u, d) {
		fail(w, http.StatusForbidden, "没有这台设备的使用权")
		return
	}
	_ = s.st.TouchDevice(d.DeviceCode)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// canUse 判断账号对设备是否有使用权（所有者或收到授权的账号）。
func (s *Server) canUse(u *User, d *Device) bool {
	if d.OwnerID == u.ID || u.Role == "admin" {
		return true
	}
	grants, err := s.st.ListGrants(d.ID)
	if err != nil {
		return false
	}
	for _, g := range grants {
		if g.UserID == u.ID {
			return true
		}
	}
	return false
}

// ownDevice 取设备并确认操作者是所有者（管理员可代办）。
func (s *Server) ownDevice(r *http.Request, u *User) (*Device, bool) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		return nil, false
	}
	d, err := s.st.DeviceByID(id)
	if err != nil {
		return nil, false
	}
	if d.OwnerID != u.ID && u.Role != "admin" {
		return nil, false
	}
	return d, true
}

// ---------- 授权 ----------

func (s *Server) listGrants(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	d, ok := s.ownDevice(r, u)
	if !ok {
		fail(w, http.StatusNotFound, "设备不存在或不属于你")
		return
	}
	list, err := s.st.ListGrants(d.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取授权失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": list})
}

func (s *Server) createGrant(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	d, ok := s.ownDevice(r, u)
	if !ok {
		fail(w, http.StatusNotFound, "设备不存在或不属于你")
		return
	}
	var req struct {
		Username string `json:"username"`
		Perms    string `json:"perms"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	perms, ok := normalizePerms(req.Perms)
	if !ok {
		fail(w, http.StatusBadRequest, "权限只能是 view/control/file/shell 的组合")
		return
	}
	target, _, err := s.st.UserByUsername(strings.ToLower(strings.TrimSpace(req.Username)))
	if err != nil {
		fail(w, http.StatusNotFound, "要授权的账号不存在")
		return
	}
	if target.ID == d.OwnerID {
		fail(w, http.StatusBadRequest, "所有者本来就有全部权限")
		return
	}
	g, err := s.st.UpsertGrant(d.ID, target.ID, perms)
	if err != nil {
		fail(w, http.StatusInternalServerError, "写入授权失败")
		return
	}
	s.st.Audit(u.ID, "grant_set", d.DeviceCode, clientIP(r), target.Username+" "+perms)
	writeJSON(w, http.StatusOK, map[string]any{"grant": g})
}

func (s *Server) deleteGrant(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "授权 id 不正确")
		return
	}
	g, err := s.st.GrantByID(id)
	if err != nil {
		fail(w, http.StatusNotFound, "授权不存在")
		return
	}
	d, err := s.st.DeviceByID(g.DeviceID)
	if err != nil || (d.OwnerID != u.ID && u.Role != "admin") {
		fail(w, http.StatusForbidden, "只能撤销自己设备的授权")
		return
	}
	if err := s.st.DeleteGrant(id); err != nil {
		fail(w, http.StatusInternalServerError, "撤销授权失败")
		return
	}
	s.st.Audit(u.ID, "grant_delete", d.DeviceCode, clientIP(r), strconv.FormatInt(id, 10))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 审计 ----------

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	list, err := s.st.ListAudit(limit)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取审计失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": list})
}
