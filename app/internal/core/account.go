// 账号服务客户端：登录、设备、授权、会话、改密、连接前授权判定。
//
// 账号库是一个独立进程（yunremote-account），平时跑在飞牛 NAS 的 fpk 里，
// 桌面端只存「口令换来的令牌」，不存口令。
package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// 账号服务的错误（带中文说明，前端直接显示）。
type AccountError struct{ Msg string }

func (e *AccountError) Error() string { return e.Msg }

func acctErr(msg string) error { return &AccountError{Msg: msg} }

// AcctUser 账号。
type AcctUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

// AcctDevice 账号下的一台设备；Perms 是当前账号对它的权限。
type AcctDevice struct {
	ID         int64  `json:"id"`
	DeviceCode string `json:"device_code"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	OwnerID    int64  `json:"owner_id"`
	LastSeen   int64  `json:"last_seen"`
	Perms      string `json:"perms"`
}

// Online 最近 10 分钟有过心跳就算在线。
func (d AcctDevice) Online() bool { return d.LastSeen > 0 && time.Now().Unix()-d.LastSeen < 600 }

// AcctGrant 一条授权。
type AcctGrant struct {
	ID        int64  `json:"id"`
	DeviceID  int64  `json:"device_id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Perms     string `json:"perms"`
	ExpiresAt int64  `json:"expires_at"`
}

// AcctSession 一条登录会话。
type AcctSession struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	DeviceID  int64  `json:"device_id"`
	Client    string `json:"client"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	Current   bool   `json:"current"`
}

// AcctLogin 登录/注册的返回；RecoveryCode 只有注册那一刻有（明文恢复码，之后库里只有哈希）。
type AcctLogin struct {
	Token        string   `json:"token"`
	ExpiresAt    int64    `json:"expires_at"`
	User         AcctUser `json:"user"`
	RecoveryCode string   `json:"recovery_code,omitempty"`
	Note         string   `json:"note,omitempty"`
}

// acctDo 发一个请求；账号服务所有错误都是 {"error": "..."}，直接透出中文。
func acctDo(base, method, path, token string, in, out any, clientName string) error {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = Default().AccountURL
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, base+path, body)
	if err != nil {
		return acctErr("账号服务地址不合法：" + err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "yunremote-desktop/"+Version)
	req.Header.Set("X-Yun-Client", firstNonEmpty(clientName, "桌面端 "+Version))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return acctErr("连不上账号服务：" + err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return acctErr(e.Error)
		}
		return acctErr(fmt.Sprintf("账号服务返回 %d", resp.StatusCode))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return acctErr("账号服务返回格式不对")
		}
	}
	return nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// AccountLogin 口令登录；deviceCode 是本机识别码，带上就把会话绑到这台设备。
func AccountLogin(base, username, password, deviceCode, clientName string) (*AcctLogin, error) {
	var out AcctLogin
	err := acctDo(base, "POST", "/api/login", "", map[string]string{
		"username": username, "password": password, "device_code": deviceCode,
	}, &out, clientName)
	if err != nil {
		return nil, err
	}
	if out.Token == "" {
		return nil, acctErr("账号服务没给令牌")
	}
	return &out, nil
}

// AccountRegister 库里一个账号都没有时才有用：第一个注册的人成为管理员。
func AccountRegister(base, username, password, clientName string) (*AcctLogin, error) {
	var out AcctLogin
	err := acctDo(base, "POST", "/api/register", "", map[string]string{
		"username": username, "password": password,
	}, &out, clientName)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// AccountSignupInfo 问一句这个节点开没开自助注册（登录页据此显示"注册"入口）。
func AccountSignupInfo(base, clientName string) (bool, int, error) {
	var out struct {
		AllowSignup bool `json:"allow_signup"`
		Users       int  `json:"users"`
	}
	if err := acctDo(base, "GET", "/api/signup", "", nil, &out, clientName); err != nil {
		return false, 0, err
	}
	return out.AllowSignup, out.Users, nil
}

// AccountRecover 忘记口令：用户名 + 恢复码 + 新口令；成功返回新的恢复码（旧的立即失效）。
func AccountRecover(base, username, recovery, newPassword, clientName string) (string, error) {
	var out struct {
		RecoveryCode string   `json:"recovery_code"`
		User         AcctUser `json:"user"`
	}
	err := acctDo(base, "POST", "/api/recover", "", map[string]string{
		"username": username, "recovery": recovery, "new_password": newPassword,
	}, &out, clientName)
	if err != nil {
		return "", err
	}
	return out.RecoveryCode, nil
}

// AccountRotateRecovery 已登录时换一串新恢复码。
func AccountRotateRecovery(base, token, clientName string) (string, error) {
	var out struct {
		RecoveryCode string `json:"recovery_code"`
	}
	if err := acctDo(base, "POST", "/api/recovery/rotate", token, map[string]any{}, &out, clientName); err != nil {
		return "", err
	}
	return out.RecoveryCode, nil
}

// AccountAdminRotateRecovery 管理员给某个账号补发恢复码。
func AccountAdminRotateRecovery(base, token string, userID int64, clientName string) (string, error) {
	var out struct {
		RecoveryCode string `json:"recovery_code"`
	}
	if err := acctDo(base, "POST", "/api/admin/users/"+fmt.Sprintf("%d", userID)+"/recovery", token, map[string]any{}, &out, clientName); err != nil {
		return "", err
	}
	return out.RecoveryCode, nil
}

// AccountMe 用令牌换当前账号（顺便校验令牌还有效）。
func AccountMe(base, token, clientName string) (*AcctUser, error) {
	var out struct {
		User AcctUser `json:"user"`
	}
	if err := acctDo(base, "GET", "/api/me", token, nil, &out, clientName); err != nil {
		return nil, err
	}
	return &out.User, nil
}

// AccountDevices 我名下的 + 共享给我的设备。
func AccountDevices(base, token, clientName string) ([]AcctDevice, error) {
	var out struct {
		Devices []AcctDevice `json:"devices"`
	}
	if err := acctDo(base, "GET", "/api/devices", token, nil, &out, clientName); err != nil {
		return nil, err
	}
	if out.Devices == nil {
		out.Devices = []AcctDevice{}
	}
	return out.Devices, nil
}

// AccountBindCode 生成 6 位绑定码（5 分钟），拿去被控端「添加设备」里填。
func AccountBindCode(base, token, clientName string) (string, int64, error) {
	var out struct {
		Code      string `json:"code"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := acctDo(base, "POST", "/api/devices/bind-code", token, nil, &out, clientName); err != nil {
		return "", 0, err
	}
	return out.Code, out.ExpiresAt, nil
}

// AccountClaim 被控端用绑定码把设备认领到自己账号下。
func AccountClaim(base, code, deviceCode, name, platform, clientName string) (map[string]any, error) {
	var out map[string]any
	err := acctDo(base, "POST", "/api/devices/claim", "", map[string]string{
		"code": code, "device_code": deviceCode, "name": name, "platform": platform,
	}, &out, clientName)
	return out, err
}

// AccountGrants 某台设备的授权名单。
func AccountGrants(base, token string, deviceID int64, clientName string) ([]AcctGrant, error) {
	var out struct {
		Grants []AcctGrant `json:"grants"`
	}
	if err := acctDo(base, "GET", fmt.Sprintf("/api/devices/%d/grants", deviceID), token, nil, &out, clientName); err != nil {
		return nil, err
	}
	if out.Grants == nil {
		out.Grants = []AcctGrant{}
	}
	return out.Grants, nil
}

// AccountGrant 授权给某个账号；days 为 0 表示永久。
func AccountGrant(base, token string, deviceID int64, username, perms string, days int, clientName string) (*AcctGrant, error) {
	var out struct {
		Grant AcctGrant `json:"grant"`
	}
	err := acctDo(base, "POST", fmt.Sprintf("/api/devices/%d/grants", deviceID), token, map[string]any{
		"username": username, "perms": perms, "days": days,
	}, &out, clientName)
	return &out.Grant, err
}

// AccountRevoke 撤销一条授权。
func AccountRevoke(base, token string, grantID int64, clientName string) error {
	return acctDo(base, "DELETE", fmt.Sprintf("/api/grants/%d", grantID), token, nil, nil, clientName)
}

// AccountPassword 改自己的口令（其它设备上的登录会失效）。
func AccountPassword(base, token, oldPW, newPW, clientName string) error {
	return acctDo(base, "POST", "/api/password", token, map[string]string{"old": oldPW, "new": newPW}, nil, clientName)
}

// AccountSessions 自己的有效会话。
func AccountSessions(base, token, clientName string) ([]AcctSession, error) {
	var out struct {
		Sessions []AcctSession `json:"sessions"`
	}
	if err := acctDo(base, "GET", "/api/sessions", token, nil, &out, clientName); err != nil {
		return nil, err
	}
	if out.Sessions == nil {
		out.Sessions = []AcctSession{}
	}
	return out.Sessions, nil
}

// AccountKillSession 吊销一条会话。
func AccountKillSession(base, token string, id int64, clientName string) error {
	return acctDo(base, "DELETE", fmt.Sprintf("/api/sessions/%d", id), token, nil, nil, clientName)
}

// AccountAuthz 连接前问一句：这个账号对这台设备有没有 perm（view/control/file/shell）。
// 返回允许与否 + 完整权限串。账号服务不可用时 error 非空，调用方自己决定放不放。
func AccountAuthz(base, token string, deviceID int64, perm, clientName string) (bool, string, error) {
	var out struct {
		Allow bool   `json:"allow"`
		Perms string `json:"perms"`
	}
	if err := acctDo(base, "POST", fmt.Sprintf("/api/devices/%d/authz", deviceID), token,
		map[string]string{"perm": perm}, &out, clientName); err != nil {
		return false, "", err
	}
	return out.Allow, out.Perms, nil
}

// AccountHeartbeat 上报本机在线（只在已登录且设备已绑定时有效）。
func AccountHeartbeat(base, token, deviceCode, name, clientName string) error {
	return acctDo(base, "POST", "/api/devices/heartbeat", token,
		map[string]string{"device_code": deviceCode, "name": name}, nil, clientName)
}

// AccountStats 管理员统计。
func AccountStats(base, token, clientName string) (map[string]int64, error) {
	var out struct {
		Stats map[string]int64 `json:"stats"`
	}
	if err := acctDo(base, "GET", "/api/stats", token, nil, &out, clientName); err != nil {
		return nil, err
	}
	return out.Stats, nil
}

// AccountLogout 让服务端吊销当前令牌。
func AccountLogout(base, token, clientName string) error {
	return acctDo(base, "POST", "/api/logout", token, nil, nil, clientName)
}

// AccountUsers 账号列表（仅管理员）。
func AccountUsers(base, token, clientName string) ([]AcctUser, error) {
	var out struct {
		Users []AcctUser `json:"users"`
	}
	if err := acctDo(base, "GET", "/api/users", token, nil, &out, clientName); err != nil {
		return nil, err
	}
	if out.Users == nil {
		out.Users = []AcctUser{}
	}
	return out.Users, nil
}

// AccountCreateUser 管理员建账号。
func AccountCreateUser(base, token, username, password, role, clientName string) (*AcctUser, error) {
	var out struct {
		User AcctUser `json:"user"`
	}
	err := acctDo(base, "POST", "/api/users", token, map[string]string{
		"username": username, "password": password, "role": role,
	}, &out, clientName)
	return &out.User, err
}

// AccountPatchUser 管理员改账号：停用/启用、改角色、重置口令（留空表示不改）。
func AccountPatchUser(base, token string, id int64, status, role, password, clientName string) error {
	body := map[string]string{}
	if status != "" {
		body["status"] = status
	}
	if role != "" {
		body["role"] = role
	}
	if password != "" {
		body["password"] = password
	}
	return acctDo(base, "PATCH", fmt.Sprintf("/api/users/%d", id), token, body, nil, clientName)
}

// IsAccountError 判断是不是账号服务透出的业务错误（前端拿它决定显示还是兜底）。
func IsAccountError(err error) bool {
	var e *AccountError
	return errors.As(err, &e)
}
