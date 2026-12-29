package main

// 恢复码（recovery code）：忘记口令时的自助找回凭据，不依赖邮箱/短信。
//
// 设计：
//   - 注册（或被管理员建号、被管理员重置）时生成一串 4 组 4 位、共 16 位的大写字母数字码，
//     像 7K3M-9Q2W-XB4T-Y6HN；只在这一刻明文返回，之后库里只有 argon2id 哈希。
//   - 用户自己抄在纸上/密码管理器里。忘记口令时提交「用户名 + 恢复码 + 新口令」即可重置。
//   - 重置成功会吊销该账号所有会话，并顺手换一串新的恢复码（旧码立即失效）。
//   - 恢复码错 8 次/分钟就限速，和登录共用一套失败计数。

import (
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strings"
)

// 去掉容易看错的 0/O/1/I/L，剩 32 个字符。
const recoveryAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// NewRecoveryCode 生成 16 位恢复码，4 组用短横分开，方便抄写。
func NewRecoveryCode() (string, error) {
	buf := make([]byte, 16)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(recoveryAlphabet))))
		if err != nil {
			return "", err
		}
		buf[i] = recoveryAlphabet[n.Int64()]
	}
	return string(buf[0:4]) + "-" + string(buf[4:8]) + "-" + string(buf[8:12]) + "-" + string(buf[12:16]), nil
}

// normalizeRecovery 输入宽容一点：大小写、空格、短横都不计较。
func normalizeRecovery(in string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(in)) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// issueRecovery 给账号发一串新恢复码，返回明文（库里只留哈希）。
func (s *Server) issueRecovery(userID int64) (string, error) {
	code, err := NewRecoveryCode()
	if err != nil {
		return "", err
	}
	hash, err := HashPassword(normalizeRecovery(code))
	if err != nil {
		return "", err
	}
	if err := s.st.SetRecoveryHash(userID, hash); err != nil {
		return "", err
	}
	return code, nil
}

// checkRecovery 校验某账号的恢复码。
func (s *Server) checkRecovery(username, code string) (*User, bool) {
	u, hash, err := s.st.RecoveryHash(username)
	if err != nil || strings.TrimSpace(hash) == "" {
		return nil, false
	}
	return u, VerifyPassword(hash, normalizeRecovery(code))
}

// recover 自助找回口令：用户名 + 恢复码 + 新口令。
// 不需要登录，所以失败限速；成功后吊销全部会话并换新恢复码。
func (s *Server) recover(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		Recovery    string `json:"recovery"`
		NewPassword string `json:"new_password"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Username))
	ip := clientIP(r)
	key := "recover|" + ip + "|" + name
	if s.throttled(key) {
		fail(w, http.StatusTooManyRequests, "失败次数过多，请 1 分钟后再试")
		return
	}
	code := normalizeRecovery(req.Recovery)
	if name == "" || code == "" {
		fail(w, http.StatusBadRequest, "账号和恢复码都要填")
		return
	}
	u, ok := s.checkRecovery(name, code)
	if !ok {
		s.noteFail(key)
		s.st.Audit(0, "recover_fail", name, ip, "")
		fail(w, http.StatusUnauthorized, "账号或恢复码不正确")
		return
	}
	if u.Status != "active" {
		fail(w, http.StatusForbidden, "账号已停用，请联系管理员")
		return
	}
	hash, err := HashPassword(req.NewPassword)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.clearFail(key)
	if err := s.st.SetUserPassword(u.ID, hash, ""); err != nil {
		fail(w, http.StatusInternalServerError, "保存新口令失败")
		return
	}
	s.st.Audit(u.ID, "password_recover", u.Username, ip, "恢复码重置")
	newCode, err := s.issueRecovery(u.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "口令已重置；新恢复码生成失败，请登录后重新生成"})
		return
	}
	if gu, err := s.st.UserByID(u.ID); err == nil {
		u = gu
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "user": u, "recovery_code": newCode,
		"note": "口令已重置，其它设备上的登录已失效；这串新恢复码请重新保存",
	})
}

// rotateRecovery 已登录用户换一串新恢复码（旧的立即失效），返回明文一次。
func (s *Server) rotateRecovery(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	code, err := s.issueRecovery(u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成恢复码失败")
		return
	}
	s.st.Audit(u.ID, "recovery_rotate", u.Username, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "recovery_code": code,
		"note": "旧的恢复码已经失效，请把这串新的存好"})
}

// adminRotateRecovery 管理员给某个账号补发恢复码（成员忘了恢复码时用）。
func (s *Server) adminRotateRecovery(w http.ResponseWriter, r *http.Request, u *User, devID int64) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusBadRequest, "账号 id 不正确")
		return
	}
	target, err := s.st.UserByID(id)
	if err != nil {
		fail(w, http.StatusNotFound, "账号不存在")
		return
	}
	code, err := s.issueRecovery(target.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成恢复码失败")
		return
	}
	s.st.Audit(u.ID, "recovery_issue", target.Username, clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": target.Username, "recovery_code": code})
}

// signupAllowed 自助注册开关，默认开启；管理员可在管理台关掉。
func (s *Server) signupAllowed() bool {
	v, err := s.st.GetSetting("allow_signup")
	if err != nil || strings.TrimSpace(v) == "" {
		return true
	}
	return v == "1" || strings.EqualFold(v, "true")
}

var errSignupClosed = errors.New("这个节点没有开放自助注册，请联系管理员建号")
