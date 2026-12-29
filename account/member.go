package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// 成员节点（member）：自己不存用户数据，所有账号接口都转给主节点。
// 本地只留"基础设置"——主节点地址、节点名、要不要允许自助绑定之类，
// 这些是这台机器自己的事，不该写到主节点的库里。
//
// 规则：
//   - GET /  → 管理界面（只显示设置，不显示成员/设备/会话，因为数据不在本机）
//   - /api/member/* → 本地设置（令牌要拿去主节点验一次，角色必须是 admin）
//   - 其余 /api/* → 原样转给主节点，桌面端/手机端指向本机也能正常登录

// memberHandler 在 master 路由表之外再包一层：命中本地的走本地，其余全代理。
func (s *Server) memberHandler(mux http.Handler) http.Handler {
	local := http.NewServeMux()
	local.HandleFunc("GET /api/member/overview", s.memberOverview)
	local.HandleFunc("GET /api/member/settings", s.memberGetSettings)
	local.HandleFunc("POST /api/member/settings", s.memberSetSettings)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/member/"):
			local.ServeHTTP(w, r)
		case r.URL.Path == "/api/health":
			// 这条必须自己答：管理界面靠它判断"我是成员节点还是主节点"，
			// 转发给主节点会拿到 master，界面就会以为自己能管全部数据。
			mux.ServeHTTP(w, r)
		case r.URL.Path == "/" || !strings.HasPrefix(r.URL.Path, "/api/"):
			mux.ServeHTTP(w, r) // 管理界面（前端按 mode=member 只画设置页）
		default:
			s.proxyToMaster(w, r)
		}
	})
}

// proxyToMaster 把请求转给主节点，主节点地址变了立即生效。
func (s *Server) proxyToMaster(w http.ResponseWriter, r *http.Request) {
	base, err := url.Parse(strings.TrimRight(s.masterURL, "/"))
	if err != nil || base.Host == "" {
		fail(w, http.StatusBadGateway, "这台节点还没配主节点地址，先在设置里填上")
		return
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(base)
			pr.Out.Host = base.Host
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			fail(w, http.StatusBadGateway, "连不上主节点："+err.Error())
		},
		FlushInterval: 200 * time.Millisecond,
	}
	p.ServeHTTP(w, r)
}

// masterMe 拿令牌去主节点换身份，顺便确认这人是不是管理员。
func (s *Server) masterMe(r *http.Request) (*User, error) {
	base := strings.TrimRight(s.masterURL, "/")
	if base == "" {
		return nil, errors.New("没配主节点地址")
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, base+"/api/me", nil)
	if err != nil {
		return nil, err
	}
	if tok := bearer(r); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("X-Yun-Client", "yunremote-console")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("主节点不认这个令牌")
	}
	var body struct {
		User *User `json:"user"`
	}
	if err := json.Unmarshal(buf.Bytes(), &body); err != nil || body.User == nil {
		return nil, errors.New("主节点返回的账号信息看不懂")
	}
	return body.User, nil
}

func (s *Server) memberCall(w http.ResponseWriter, r *http.Request) (*User, bool) {
	u, err := s.masterMe(r)
	if err != nil {
		fail(w, http.StatusUnauthorized, "先登录主节点账号："+err.Error())
		return nil, false
	}
	if u.Role != "admin" {
		fail(w, http.StatusForbidden, "只有管理员能改这台节点的设置")
		return nil, false
	}
	return u, true
}

func (s *Server) memberOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.memberCall(w, r); !ok {
		return
	}
	all, _ := s.allSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  s.ver,
		"mode":     s.mode,
		"master":   s.masterURL,
		"listen":   s.listen,
		"tls":      s.tlsAddr,
		"uptime":   int64(time.Since(s.started).Seconds()),
		"db_path":  s.st.DBFilePath(),
		"settings": all,
		"now":      time.Now().Unix(),
	})
}

func (s *Server) memberGetSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.memberCall(w, r); !ok {
		return
	}
	all, err := s.allSettings()
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取设置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": all, "master": s.masterURL})
}

func (s *Server) memberSetSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := s.memberCall(w, r)
	if !ok {
		return
	}
	var req map[string]string
	if err := decodeLen(r, &req, 8<<10); err != nil {
		fail(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	for k, v := range req {
		if k != "node_name" && k != "master_url" {
			continue // 成员节点只让改这两项，其余留在主节点
		}
		v = strings.TrimSpace(v)
		if k == "master_url" {
			if v != "" && !strings.HasPrefix(v, "http") {
				fail(w, http.StatusBadRequest, "主节点地址要以 http:// 或 https:// 开头")
				return
			}
			s.masterURL = v
		}
		if err := s.st.SetSetting(k, v); err != nil {
			fail(w, http.StatusInternalServerError, "保存设置失败")
			return
		}
	}
	s.st.Audit(u.ID, "member_settings", "", clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
