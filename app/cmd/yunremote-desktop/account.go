package main

// 账号（3.1）：登录、注册、设备簿、授权、会话、改密、连接前授权判定。
//
// 桌面端不存口令，只存账号服务换回来的令牌；账号库本体（SQLite）在飞牛上，
// 也就是 fpk 里的 yunremote-account 进程，界面只管调接口。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"yunremote/app/internal/core"
)

// acctCache 设备列表缓存：远控连接前要按识别码查权限，不能每次都打账号服务。
type acctCache struct {
	mu      sync.Mutex
	at      time.Time
	devices []core.AcctDevice
}

var acctDevCache = &acctCache{}

func (c *acctCache) set(list []core.AcctDevice) {
	c.mu.Lock()
	c.at = time.Now()
	c.devices = list
	c.mu.Unlock()
}

func (c *acctCache) get() ([]core.AcctDevice, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < 45*time.Second {
		return c.devices, true
	}
	return nil, false
}

func (c *acctCache) invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.devices = nil
	c.mu.Unlock()
}

// acctBasePick 「内网优先、外网兜底」选中的地址，带 30 秒缓存，避免每个请求都探一遍。
type acctBasePick struct {
	mu   sync.Mutex
	base string
	at   time.Time
	wan  bool
}

var acctBaseCache = &acctBasePick{}

// acctBase 决定这次请求打哪儿：先探内网地址的 /api/health（2 秒超时），通就用内网；
// 不通再看有没有配外网域名，有就走外网。两条都不通时仍然返回内网地址，让错误信息说人话。
func (a *App) acctBase() (base string, wan bool) {
	a.mu.Lock()
	lan := strings.TrimRight(strings.TrimSpace(a.cfg.AccountURL), "/")
	ext := strings.TrimRight(strings.TrimSpace(a.cfg.AccountURLWAN), "/")
	a.mu.Unlock()

	acctBaseCache.mu.Lock()
	if acctBaseCache.base != "" && time.Since(acctBaseCache.at) < 30*time.Second &&
		(acctBaseCache.base == lan || acctBaseCache.base == ext) {
		base, wan = acctBaseCache.base, acctBaseCache.wan
		acctBaseCache.mu.Unlock()
		return base, wan
	}
	acctBaseCache.mu.Unlock()

	probe := func(u string) bool {
		if u == "" {
			return false
		}
		cl := &http.Client{Timeout: 2 * time.Second}
		resp, err := cl.Get(u + "/api/health")
		if err != nil {
			return false
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		return resp.StatusCode < 400
	}

	switch {
	case probe(lan):
		base, wan = lan, false
	case probe(ext):
		base, wan = ext, true
	default:
		base, wan = lan, false
	}

	acctBaseCache.mu.Lock()
	acctBaseCache.base, acctBaseCache.at, acctBaseCache.wan = base, time.Now(), wan
	acctBaseCache.mu.Unlock()
	return base, wan
}

// acct 取账号相关配置（只读快照）。地址取「内网优先、外网兜底」的结果。
func (a *App) acct() (url, token, user string) {
	base, _ := a.acctBase()
	a.mu.Lock()
	defer a.mu.Unlock()
	return base, a.cfg.AccountToken, a.cfg.AccountUser
}

// saveAcct 把登录结果写回配置并落盘。
func (a *App) saveAcct(login *core.AcctLogin) error {
	a.mu.Lock()
	a.cfg.AccountToken = login.Token
	a.cfg.AccountUser = login.User.Username
	a.cfg.AccountRole = login.User.Role
	a.cfg.AccountExp = login.ExpiresAt
	cfg := a.cfg
	a.mu.Unlock()
	acctDevCache.invalidate()
	return cfg.Save()
}

// clearAcct 退出登录：清掉本地令牌。
func (a *App) clearAcct() error {
	a.mu.Lock()
	a.cfg.AccountToken = ""
	a.cfg.AccountUser = ""
	a.cfg.AccountRole = ""
	a.cfg.AccountExp = 0
	cfg := a.cfg
	a.mu.Unlock()
	acctDevCache.invalidate()
	return cfg.Save()
}

// acctDevices 设备列表（带 45 秒缓存）；失败时如果有旧缓存就用旧的。
func (a *App) acctDevices(ctx context.Context) ([]core.AcctDevice, error) {
	url, token, _ := a.acct()
	if token == "" {
		return nil, errors.New("还没登录账号")
	}
	if list, ok := acctDevCache.get(); ok {
		return list, nil
	}
	list, err := core.AccountDevices(url, token, "桌面端 "+core.Version)
	if err != nil {
		if old, ok2 := acctDevCache.get(); ok2 {
			return old, nil
		}
		return nil, err
	}
	acctDevCache.set(list)
	return list, nil
}

// myDevice 找本机识别码对应的账号设备（没绑定就是 nil）。
func (a *App) myDevice(ctx context.Context) *core.AcctDevice {
	list, err := a.acctDevices(ctx)
	if err != nil {
		return nil
	}
	code := a.dev.Code
	for i := range list {
		if sameCode(list[i].DeviceCode, code) {
			return &list[i]
		}
	}
	return nil
}

// sameCode 比较识别码：库里存纯数字，界面显示「548 268 218-3」，统一去符号比。
func sameCode(a, b string) bool {
	return digitsOnly(a) == digitsOnly(b) && digitsOnly(a) != ""
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// peerAuthz 连接前判定：返回 (允许, 权限串, 是否有账号在管)。
// 没登录 / 对端不在账号设备簿里 → 交给原来的访问密码流程，不拦。
func (a *App) peerAuthz(ctx context.Context, peerCode, perm string) (bool, string, bool) {
	url, token, _ := a.acct()
	if token == "" {
		return true, "", false
	}
	list, err := a.acctDevices(ctx)
	if err != nil {
		return true, "", false // 账号服务挂了不阻断已能连的链路
	}
	for _, d := range list {
		if sameCode(d.DeviceCode, peerCode) {
			if hasPermWord(d.Perms, perm) {
				return true, d.Perms, true
			}
			allow, perms, err := core.AccountAuthz(url, token, d.ID, perm, "桌面端 "+core.Version)
			if err != nil {
				return true, d.Perms, true
			}
			return allow, perms, true
		}
	}
	return true, "", false
}

func hasPermWord(perms, want string) bool {
	for _, f := range strings.Fields(perms) {
		if f == want {
			return true
		}
	}
	return false
}

// registerAccount 挂上 /api/account/* 一组接口。
func (a *App) registerAccount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/account", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		activeBase, activeWAN := a.acctBase()
		writeJSON(w, 200, map[string]any{
			"ok":         true,
			"url":        cfg.AccountURL,
			"url_wan":    cfg.AccountURLWAN,
			"user":       cfg.AccountUser,
			"role":       cfg.AccountRole,
			"expires_at": cfg.AccountExp,
			"token_set":  cfg.AccountToken != "",
			"logged_in":  cfg.AccountToken != "" && cfg.AccountUser != "",
			"base":       activeBase,
			"active":     activeBase,
			"active_wan": activeWAN,
		})
	})

	mux.HandleFunc("POST /api/account/settings", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL    string `json:"url"`
			URLWAN string `json:"url_wan"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		url := strings.TrimSpace(in.URL)
		wan := strings.TrimSpace(in.URLWAN)
		for _, u := range []string{url, wan} {
			if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				writeJSON(w, 400, map[string]string{"error": "账号服务地址要以 http:// 或 https:// 开头"})
				return
			}
		}
		a.mu.Lock()
		if url != "" {
			a.cfg.AccountURL = strings.TrimRight(url, "/")
		}
		a.cfg.AccountURLWAN = strings.TrimRight(wan, "/")
		cfg := a.cfg
		a.mu.Unlock()
		acctDevCache.invalidate()
		acctBaseCache.mu.Lock()
		acctBaseCache.base, acctBaseCache.at = "", time.Time{}
		acctBaseCache.mu.Unlock()
		if err := cfg.Save(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		base, useWAN := a.acctBase()
		writeJSON(w, 200, map[string]any{"ok": true, "url": cfg.AccountURL, "url_wan": cfg.AccountURLWAN, "active": base, "active_wan": useWAN})
	})

	mux.HandleFunc("POST /api/account/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL      string `json:"url"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		if strings.TrimSpace(in.URL) != "" {
			a.mu.Lock()
			a.cfg.AccountURL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
			a.mu.Unlock()
		}
		url, _, _ := a.acct()
		login, err := core.AccountLogin(url, strings.TrimSpace(in.Username), in.Password, a.dev.Code, "桌面端 "+core.Version)
		if err != nil {
			a.logf("账号登录失败：%v", err)
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := a.saveAcct(login); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存登录状态失败：" + err.Error()})
			return
		}
		a.logf("账号已登录：%s（%s）", login.User.Username, roleText(login.User.Role))
		a.addRecord("登录", login.User.Username, "", "成功", "账号登录")
		writeJSON(w, 200, map[string]any{
			"ok": true, "user": login.User.Username, "role": login.User.Role, "expires_at": login.ExpiresAt,
		})
	})

	// 4.0：登录页先问一句这个节点开没开自助注册
	mux.HandleFunc("GET /api/account/signup", func(w http.ResponseWriter, r *http.Request) {
		url, _, _ := a.acct()
		allow, users, err := core.AccountSignupInfo(url, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "allow_signup": allow, "users": users})
	})

	// 4.0：忘记口令——用户名 + 恢复码 + 新口令；成功会回一串新恢复码
	mux.HandleFunc("POST /api/account/recover", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL         string `json:"url"`
			Username    string `json:"username"`
			Recovery    string `json:"recovery"`
			NewPassword string `json:"new_password"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		if strings.TrimSpace(in.URL) != "" {
			a.mu.Lock()
			a.cfg.AccountURL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
			a.mu.Unlock()
		}
		url, _, _ := a.acct()
		code, err := core.AccountRecover(url, strings.TrimSpace(in.Username), strings.TrimSpace(in.Recovery), in.NewPassword, "桌面端 "+core.Version)
		if err != nil {
			a.logf("找回口令失败：%v", err)
			a.addRecord("找回", strings.TrimSpace(in.Username), "", "失败", err.Error())
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("口令已通过恢复码重置：%s", in.Username)
		a.addRecord("找回", strings.TrimSpace(in.Username), "", "成功", "用恢复码重置口令")
		writeJSON(w, 200, map[string]any{"ok": true, "recovery_code": code})
	})

	// 4.0：已登录时换一串新恢复码
	mux.HandleFunc("POST /api/account/recovery", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		if token == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "还没登录账号"})
			return
		}
		code, err := core.AccountRotateRecovery(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.addRecord("恢复码", a.cfg.AccountUser, "", "成功", "重新生成恢复码")
		writeJSON(w, 200, map[string]any{"ok": true, "recovery_code": code})
	})

	// 4.0：管理员给某个账号补发恢复码
	mux.HandleFunc("POST /api/account/users/{id}/recovery", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "账号 id 不对"})
			return
		}
		url, token, _ := a.acct()
		code, err := core.AccountAdminRotateRecovery(url, token, id, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "recovery_code": code})
	})

	mux.HandleFunc("POST /api/account/register", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL      string `json:"url"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		if strings.TrimSpace(in.URL) != "" {
			a.mu.Lock()
			a.cfg.AccountURL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
			a.mu.Unlock()
		}
		url, _, _ := a.acct()
		login, err := core.AccountRegister(url, strings.TrimSpace(in.Username), in.Password, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := a.saveAcct(login); err != nil {
			writeJSON(w, 500, map[string]string{"error": "保存失败：" + err.Error()})
			return
		}
		a.logf("已创建账号并登录：%s（%s）", login.User.Username, roleText(login.User.Role))
		a.addRecord("注册", login.User.Username, "", "成功", roleText(login.User.Role))
		writeJSON(w, 200, map[string]any{"ok": true, "user": login.User.Username, "role": login.User.Role,
			"recovery_code": login.RecoveryCode})
	})

	mux.HandleFunc("POST /api/account/logout", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		if token != "" {
			_ = core.AccountLogout(url, token, "桌面端 "+core.Version)
		}
		if err := a.clearAcct(); err != nil {
			writeJSON(w, 500, map[string]string{"error": "清理登录状态失败：" + err.Error()})
			return
		}
		a.logf("账号已退出")
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("GET /api/account/devices", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		if token == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "还没登录账号", "devices": []any{}})
			return
		}
		var myID int64
		if me, err := core.AccountMe(url, token, "桌面端 "+core.Version); err == nil {
			myID = me.ID
		}
		list, err := core.AccountDevices(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "devices": []any{}})
			return
		}
		acctDevCache.set(list)
		out := make([]map[string]any, 0, len(list))
		for _, d := range list {
			out = append(out, map[string]any{
				"id": d.ID, "device_code": d.DeviceCode, "name": d.Name, "platform": d.Platform,
				"perms": d.Perms, "last_seen": d.LastSeen, "online": d.Online(),
				"owner_id": d.OwnerID, "mine": myID > 0 && d.OwnerID == myID,
			})
		}
		writeJSON(w, 200, map[string]any{"ok": true, "devices": out, "my_code": a.dev.Code, "my_id": myID})
	})

	mux.HandleFunc("GET /api/account/users", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		list, err := core.AccountUsers(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "users": []any{}})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "users": list})
	})

	mux.HandleFunc("POST /api/account/users", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		url, token, _ := a.acct()
		u, err := core.AccountCreateUser(url, token, strings.TrimSpace(in.Username), in.Password, in.Role, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("账号管理：已创建账号 %s（%s）", u.Username, roleText(u.Role))
		writeJSON(w, 200, map[string]any{"ok": true, "user": u})
	})

	mux.HandleFunc("PATCH /api/account/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "账号 id 不对"})
			return
		}
		var in struct {
			Status   string `json:"status"`
			Role     string `json:"role"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		url, token, _ := a.acct()
		if err := core.AccountPatchUser(url, token, id, in.Status, in.Role, in.Password, "桌面端 "+core.Version); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/account/bind-code", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		if token == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "还没登录账号"})
			return
		}
		code, exp, err := core.AccountBindCode(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "code": code, "expires_at": exp, "ttl": 300})
	})

	// 本机认领：把本机识别码登记到当前登录的账号名下。
	mux.HandleFunc("POST /api/account/claim", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in)
		url, token, _ := a.acct()
		if token == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "还没登录账号"})
			return
		}
		// 用登录账号自己的绑定码认领本机：先要一张码，再用本机识别码消费掉
		if strings.TrimSpace(in.Code) == "" {
			code, _, err := core.AccountBindCode(url, token, "桌面端 "+core.Version)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			in.Code = code
		}
		a.mu.Lock()
		name := a.cfg.DeviceName
		a.mu.Unlock()
		res, err := core.AccountClaim(url, strings.TrimSpace(in.Code), a.dev.Code, name, runtime.GOOS, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		acctDevCache.invalidate()
		a.logf("本机已绑定到账号：%s", a.dev.Code)
		a.addRecord("绑定", a.dev.Code, name, "成功", "本机绑定到当前账号")
		writeJSON(w, 200, map[string]any{"ok": true, "result": res})
	})

	mux.HandleFunc("GET /api/account/devices/{id}/grants", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "设备 id 不对"})
			return
		}
		url, token, _ := a.acct()
		list, err := core.AccountGrants(url, token, id, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "grants": []any{}})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "grants": list})
	})

	mux.HandleFunc("POST /api/account/devices/{id}/grants", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "设备 id 不对"})
			return
		}
		var in struct {
			Username string `json:"username"`
			Perms    string `json:"perms"`
			Days     int    `json:"days"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		url, token, _ := a.acct()
		g, err := core.AccountGrant(url, token, id, in.Username, in.Perms, in.Days, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("已授权：%s → 设备 %d（%s）", g.Username, id, g.Perms)
		writeJSON(w, 200, map[string]any{"ok": true, "grant": g})
	})

	mux.HandleFunc("DELETE /api/account/grants/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "授权 id 不对"})
			return
		}
		url, token, _ := a.acct()
		if err := core.AccountRevoke(url, token, id, "桌面端 "+core.Version); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		acctDevCache.invalidate()
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("GET /api/account/sessions", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		list, err := core.AccountSessions(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "sessions": []any{}})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sessions": list})
	})

	mux.HandleFunc("DELETE /api/account/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "会话 id 不对"})
			return
		}
		url, token, _ := a.acct()
		if err := core.AccountKillSession(url, token, id, "桌面端 "+core.Version); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/account/password", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Old string `json:"old"`
			New string `json:"new"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "参数错误"})
			return
		}
		url, token, _ := a.acct()
		if err := core.AccountPassword(url, token, in.Old, in.New, "桌面端 "+core.Version); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		a.logf("账号口令已修改（其它设备上的登录已失效）")
		a.addRecord("改密", a.cfg.AccountUser, "", "成功", "账号口令已修改")
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("GET /api/account/stats", func(w http.ResponseWriter, r *http.Request) {
		url, token, _ := a.acct()
		st, err := core.AccountStats(url, token, "桌面端 "+core.Version)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "stats": st})
	})

	// 给界面「发起远控」前顺手检查一次：这台设备到底能不能控。
	mux.HandleFunc("GET /api/account/authz", func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		perm := strings.TrimSpace(r.URL.Query().Get("perm"))
		if perm == "" {
			perm = "control"
		}
		if code == "" {
			a.mu.Lock()
			code = a.cfg.PeerCode
			a.mu.Unlock()
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		allow, perms, managed := a.peerAuthz(ctx, code, perm)
		writeJSON(w, 200, map[string]any{"ok": true, "allow": allow, "perms": perms, "managed": managed})
	})
}

func roleText(role string) string {
	if role == "admin" {
		return "管理员"
	}
	return "普通账号"
}

// accountHeartbeat 每 60 秒给账号服务报一次在线；没登录或没绑定就静默跳过。
func (a *App) accountHeartbeat(ctx context.Context) {
	tk := time.NewTicker(60 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			url, token, _ := a.acct()
			if token == "" {
				continue
			}
			name := ""
			a.mu.Lock()
			name = a.cfg.DeviceName
			a.mu.Unlock()
			if err := core.AccountHeartbeat(url, token, a.dev.Code, name, "桌面端 "+core.Version); err != nil {
				var ae *core.AccountError
				if errors.As(err, &ae) && strings.Contains(ae.Msg, "没有绑") {
					continue // 本机还没绑到账号，正常
				}
			}
		}
	}
}

