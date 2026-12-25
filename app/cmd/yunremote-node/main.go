// yunremote-node：无界面的节点。飞牛上当「内网出口」，也可以在别的机器上跑。
//
//	yunremote-node serve   被控端：登记、待命、替对方连内网
//	yunremote-node socks   主控端：把对方内网映射成本机 SOCKS5 代理
//	yunremote-node forward 主控端：把对方内网某个服务接成本机端口
//	yunremote-node diag    体检
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"yunremote/app/internal/camera"
	"yunremote/app/internal/core"
	"yunremote/gateway"
)

func main() {
	setConsole()
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "socks":
		socks(os.Args[2:])
	case "forward":
		forward(os.Args[2:])
	case "diag":
		diag(os.Args[2:])
	case "version":
		fmt.Println("yunremote-node", core.Version)
	default:
		usage()
	}
}

func usage() {
	fmt.Print(`yunremote-node —— 雲远程节点（无界面）

用法:
  yunremote-node serve   [-hub URL] [-token T] [-udp :43000] [-allow CIDR,...]
  yunremote-node socks   [-listen 127.0.0.1:1080]
  yunremote-node forward -listen 127.0.0.1:15666 -target 192.168.0.21:5666
  yunremote-node diag

不带 -hub/-token 时读本机配置文件。
`)
}

// load 读配置并套命令行覆盖。
func load(hub, token, udp *string, allow *string) (core.Config, string, error) {
	cfg, err := core.Load()
	if err != nil {
		return cfg, "", err
	}
	if *hub != "" {
		cfg.Hub = *hub
	}
	if *token != "" {
		cfg.Token = *token
	}
	if *udp != "" {
		cfg.UDPAddr = *udp
	}
	if *allow != "" {
		cfg.Allow = strings.Split(*allow, ",")
	}
	dev, err := core.LoadDevice()
	if err != nil {
		return cfg, "", err
	}
	return cfg, dev.Code, nil
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	hub := fs.String("hub", "", "会合服务器")
	token := fs.String("token", "", "面板令牌")
	udp := fs.String("udp", "", "UDP 监听地址")
	allow := fs.String("allow", "", "允许访问的网段，逗号分隔")
	_ = fs.Parse(args)

	cfg, code, err := load(hub, token, udp, allow)
	if err != nil {
		fmt.Println("启动失败：", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf := func(f string, a ...any) { fmt.Printf("[%s] %s\n", nowClock(), fmt.Sprintf(f, a...)) }
	fmt.Printf("雲远程节点（被控端）· %s\n识别码 %s\n会合服务器 %s\n", core.Version, code, cfg.Hub)

	// 摄像头录像：配了才起，没配不影响待命
	for _, c := range cfg.Cameras {
		if !c.Enabled || strings.TrimSpace(c.URL) == "" {
			continue
		}
		rec := camera.New(camera.Config{Name: c.Name, URL: c.URL, Dir: c.Dir, SegmentSec: c.SegmentSec}, logf)
		go rec.Run(ctx)
	}

	if err := core.NewServer(cfg, code, logf).Run(ctx); err != nil && ctx.Err() == nil {
		fmt.Println("被控端退出：", err)
		os.Exit(1)
	}
}

func socks(args []string) {
	fs := flag.NewFlagSet("socks", flag.ExitOnError)
	listen := fs.String("listen", "", "SOCKS5 监听地址")
	hub := fs.String("hub", "", "会合服务器")
	token := fs.String("token", "", "面板令牌")
	_ = fs.Parse(args)

	cfg, code, err := load(hub, token, new(string), new(string))
	if err != nil {
		fmt.Println("启动失败：", err)
		os.Exit(1)
	}
	if *listen != "" {
		cfg.SocksAddr = *listen
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf := func(f string, a ...any) { fmt.Printf("[%s] %s\n", nowClock(), fmt.Sprintf(f, a...)) }
	gw := core.NewGateway(cfg, code, logf)
	fmt.Printf("雲远程节点（SOCKS5）· %s\n本地代理 %s → 识别码 %s 的内网\n", core.Version, cfg.SocksAddr, cfg.DialCode(code))
	if err := gateway.ServeSOCKS5(ctx, cfg.SocksAddr, gw.Dialer(), logf); err != nil {
		fmt.Println("代理退出：", err)
	}
}

func forward(args []string) {
	fs := flag.NewFlagSet("forward", flag.ExitOnError)
	listen := fs.String("listen", "", "本机监听地址")
	target := fs.String("target", "", "对方内网目标 host:port")
	hub := fs.String("hub", "", "会合服务器")
	token := fs.String("token", "", "面板令牌")
	_ = fs.Parse(args)
	if *listen == "" || *target == "" {
		fmt.Println("forward 需要 -listen 与 -target")
		return
	}
	cfg, code, err := load(hub, token, new(string), new(string))
	if err != nil {
		fmt.Println("启动失败：", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf := func(f string, a ...any) { fmt.Printf("[%s] %s\n", nowClock(), fmt.Sprintf(f, a...)) }
	gw := core.NewGateway(cfg, code, logf)
	if err := gateway.Forward(ctx, *listen, *target, gw.Dialer(), logf); err != nil {
		fmt.Println("转发退出：", err)
	}
}

func diag(args []string) {
	fs := flag.NewFlagSet("diag", flag.ExitOnError)
	hub := fs.String("hub", "", "会合服务器")
	token := fs.String("token", "", "面板令牌")
	_ = fs.Parse(args)
	cfg, code, err := load(hub, token, new(string), new(string))
	if err != nil {
		fmt.Println("启动失败：", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*1000*1000*1000)
	defer cancel()
	fmt.Println("雲远程体检")
	fmt.Println("----------")
	for _, c := range core.Diagnose(ctx, cfg, code) {
		mark := map[string]string{"ok": "✅", "warn": "⚠️ ", "fail": "❌"}[c.Level]
		fmt.Printf("%s %s：%s\n", mark, c.Name, c.Detail)
	}
}
