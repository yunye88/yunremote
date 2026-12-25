// yunremote-peer：M2 通道的验证与运维工具。
//
// 两个子命令就能看清一条线路的成色：
//
//	yunremote-peer serve -hub http://<中心> -token <令牌> -code <配对码> -udp :43000
//	yunremote-peer probe -hub http://<中心> -token <令牌> -peer <配对码>
//
// serve 挂在被控机上：向会合服务器登记 UDP 端口，同时在中心留一条中继连接待命。
// probe 在主控机上跑：先打洞直连，打不通自动走中继，最后打 60 个探测包给结论。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"yunremote/channel"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:])
	case "probe":
		runProbe(os.Args[2:])
	case "find":
		runFind(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Print(`yunremote-peer —— 雲远程通道工具

用法:
  yunremote-peer serve -hub URL [选项]   被控端：登记地址、等对端打洞、中继待命
  yunremote-peer probe -hub URL [选项]   主控端：打洞直连，失败走中继，并测延迟
  yunremote-peer find  -hub URL -peer X  只查对方登记的地址

公共选项:
  -hub    http://127.0.0.1:8088   会合服务器（面板地址）
  -token  面板令牌（配置里 token 字段，留空表示服务器没设令牌）

serve 选项:
  -code   本机对外的配对码（默认取本机识别码，去掉空格与横线）
  -udp    监听端口，如 :43000（默认 :0 让系统挑）
  -announce-interval  多久重新登记一次（默认 20s，服务器记录 60s 过期）

probe 选项:
  -peer   对方配对码（必填）
  -relay-only  跳过打洞，直接测中继
  -count  探测包数（默认 60）
  -interval  探测间隔（默认 200ms）
`)
	os.Exit(2)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	hub := fs.String("hub", "http://127.0.0.1:8088", "会合服务器地址")
	token := fs.String("token", "", "面板令牌")
	code := fs.String("code", "", "本机配对码")
	udpAddr := fs.String("udp", ":0", "UDP 监听地址")
	announceEvery := fs.Duration("announce-interval", 20*time.Second, "重新登记间隔")
	_ = fs.Parse(args)

	c := *code
	if c == "" {
		c = localCode()
	}
	session := channel.Session(c)
	peer, err := channel.ListenUDP(*udpAddr, session)
	if err != nil {
		fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	peer.Serve(ctx)

	fmt.Printf("雲远程 · 通道待命\n")
	fmt.Printf("配对码      %s\n", c)
	fmt.Printf("UDP 端口    %d\n", peer.LocalPort())
	fmt.Printf("会合服务器  %s\n", *hub)

	go func() {
		tick := time.NewTicker(*announceEvery)
		defer tick.Stop()
		for {
			ip, err := channel.Announce(*hub, *token, c, peer.LocalPort(), 8*time.Second)
			if err != nil {
				fmt.Printf("登记失败：%v（%s 后重试）\n", err, *announceEvery)
			} else {
				fmt.Printf("已登记：对方可通过 %s:%d 找我（来源 IP %s）\n", ip, peer.LocalPort(), ip)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()

	// 中继待命：中心那边留一条连接，主控端走中继时不必等我们重新连
	go relayStandby(ctx, *hub, *token, session)

	<-ctx.Done()
	fmt.Println("\n通道已停止。")
}

func runProbe(args []string) {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	hub := fs.String("hub", "http://127.0.0.1:8088", "会合服务器地址")
	token := fs.String("token", "", "面板令牌")
	code := fs.String("peer", "", "对方配对码")
	relayOnly := fs.Bool("relay-only", false, "跳过打洞，直接走中继")
	count := fs.Int("count", 60, "探测包数")
	interval := fs.Duration("interval", 200*time.Millisecond, "探测间隔")
	udpAddr := fs.String("udp", ":0", "本机 UDP 端口")
	_ = fs.Parse(args)
	if *code == "" {
		fatal(fmt.Errorf("必须用 -peer 指定对方配对码"))
	}

	session := channel.Session(*code)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !*relayOnly {
		fmt.Println("第 1 步：向会合服务器查对方地址……")
		ep, err := channel.Find(*hub, *token, *code, 8*time.Second)
		if err != nil {
			fmt.Printf("  查不到：%v\n  转为测中继\n", err)
		} else {
			fmt.Printf("  对方登记在 %s:%d（%d 秒前登记）\n", ep.IP, ep.Port, ep.Age)
			target, err := ep.ResolveUDP()
			if err != nil {
				fmt.Printf("  地址解析失败：%v\n", err)
			} else {
				peer, err := channel.ListenUDP(*udpAddr, session)
				if err == nil {
					peer.Serve(ctx)
					fmt.Printf("第 2 步：打洞（最多 10 次，每次间隔 200ms）……\n")
					if err := peer.Punch(ctx, target, 10, 200*time.Millisecond); err != nil {
						fmt.Printf("  打洞失败：%v\n  转为测中继\n", err)
						_ = peer.Close()
					} else {
						fmt.Printf("  打洞成功，直连对方 %s\n", peer.Peer())
						fmt.Println("第 3 步：探测直连线路……")
						st := channel.Measure(peer, *count, *interval, 2*time.Second)
						_ = peer.Close()
						fmt.Println()
						fmt.Println(st.String())
						fmt.Println()
						fmt.Println(conclusion(st, "直连"))
						return
					}
				}
			}
		}
	}

	fmt.Println("第 3 步：走中继测线路……")
	conn, err := channel.DialRelay(*hub, *token, session, "connect", 10*time.Second)
	if err != nil {
		fatal(fmt.Errorf("连中继失败：%w", err))
	}
	link := channel.NewStreamLink(conn, session)
	link.Serve(ctx)
	defer link.Close()
	st := channel.Measure(link, *count, *interval, 2*time.Second)
	fmt.Println()
	fmt.Println(st.String())
	fmt.Println()
	fmt.Println(conclusion(st, "中继"))
}

func runFind(args []string) {
	fs := flag.NewFlagSet("find", flag.ExitOnError)
	hub := fs.String("hub", "http://127.0.0.1:8088", "会合服务器地址")
	token := fs.String("token", "", "面板令牌")
	code := fs.String("peer", "", "对方配对码")
	_ = fs.Parse(args)
	if *code == "" {
		fatal(fmt.Errorf("必须用 -peer 指定对方配对码"))
	}
	ep, err := channel.Find(*hub, *token, *code, 8*time.Second)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("配对码 %s 登记在 %s:%d（%d 秒前）\n", ep.Code, ep.IP, ep.Port, ep.Age)
}

// relayStandby 反复维持一条「listen」中继连接，断了就重连。
func relayStandby(ctx context.Context, hub, token string, session [8]byte) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		conn, err := channel.DialRelay(hub, token, session, "listen", 10*time.Second)
		if err != nil {
			fmt.Printf("中继待命连接失败：%v（3 秒后重试）\n", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		link := channel.NewStreamLink(conn, session)
		link.Serve(ctx)
		fmt.Println("中继待命已就绪（主控端可直接走中继）")
		// 阻塞在这里，直到连接断开或退出
		<-ctx.Done()
		_ = link.Close()
		return
	}
}

func conclusion(st channel.Stats, way string) string {
	if st.Recv == 0 {
		return fmt.Sprintf("结论：%s线路完全不通，检查端口、防火墙或对方是否还在。", way)
	}
	return fmt.Sprintf("结论：%s线路「%s」；平均延迟 %s，丢包 %.1f%%。", way, st.Grade(), st.Avg, st.LossPercent())
}

func localCode() string {
	// 默认用主机名当配对码；正式集成时由身份模块的识别码填入（两边必须一致）。
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "yunremote-default"
	}
	return host
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "错误:", err)
	os.Exit(1)
}
