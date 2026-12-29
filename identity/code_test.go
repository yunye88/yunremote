package identity

import (
	"strings"
	"testing"
)

func TestDeriveCodeShape(t *testing.T) {
	code := DeriveCode("deadbeef")
	if len(code) != 8 {
		t.Fatalf("识别码应为 8 位，实际 %d: %s", len(code), code)
	}
	if code[0] == '0' {
		t.Fatalf("首位不应为 0: %s", code)
	}
	if !ValidCode(code) {
		t.Fatalf("自产识别码应通过校验: %s", code)
	}
	if FormatCode(code) != code[0:4]+" "+code[4:8] {
		t.Fatalf("格式化异常: %s", FormatCode(code))
	}
}

func TestDeriveCodeDeterministic(t *testing.T) {
	a := DeriveCode("abc123")
	b := DeriveCode("abc123")
	if a != b {
		t.Fatalf("同一指纹必须得到同一识别码: %s vs %s", a, b)
	}
	if DeriveCode("abc124") == a {
		t.Fatal("不同指纹不应得到同一识别码")
	}
}

func TestDeriveCodeSpread(t *testing.T) {
	// 8 位识别码的空间是 10^8，自家节点上设备数量是几十台量级，
	// 按生日问题算 2000 台出现一次碰撞的概率极低；这里只守「别大面积撞」。
	const n = 2000
	seen := map[string]bool{}
	dup := 0
	for i := 0; i < n; i++ {
		h := DeriveCode(string(rune('a'+i%26)) + string(rune(i)))
		if seen[h] {
			dup++
		}
		seen[h] = true
	}
	if dup > n/100 {
		t.Fatalf("%d 次派生里出现 %d 次碰撞，分布不正常", n, dup)
	}
}

func TestValidCodeRejectsTypos(t *testing.T) {
	code := DeriveCode("typo-check")
	if !ValidCode(FormatCode(code)) {
		t.Fatal("带分隔符的识别码应通过校验")
	}
	// 改任意一位都应失败
	for i := 0; i < len(code); i++ {
		d := []byte(code)
		d[i] = byte('0' + (d[i]-'0'+1)%10)
		if d[0] == '0' {
			continue
		}
		if ValidCode(string(d)) {
			t.Fatalf("第 %d 位改错后仍通过校验: %s", i, string(d))
		}
	}
	if ValidCode("12345") || ValidCode("") {
		t.Fatal("位数不对不应通过")
	}
}

func TestDigitsOnly(t *testing.T) {
	if got := DigitsOnly(" 1234-5678 "); got != "12345678" {
		t.Fatalf("清洗异常: %q", got)
	}
	if strings.TrimSpace(FormatCode("12345678")) != "1234 5678" {
		t.Fatalf("格式异常: %q", FormatCode("12345678"))
	}
}
