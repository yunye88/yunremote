package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"strings"
)

// 识别码规则（v1）：
//   - 由指纹哈希经 HMAC-SHA256 派生，取十进制位，逢 9 位止；
//   - 首位非 0，避免出现「0」开头被前端当数字吃掉；
//   - 第 10 位是 Luhn 校验位，手输错一位本地就能拦住；
//   - 展示形如 123 456 789-0，便于口述。
const (
	codeDigits = 9
	idSalt     = "yunremote-id-v1"
)

// DeriveCode 从指纹哈希派生识别码。
func DeriveCode(fpHash string) string {
	mac := hmac.New(sha256.New, []byte(idSalt))
	mac.Write([]byte(fpHash))
	sum := mac.Sum(nil)

	body := make([]byte, 0, codeDigits)
	// 首位 1-9
	body = append(body, byte('1'+sum[0]%9))
	i := 1
	for len(body) < codeDigits {
		d := sum[i%len(sum)] % 10
		// 拒绝采样，减少偏置
		if int(sum[i%len(sum)]) >= 250-(250%10) {
			i++
			continue
		}
		body = append(body, byte('0'+d))
		i++
	}
	digits := string(body)
	return digits + string(luhnDigit(digits))
}

// FormatCode 把 10 位数字排成 123 456 789-0 的样子；非法长度原样返回。
func FormatCode(code string) string {
	d := DigitsOnly(code)
	if len(d) != codeDigits+1 {
		return code
	}
	return d[0:3] + " " + d[3:6] + " " + d[6:9] + "-" + d[9:10]
}

// ValidCode 校验识别码（忽略空格与连字符）。
func ValidCode(code string) bool {
	d := DigitsOnly(code)
	if len(d) != codeDigits+1 {
		return false
	}
	return luhnValid(d)
}

// DigitsOnly 去掉一切非数字字符。
func DigitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// luhnDigit 计算 Luhn 校验位。
func luhnDigit(digits string) byte {
	sum := 0
	double := true // 校验位在末尾，从右往左第一位开始加倍
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		double = !double
		sum += d
	}
	return byte('0' + (10-sum%10)%10)
}

func luhnValid(digits string) bool {
	return luhnDigit(digits[:len(digits)-1]) == digits[len(digits)-1]
}
