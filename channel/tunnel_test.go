package channel

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

// 直连路径的完整演练：打洞 → 交出 socket → 服务端 QUIC 监听 → 客户端拨号 → 开流收发。
// 这条链路是远程与内网访问的地基，任何一环坏了都要在这里先暴露。
func TestDirectTunnelRoundTrip(t *testing.T) {
	sess := Session("123456789")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	srv, err := ListenUDP("127.0.0.1:0", sess)
	if err != nil {
		t.Fatalf("服务端监听失败: %v", err)
	}
	srv.Serve(ctx)

	cli, err := ListenUDP("127.0.0.1:0", sess)
	if err != nil {
		t.Fatalf("客户端监听失败: %v", err)
	}
	cli.Serve(ctx)

	target, err := net.ResolveUDPAddr("udp", fmt.Sprintf("127.0.0.1:%d", srv.LocalPort()))
	if err != nil {
		t.Fatalf("解析地址失败: %v", err)
	}
	if err := cli.Punch(ctx, target, 10, 100*time.Millisecond); err != nil {
		t.Fatalf("打洞失败: %v", err)
	}

	select {
	case <-srv.onPeer:
	case <-time.After(3 * time.Second):
		t.Fatal("服务端没学到对方地址")
	}
	spc, err := srv.Handoff()
	if err != nil {
		t.Fatalf("服务端交出 socket 失败: %v", err)
	}
	ln, err := ListenTunnel(spc, sess, "udp-direct")
	if err != nil {
		t.Fatalf("服务端 QUIC 监听失败: %v", err)
	}
	defer ln.Close()

	got := make(chan string, 1)
	go func() {
		tun, err := ln.Accept(ctx)
		if err != nil {
			got <- "accept: " + err.Error()
			return
		}
		st, err := tun.AcceptStream(ctx)
		if err != nil {
			got <- "stream: " + err.Error()
			return
		}
		buf := make([]byte, 5)
		_, _ = st.Read(buf)
		_, _ = st.Write([]byte("pong!"))
		got <- string(buf)
	}()

	cpc, err := cli.Handoff()
	if err != nil {
		t.Fatalf("客户端交出 socket 失败: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	tun, err := DialTunnel(ctx, cpc, target, sess, "udp-direct")
	if err != nil {
		t.Fatalf("客户端拨号失败: %v", err)
	}
	defer tun.Close()

	st, err := tun.OpenStream(ctx)
	if err != nil {
		t.Fatalf("开流失败: %v", err)
	}
	if _, err := st.Write([]byte("ping!")); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	buf := make([]byte, 5)
	if _, err := st.Read(buf); err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if string(buf) != "pong!" {
		t.Fatalf("回包不对: %q", buf)
	}
	select {
	case v := <-got:
		if v != "ping!" {
			t.Fatalf("服务端收到 %q", v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("服务端没回话")
	}
}
