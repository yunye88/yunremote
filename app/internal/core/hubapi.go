package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HubStatus 会合服务器（飞牛上的面板）状态。
type HubStatus struct {
	Version   string    `json:"version"`
	Uptime    string    `json:"uptime"`
	IDServer  string    `json:"id_server"`
	Relay     string    `json:"relay"`
	PublicKey string    `json:"public_key"`
	Devices   int       `json:"devices"`
	Time      time.Time `json:"time"`
}

// HubDevice 设备簿里的一条。
type HubDevice struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
	LastSeen time.Time `json:"last_seen"`
}

func hubClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	return &http.Client{Timeout: timeout}
}

func hubDo(ctx context.Context, method, url, token string, body any) (*http.Response, error) {
	var r *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(raw)
	} else {
		r = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	return hubClient(0).Do(req)
}

// GetStatus 读服务器状态；顺带验证令牌对不对。
func GetStatus(ctx context.Context, hub, token string) (HubStatus, error) {
	var out HubStatus
	resp, err := hubDo(ctx, http.MethodGet, strings.TrimRight(hub, "/")+"/api/status", token, nil)
	if err != nil {
		return out, fmt.Errorf("连不上会合服务器: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return out, fmt.Errorf("令牌不对（服务器拒绝）")
	}
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("服务器返回 %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, fmt.Errorf("解析状态失败: %w", err)
	}
	return out, nil
}

// GetDevices 读设备簿。
func GetDevices(ctx context.Context, hub, token string) ([]HubDevice, error) {
	resp, err := hubDo(ctx, http.MethodGet, strings.TrimRight(hub, "/")+"/api/devices", token, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("服务器返回 %d", resp.StatusCode)
	}
	var out []HubDevice
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// RegisterDevice 把自己登记到设备簿（识别码就是设备 ID）。
func RegisterDevice(ctx context.Context, hub, token, code, name, platform string) error {
	d := HubDevice{ID: code, Name: name, Platform: platform, LastSeen: time.Now()}
	resp, err := hubDo(ctx, http.MethodPost, strings.TrimRight(hub, "/")+"/api/devices", token, d)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("登记设备返回 %d", resp.StatusCode)
	}
	return nil
}

// CamClip 一段录像。
type CamClip struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

// CamEntry 一路摄像头的录像概览（数据在飞牛上，读自面板接口）。
type CamEntry struct {
	Name  string    `json:"name"`
	Files int       `json:"files"`
	Bytes int64     `json:"bytes"`
	Last  string    `json:"last,omitempty"`
	Clips []CamClip `json:"clips"`
}

// GetCameras 读飞牛上的摄像头录像清单。
func GetCameras(ctx context.Context, hub, token string) (root string, cams []CamEntry, err error) {
	resp, err := hubDo(ctx, http.MethodGet, strings.TrimRight(hub, "/")+"/api/cam/list", token, nil)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", nil, fmt.Errorf("令牌不对")
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("面板返回 %d", resp.StatusCode)
	}
	var out struct {
		Root    string     `json:"root"`
		Cameras []CamEntry `json:"cameras"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil, err
	}
	return out.Root, out.Cameras, nil
}

// CamFileURL 拼出回放地址（带令牌，浏览器直接塞给 <video> 用）。
func CamFileURL(hub, token, cam, file string) string {
	return strings.TrimRight(hub, "/") + "/api/cam/file?cam=" + urlQueryEscape(cam) +
		"&file=" + urlQueryEscape(file) + "&token=" + urlQueryEscape(token)
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }
