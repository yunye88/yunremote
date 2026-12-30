package main

// mesh.go —— 飞牛端的组网宿主（5.0 重写）
//
// 5.0 起组网升为核心模块：内核凭据、起停、状态、防火墙放行全部搬进
// core/mesh（桌面端、安卓端共用同一套）。飞牛端这里只剩两件事：
//   - 按 NAS 的实际情况构造核心模块（数据目录、宣告的局域网段、Linux 放行钩子）；
//   - 把核心模块的状态挂到面板接口上，供桌面端与手机端读取。
//
// 这样做的好处：同一张网的凭据与状态只有一套实现，三端不会再出现「各存一份、
// 行为不一致」的问题；以后改内核参数只改一处。

import (
	"encoding/json"
	"log"
	"net/http"

	coremesh "yunremote/core/mesh"
)

// Mesh 组网内核：实现已迁到核心模块，这里保留类型别名，调用方无需改动。
type Mesh = coremesh.Manager

// newMesh 用 NAS 的数据目录构造核心模块。
func newMesh(dataDir, exportCIDR string) *Mesh {
	logf := func(f string, a ...any) { log.Printf(f, a...) }
	return coremesh.New(coremesh.Options{
		DataDir:    dataDir,
		ExportCIDR: exportCIDR,
		Hostname:   "yunremote-nas",
		Logf:       logf,
		Hook:       coremesh.DefaultHook(logf),
	})
}

// registerMesh 挂载 /api/mesh 系列路由（字段与 4.x 完全一致，面板不用改）。
func registerMesh(mux *http.ServeMux, m *Mesh) {
	mux.HandleFunc("GET /api/mesh", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.State())
	}))

	// 客户端（桌面端 App）拉取组网凭据：包含密钥，所以必须带 token。
	mux.HandleFunc("GET /api/mesh/client", guard(func(w http.ResponseWriter, r *http.Request) {
		p := m.Profile()
		writeJSON(w, http.StatusOK, map[string]any{
			"network_name":   p.NetworkName,
			"network_secret": p.NetworkSecret,
			"ipv4":           p.IPv4,
			"export_cidr":    p.ExportCIDR,
			"peers":          p.Peers,
			"toml":           m.TOML("我的设备"),
			"hint":           "装好 EasyTier 客户端导入上面的 TOML，或直接用本软件的组网功能；加入后直接用家里局域网 IP 访问电脑。",
		})
	}))

	mux.HandleFunc("POST /api/mesh/toggle", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "参数错误"})
			return
		}
		if err := m.SetEnabled(*in.Enabled); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, m.State())
	}))

	// 换一套凭据（怀疑泄露时用）。会让已加入的设备全部掉线，需要重新领取。
	mux.HandleFunc("POST /api/mesh/rotate", guard(func(w http.ResponseWriter, r *http.Request) {
		if err := m.Rotate(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, m.State())
	}))
}
