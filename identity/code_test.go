package identity

import (
	"strings"
	"testing"
)

func TestDeriveCodeShape(t *testing.T) {
	code := DeriveCode("deadbeef")
	if len(code) != 10 {
		t.Fatalf("识别码应为 10 位，实际 %d: %s", len(code), code)
	}
	if code[0] == '0' {
		t.Fatalf("首位不应为 0: %s", code)
	}
	if !ValidCode(code) {
		t.Fatalf("自产识别码应通过校验: %s", code)
	}
	if FormatCode(code) != code[0:3]+" "+code[3:6]+" "+code[6:9]+"-"+code[9:10] {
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

func TestDeriveCodeUniqueness(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20000; i++ {
		h := DeriveCode(string(rune('a'+i%26)) + string(rune(i)))
		if seen[h] {
			t.Fatalf("2 万次派生出现碰撞: %s", h)
		}
		seen[h] = true
	}
}

func TestValidCodeRejectsTypos(t *testing.T) {
	code := DeriveCode("typo-check")
	if !ValidCode(FormatCode(code)) {
		t.Fatal("带分隔符的识别码应通过校验")
	}
	// 改任意一位都应失败
	for i := 0; i < 10; i++ {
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
	if got := DigitsOnly(" 123-456 7890 "); got != "1234567890" {
		t.Fatalf("清洗异常: %q", got)
	}
	if strings.TrimSpace(FormatCode("1234567890")) != "123 456 789-0" {
		t.Fatalf("格式异常: %q", FormatCode("1234567890"))
	}
}
