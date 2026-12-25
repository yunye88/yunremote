package main

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
)

func TestWGKeys(t *testing.T) {
	k, err := newWGKeys()
	if err != nil {
		t.Fatalf("密钥生成失败: %v", err)
	}
	priv, err := base64.StdEncoding.DecodeString(k.Private)
	if err != nil || len(priv) != 32 {
		t.Fatalf("私钥格式错误: %v len=%d", err, len(priv))
	}
	// WireGuard 要求 clamp，否则与标准实现不互通
	if priv[0]&7 != 0 || priv[31]&128 != 0 || priv[31]&64 == 0 {
		t.Fatalf("私钥未做 clamp: % x", priv)
	}
	pub, err := base64.StdEncoding.DecodeString(k.Public)
	if err != nil || len(pub) != 32 {
		t.Fatalf("公钥格式错误: %v", err)
	}
	want, _ := curve25519.X25519(priv, curve25519.Basepoint)
	if base64.StdEncoding.EncodeToString(want) != k.Public {
		t.Fatal("公钥与私钥不匹配")
	}
}

func TestRenderClientConfig(t *testing.T) {
	k, _ := newWGKeys()
	text := RenderClientConfig(k, "vps.example.com:51820", "CLIENTPRIV", "10.66.0.2/24", "192.168.0.0/24")
	for _, want := range []string{"[Interface]", "PrivateKey = CLIENTPRIV", "PublicKey = " + k.Public, "Endpoint = vps.example.com:51820", "AllowedIPs = 192.168.0.0/24"} {
		if !strings.Contains(text, want) {
			t.Fatalf("配置缺少 %q:\n%s", want, text)
		}
	}
}

func TestPairCodeLifecycle(t *testing.T) {
	s := NewStore(t.TempDir())
	code := s.NewPairCode(5 * time.Minute)
	if len(code.Code) != 6 {
		t.Fatalf("配对码长度应为 6，实际 %d", len(code.Code))
	}
	if !s.ConsumePairCode(code.Code) {
		t.Fatal("首次使用应当成功")
	}
	if s.ConsumePairCode(code.Code) {
		t.Fatal("同一配对码不应可重复使用")
	}
	if s.ConsumePairCode("000000") {
		t.Fatal("不存在的配对码不应通过")
	}
}

func TestExpiredPairCode(t *testing.T) {
	s := NewStore(t.TempDir())
	code := s.NewPairCode(-time.Second)
	if s.ConsumePairCode(code.Code) {
		t.Fatal("过期配对码不应通过")
	}
}

func TestDeviceUpsert(t *testing.T) {
	s := NewStore(t.TempDir())
	s.UpsertDevice(Device{ID: "1001", Name: "办公室", Platform: "Windows"})
	s.UpsertDevice(Device{ID: "1001", Name: "办公室改"})
	devices := s.ListDevices()
	if len(devices) != 1 {
		t.Fatalf("同 ID 应合并为一条，实际 %d 条", len(devices))
	}
	if devices[0].Name != "办公室改" || devices[0].Platform != "Windows" {
		t.Fatalf("字段更新不符合预期: %+v", devices[0])
	}
	if !s.RemoveDevice("1001") || s.RemoveDevice("1001") {
		t.Fatal("删除行为不符合预期")
	}
}
