package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
)

// newToken 生成 32 字节随机令牌；明文给客户端，哈希进库。
func newToken() (plain, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	plain = base64.RawURLEncoding.EncodeToString(buf)
	return plain, hashToken(plain), nil
}

// hashToken 令牌只以 SHA-256 形式落库，库被拿走也换不回可用令牌。
func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// 权限词表：顺序固定，便于比较与显示。
var permOrder = []string{"view", "control", "file", "shell"}

// normalizePerms 把 "shell control" 这类输入规范成固定顺序、去重的串；含非法词直接拒。
func normalizePerms(in string) (string, bool) {
	in = strings.TrimSpace(strings.ToLower(in))
	if in == "" {
		return "view", true
	}
	seen := map[string]bool{}
	for _, f := range strings.Fields(in) {
		ok := false
		for _, p := range permOrder {
			if f == p {
				ok = true
				break
			}
		}
		if !ok {
			return "", false
		}
		seen[f] = true
	}
	out := make([]string, 0, len(seen))
	for _, p := range permOrder {
		if seen[p] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return "view", true
	}
	sort.SliceStable(out, func(i, j int) bool {
		return indexOfPerm(out[i]) < indexOfPerm(out[j])
	})
	return strings.Join(out, " "), true
}

func indexOfPerm(p string) int {
	for i, v := range permOrder {
		if v == p {
			return i
		}
	}
	return len(permOrder)
}

// hasPerm 判断权限串里有没有某一项。
func hasPerm(perms, want string) bool {
	for _, f := range strings.Fields(perms) {
		if f == want {
			return true
		}
	}
	return false
}

// bearer 取 Authorization: Bearer <token>。
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// validUsername 用户名规则：3~32 位，小写字母/数字/下划线/点/短横，首字符不能是符号。
func validUsername(s string) bool {
	if len(s) < 3 || len(s) > 32 {
		return false
	}
	for i, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '_' || c == '.' || c == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// validDeviceCode 识别码规则：6~16 位，字母数字和短横（identity 模块现在出 10 位数字）。
func validDeviceCode(s string) bool {
	if len(s) < 6 || len(s) > 16 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
		default:
			return false
		}
	}
	return true
}
