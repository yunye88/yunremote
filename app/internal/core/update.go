package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// UpdateInfo 更新检查结果。
type UpdateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	URL     string `json:"url"`
	Notes   string `json:"notes"`
	Newer   bool   `json:"newer"`
}

// CheckUpdate 问一次 GitHub 最新 Release。网络不通不算错误，返回 Current 就好。
func CheckUpdate(ctx context.Context) (UpdateInfo, error) {
	info := UpdateInfo{Current: Version, Latest: Version}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/yunye88/yunremote/releases/latest", nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return info, fmt.Errorf("连不上 GitHub：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("GitHub 返回 %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return info, err
	}
	info.Latest = strings.TrimPrefix(rel.TagName, "v")
	info.URL = rel.HTMLURL
	info.Notes = rel.Body
	info.Newer = newer(info.Latest, Version)
	return info, nil
}

var verRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

func newer(a, b string) bool {
	ma, mb := verRe.FindStringSubmatch(a), verRe.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(ma[i])
		y, _ := strconv.Atoi(mb[i])
		if x != y {
			return x > y
		}
	}
	return false
}
