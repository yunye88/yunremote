package main

import (
	"testing"
	"time"
)

// 5.0 清掉了 WireGuard 那条备选组网（统一为 EasyTier 核心模块），
// 原来的 TestWGKeys / TestRenderClientConfig 一并删除。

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
