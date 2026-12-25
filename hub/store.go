package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Device 一台可被远程控制的设备。
type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
	LastSeen time.Time `json:"last_seen"`
}

// PairCode 一次性配对码，默认 5 分钟有效。
type PairCode struct {
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}

type Store struct {
	mu      sync.Mutex
	dir     string
	Devices []Device   `json:"devices"`
	Codes   []PairCode `json:"codes"`
}

func NewStore(dir string) *Store {
	s := &Store{dir: dir}
	_ = os.MkdirAll(dir, 0o755)
	s.load()
	return s
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) load() {
	if raw, err := os.ReadFile(s.path("devices.json")); err == nil {
		_ = json.Unmarshal(raw, &s.Devices)
	}
	if raw, err := os.ReadFile(s.path("codes.json")); err == nil {
		_ = json.Unmarshal(raw, &s.Codes)
	}
}

func (s *Store) saveLocked() {
	if raw, err := json.MarshalIndent(s.Devices, "", "  "); err == nil {
		_ = os.WriteFile(s.path("devices.json"), raw, 0o600)
	}
	if raw, err := json.MarshalIndent(s.Codes, "", "  "); err == nil {
		_ = os.WriteFile(s.path("codes.json"), raw, 0o600)
	}
}

func (s *Store) ListDevices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Device, len(s.Devices))
	copy(out, s.Devices)
	return out
}

// UpsertDevice 按 ID 登记设备；同名重复上报只刷新时间。
func (s *Store) UpsertDevice(d Device) Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.LastSeen = time.Now()
	for i := range s.Devices {
		if s.Devices[i].ID == d.ID {
			if d.Name != "" {
				s.Devices[i].Name = d.Name
			}
			if d.Platform != "" {
				s.Devices[i].Platform = d.Platform
			}
			s.Devices[i].LastSeen = d.LastSeen
			s.saveLocked()
			return s.Devices[i]
		}
	}
	s.Devices = append(s.Devices, d)
	s.saveLocked()
	return d
}

func (s *Store) RemoveDevice(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.Devices {
		if s.Devices[i].ID == id {
			s.Devices = append(s.Devices[:i], s.Devices[i+1:]...)
			s.saveLocked()
			return true
		}
	}
	return false
}

// NewPairCode 生成 6 位数字配对码；旧码保留但标记过期，不无限增长。
func (s *Store) NewPairCode(ttl time.Duration) PairCode {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	code := PairCode{
		Code:      randomDigits(6),
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	kept := s.Codes[:0]
	for _, c := range s.Codes {
		if now.Before(c.ExpiresAt) {
			kept = append(kept, c)
		}
	}
	s.Codes = append(kept, code)
	s.saveLocked()
	return code
}

func (s *Store) ConsumePairCode(code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for i := range s.Codes {
		c := &s.Codes[i]
		if c.Code == code && !c.Used && now.Before(c.ExpiresAt) {
			c.Used = true
			s.saveLocked()
			return true
		}
	}
	return false
}
