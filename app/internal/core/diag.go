package core

import (
	"context"
	"fmt"
	"time"

	"yunremote/channel"
	"yunremote/gateway"
	"yunremote/identity"
)

// Check 一条诊断结果。Level：ok / warn / fail。
type Check struct {
	Name   string `json:"name"`
	Level  string `json:"level"`
	Detail string `json:"detail"`
}

// Diagnose 把「能不能用」拆成几步逐一验证，出问题时能直接看出卡在哪一环。
func Diagnose(ctx context.Context, cfg Config, code string) []Check {
	var out []Check
	add := func(name, level, detail string) {
		out = append(out, Check{Name: name, Level: level, Detail: detail})
	}

	// 1. 配置
	if cfg.Hub == "" {
		add("配置", "fail", "还没填会合服务器地址")
		return out
	}
	add("会合服务器地址", "ok", cfg.Hub)

	// 2. 服务器可达 + 令牌
	ctx2, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	st, err := GetStatus(ctx2, cfg.Hub, cfg.Token)
	if err != nil {
		add("会合服务器", "fail", err.Error())
	} else {
		add("会合服务器", "ok", fmt.Sprintf("版本 %s，已运行 %s", st.Version, st.Uptime))
	}

	// 3. 本机识别码
	if code == "" {
		add("本机识别码", "fail", "还没有设备身份")
	} else if !identity.ValidCode(code) {
		add("本机识别码", "warn", "识别码格式异常："+identity.FormatCode(code))
	} else {
		add("本机识别码", "ok", identity.FormatCode(code))
	}

	// 4. 对方是否在线（被控端是否已登记）
	dial := cfg.DialCode(code)
	ep, err := channel.Find(cfg.Hub, cfg.Token, dial, 6*time.Second)
	if err != nil {
		add("被控端在线", "warn", "本机自己还没有作为被控端登记（本机没在待命，或刚启动）")
	} else {
		add("被控端在线", "ok", fmt.Sprintf("%s:%d（%d 秒前登记）", ep.IP, ep.Port, ep.Age))
	}

	// 5. 通道能不能建起来
	kind, elapsed, err := Probe(ctx, cfg.Hub, cfg.Token, dial)
	if err != nil {
		add("通道", "fail", "连不上自己："+err.Error())
	} else {
		add("通道", "ok", fmt.Sprintf("%s，握手 %s", kindName(kind), elapsed.Round(time.Millisecond)))
	}

	// 6. 内网代理：拿第一条启用的转发目标试一下
	if kind != "" {
		for _, f := range cfg.Forwards {
			if !f.Enabled {
				continue
			}
			start := time.Now()
			cl := NewClient(cfg.Hub, cfg.Token, dial, nil)
			cctx, ccancel := context.WithTimeout(ctx, 12*time.Second)
			conn, derr := cl.Dial(cctx, f.Target)
			ccancel()
			cl.Drop()
			if derr != nil {
				add("内网转发", "fail", fmt.Sprintf("%s → %s：%v", f.Listen, f.Target, derr))
			} else {
				_ = conn.Close()
				add("内网转发", "ok", fmt.Sprintf("%s → %s，%s 接通", f.Listen, f.Target, time.Since(start).Round(time.Millisecond)))
			}
			break
		}
	}
	return out
}

func kindName(k string) string {
	switch k {
	case "udp-direct":
		return "UDP 直连（打洞成功，不绕服务器）"
	case "tcp-relay":
		return "TCP 中继（服务器转发）"
	default:
		return k
	}
}

// Gateway 在后台把 SOCKS 与端口转发都挂上，配置改了重启同一份即可。
type Gateway struct {
	cfg  Config
	code string
	log  func(string, ...any)
}

// NewGateway 造一个网关。
func NewGateway(cfg Config, code string, log func(string, ...any)) *Gateway {
	if log == nil {
		log = func(string, ...any) {}
	}
	return &Gateway{cfg: cfg, code: code, log: log}
}

// Dialer 返回一个按需建连的拨号函数（内部复用同一条通道）。
func (g *Gateway) Dialer() gateway.DialFunc {
	cl := NewClient(g.cfg.Hub, g.cfg.Token, g.cfg.DialCode(g.code), g.log)
	return cl.Dial
}
