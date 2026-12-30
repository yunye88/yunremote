package main

// meshsvc.go —— 桌面端与「组网内核宿主」服务之间的对接（5.0 新增）
//
// Windows 上建虚拟网卡要管理员权限。为了不让用户每次右键提权、也不弹 UAC，
// 内核交给随安装注册的 YunRemoteMesh 服务托管（见 app/cmd/yunremote-mesh）。
// 桌面端在这里做探测与调用：服务在，就一切都交给它；服务不在，退回本进程模式
// （此时需要管理员身份才能真的入网，界面会如实说明）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	coremesh "yunremote/core/mesh"
	"yunremote/core/profile"
)

const meshSvcAddr = "http://127.0.0.1:18667"

// meshSvcTokenPath 服务写在公共目录里的控制令牌。
func meshSvcTokenPath() string {
	base := os.Getenv("PROGRAMDATA")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "YunRemote", "mesh-token.txt")
}

// meshSvc 服务客户端。
type meshSvc struct {
	base  string
	token string
	cli   *http.Client
}

// svcStatus 服务返回的状态包。
type svcStatus struct {
	State   coremesh.State  `json:"state"`
	Profile profile.Profile `json:"profile"`
	TOML    string          `json:"toml"`
}

// detectMeshSvc 探测本机服务；不可用返回 nil（调用方回退本进程模式）。
func detectMeshSvc() *meshSvc {
	raw, err := os.ReadFile(meshSvcTokenPath())
	if err != nil {
		return nil
	}
	tok := strings.TrimSpace(string(raw))
	if tok == "" {
		return nil
	}
	s := &meshSvc{base: meshSvcAddr, token: tok, cli: &http.Client{Timeout: 4 * time.Second}}
	if _, err := s.ping(); err != nil {
		return nil
	}
	return s
}

func (s *meshSvc) do(method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, s.base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("X-Token", s.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("组网服务返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("组网服务返回的内容解析失败：%w", err)
		}
	}
	return nil
}

func (s *meshSvc) ping() (map[string]any, error) {
	var out map[string]any
	err := s.do("GET", "/api/ping", nil, &out)
	return out, err
}

func (s *meshSvc) status() (svcStatus, error) {
	var st svcStatus
	err := s.do("GET", "/api/status", nil, &st)
	return st, err
}

func (s *meshSvc) apply(p profile.Profile) (bool, error) {
	var out struct {
		OK      bool `json:"ok"`
		Changed bool `json:"changed"`
	}
	if err := s.do("POST", "/api/apply", p, &out); err != nil {
		return false, err
	}
	return out.Changed, nil
}

// set 开关组网。服务自己会等一秒确认内核真的起来了，失败会回滚并带原因。
func (s *meshSvc) set(on bool) error {
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := s.do("POST", "/api/set", map[string]bool{"enabled": on}, &out); err != nil {
		return err
	}
	if !out.OK {
		msg := strings.TrimSpace(out.Error)
		if msg == "" {
			msg = "组网开关没有生效"
		}
		return errors.New(msg)
	}
	return nil
}
