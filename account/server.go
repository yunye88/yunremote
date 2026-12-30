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

	// 节点信息：master 自己存账号库，member 只是把账号请求转给主节点，
	// 本地只留"基础设置"（主节点地址、节点名之类）。
	mode      string
	masterURL string
	listen    string
	tlsAddr   string
	started   time.Time

	mu    sync.Mutex
	fails map[string]*attempt // 登录失败计数，防在线爆破

	// 5.0：组网凭据与准入由账号服务统一持有（核心模块的账号验证入口）
	net *Net
}

type attempt struct {
	n     int
	reset int64
}

// NewServer 组装服务。mode 为空按 master 处理（老调用方式不变）。
func NewServer(st *Store, version string) *Server {
	return &Server{st: st, ver: version, fails: map[string]*attempt{},
		mode: "master", started: time.Now()}
}

// Handler 返回带路由与 CORS 的 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/register", s.register)
	mux.HandleFunc("POST /api/login", s.login)
	// 4.0：找回口令（恢复码），不需要登录，失败限速
	mux.HandleFunc("POST /api/recover", s.recover)
	mux.HandleFunc("GET /api/signup", s.signupInfo)

	mux.HandleFunc("POST /api/logout", s.auth(s.logout))
	mux.HandleFunc("GET /api/me", s.auth(s.me))

	// 3.1：改密、会话管理、连接授权、设备心跳、统计
	mux.HandleFunc("POST /api/password", s.auth(s.changePassword))
	mux.HandleFunc("POST /api/recovery/rotate", s.auth(s.rotateRecovery))
	mux.HandleFunc("GET /api/sessions", s.auth(s.listSessions))
	mux.HandleFunc("DELETE /api/sessions/{id}", s.auth(s.killSession))
	mux.HandleFunc("POST /api/devices/{id}/authz", s.auth(s.deviceAuthz))
	mux.HandleFunc("POST /api/devices/heartbeat", s.auth(s.heartbeat))
	mux.HandleFunc("GET /api/stats", s.admin(s.stats))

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

	// 5.0：组网凭据与准入。三端登录后到这里领取同一张网的凭据与自己的虚拟 IP。
	mux.HandleFunc("GET /api/net/profile", s.auth(s.netProfile))
	mux.HandleFunc("POST /api/net/enroll", s.auth(s.netEnroll))
	mux.HandleFunc("GET /api/net/admit", s.auth(s.netAdmit))
	mux.HandleFunc("GET /api/net/state", s.auth(s.netState))

	// 3.2：节点管理台（管理界面 + 全量视图 + 备份/清理）
	s.adminRoutes(mux)

	// 管理界面本身：浏览器打开 http://<节点>:8090/ 就是控制台。
	// 页面自己带登录框，接口仍然逐条验令牌，所以这里不做鉴权。
	mux.HandleFunc("GET /", s.console)

	if s.mode == "member" {
		return withCORS(s.memberHandler(mux))
	}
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

// decodeLen 同 decode，但可以放宽体积上限（设置项是 map[string]string，
// 用 DisallowUnknownFields 反而别扭，所以这里不限制字段名）。
func decodeLen(r *http.Request, v any, max int64) error {
	if r.Body == nil {
		return io.EOF
	}
	if max <= 0 {
		max = 64 << 10
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, max))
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
		"mode":    s.mode,
		"users":   users,
		"time":    time.Now().Unix(),
	})
}

type authResp struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	User      *User  `json:"user"`
}

// signupInfo 给客户端登录页展示「这个节点能不能自助注册」。
func (s *Server) signupInfo(w http.ResponseWriter, r *http.Request) {
	n, _ := s.st.CountUsers()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "users": n, "allow_signup": s.signupAllowed(), "mode": s.mode,
	})
}

// register 首次注册（库空）建管理员；库里已有账号时，看节点开没开自助注册：
// 开着就建普通成员账号，关了就必须让管理员在管理台建号。
// 无论哪种，成功时都会发一串恢复码（明文只回这一次），忘记口令时靠它自助重置。
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountUsers()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取账号数失败")
		return
	}
	role := "user"
	if n == 0 {
		role = "admin"
	} else if !s.signupAllowed() {
		fail(w, http.StatusForbidden, errSignupClosed.Error())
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
	u, err := s.st.CreateUser(name, hash, role)
	if errors.Is(err, ErrDuplicate) {
		fail(w, http.StatusConflict, "用户名已存在")
		return
	}
	if err != nil {
		fail(w, http.StatusConflict, "创建账号失败："+err.Error())
		return
	}
	code, _ := s.issueRecovery(u.ID)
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
	action := "register_user"
	if role == "admin" {
		action = "register_admin"
	}
	s.st.Audit(u.ID, action, u.Username, clientIP(r), "")
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": plain, "expires_at": exp, "user": u, "recovery_code": code,
		"note": "这串恢复码只显示这一次，忘记口令时靠它找回，请抄好",
	})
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
	_, exp, err := s.st.CreateSessionFor(h, u.ID, devID, sessionTTL, clientName(r))
	if err != nil {
		fail(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.st.Audit(u.ID, "login", u.Username, ip, req.DeviceCode)
	writeJSON(w, http.StatusOK, authResp{Token: plain, ExpiresAt: exp, User: u})
}

// clientName 会话里显示的客户端名：客户端自报 X-Yun-Client，没有就用 UA 前 60 字。
func clientName(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Yun-Client")); v != "" {
		return v
	}
	ua := strings.TrimSpace(r.Header.Get("User-Agent"))
	if len(ua) > 60 {
		ua = ua[:60]
	}
	return ua
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	_ = s.st.RevokeSession(hashToken(bearer(r)))
	s.st.Audit(u.ID, "logout", u.Username, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "device_id": devID})
}

// ---------- 3.1：改密 / 会话 / 连接授权 / 心跳 / 统计 ----------

// changePassword 本人改口令：校验旧口令，改完把其它设备的会话全踢掉，当前这条保留。
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var req struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	_, hash, err := s.st.UserByUsername(u.Username)
	if err != nil || !VerifyPassword(hash, req.Old) {
		s.st.Audit(u.ID, "password_fail", u.Username, clientIP(r), "")
		fail(w, http.StatusUnauthorized, "原口令不正确")
		return
	}
	nh, err := HashPassword(req.New)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetUserPassword(u.ID, nh, hashToken(bearer(r))); err != nil {
		fail(w, http.StatusInternalServerError, "保存新口令失败")
		return
	}
	s.st.Audit(u.ID, "password_change", u.Username, clientIP(r), "其它会话已失效")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "其它设备上的登录已失效"})
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	list, err := s.st.ListSessions(u.ID, hashToken(bearer(r)))
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取会话失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) killSession(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "会话 id 不正确")
		return
	}
	if err := s.st.RevokeSessionByID(u.ID, id); err != nil {
		fail(w, http.StatusNotFound, "会话不存在或已失效")
		return
	}
	s.st.Audit(u.ID, "session_kill", strconv.FormatInt(id, 10), clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// deviceAuthz 主控端连接前问一句：这个账号能对这台设备做什么。
// 只读判断，不改变任何状态；被控端仍然按自己的开关（允许观看 / 允许操作）说了算。
func (s *Server) deviceAuthz(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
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
	perms, allowed, err := s.st.Authz(u, d.DeviceCode)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取授权失败")
		return
	}
	var want struct {
		Perm string `json:"perm"`
	}
	_ = decode(r, &want)
	per := strings.TrimSpace(want.Perm)
	if per == "" {
		per = "view"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"allow": allowed && hasPerm(perms, per),
		"perms": perms,
		"device": map[string]any{
			"id": d.ID, "device_code": d.DeviceCode, "name": d.Name, "last_seen": d.LastSeen,
		},
	})
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	var req struct {
		DeviceCode string `json:"device_code"`
		Name       string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	code := strings.TrimSpace(req.DeviceCode)
	if !validDeviceCode(code) {
		fail(w, http.StatusBadRequest, "设备识别码不正确")
		return
	}
	if _, ok, err := s.st.Authz(u, code); err != nil || !ok {
		fail(w, http.StatusForbidden, "这台设备没有绑到你的账号下")
		return
	}
	if err := s.st.Heartbeat(code, clientIP(r)); err != nil {
		fail(w, http.StatusInternalServerError, "记录心跳失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "at": time.Now().Unix()})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	st, err := s.st.Stats()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取统计失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": st, "version": s.ver})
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
		Status   string `json:"status"`
		Role     string `json:"role"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if id == u.ID && req.Status == "disabled" {
		fail(w, http.StatusBadRequest, "不能停用自己")
		return
	}
	if req.Status != "" {
		if err := s.st.SetUserStatus(id, req.Status); err != nil {
			if errors.Is(err, ErrNotFound) {
				fail(w, http.StatusNotFound, "账号不存在")
				return
			}
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.st.Audit(u.ID, "user_status", strconv.FormatInt(id, 10), clientIP(r), req.Status)
	}
	// 改角色：提为管理员 / 降为成员
	if req.Role != "" {
		if req.Role != "user" && req.Role != "admin" {
			fail(w, http.StatusBadRequest, "角色只能是 admin 或 user")
			return
		}
		if id == u.ID && req.Role != "admin" {
			fail(w, http.StatusBadRequest, "不能把自己降为成员")
			return
		}
		if err := s.st.SetUserRole(id, req.Role); err != nil {
			if errors.Is(err, ErrNotFound) {
				fail(w, http.StatusNotFound, "账号不存在")
				return
			}
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.st.Audit(u.ID, "user_role", strconv.FormatInt(id, 10), clientIP(r), req.Role)
	}
	// 管理员重置口令：改完把该账号所有会话踢掉（管理员自己改自己的走 /api/password）
	if req.Password != "" {
		if id == u.ID {
			fail(w, http.StatusBadRequest, "改自己的口令请用「修改口令」")
			return
		}
		h, err := HashPassword(req.Password)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.st.SetUserPassword(id, h, ""); err != nil {
			fail(w, http.StatusInternalServerError, "重置口令失败")
			return
		}
		s.st.Audit(u.ID, "user_password_reset", strconv.FormatInt(id, 10), clientIP(r), "")
	}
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
		Days     int    `json:"days"` // 0=永久，>0 表示多少天后到期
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
	var expires int64
	if req.Days > 0 {
		if req.Days > 3650 {
			req.Days = 3650
		}
		expires = time.Now().Add(time.Duration(req.Days) * 24 * time.Hour).Unix()
	}
	g, err := s.st.UpsertGrantExp(d.ID, target.ID, perms, expires)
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
