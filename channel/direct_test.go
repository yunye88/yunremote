package channel

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestLinkCodec(t *testing.T) {
	pub := &net.UDPAddr{IP: net.IPv4(58, 51, 88, 67), Port: 43210}
	lan := &net.UDPAddr{IP: net.IPv4(192, 168, 0, 60), Port: 43210}
	tok := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	code := encodeLink(pub, lan, tok)
	if code[:4] != "YR1-" {
		t.Fatalf("前缀不对: %s", code)
	}
	got, err := decodeLink(" " + code + "\n")
	if err != nil {
		t.Fatalf("解不开: %v", err)
	}
	if got.pub.String() != pub.String() || got.lan.String() != lan.String() || got.token != tok {
		t.Fatalf("解出来不一样: %+v", got)
	}
	if _, err := decodeLink("YR1-###"); err == nil {
		t.Fatal("坏码应该报错")
	}
	if _, err := decodeLink(""); err == nil {
		t.Fatal("空码应该报错")
	}
}

func TestLinkSessionSymmetric(t *testing.T) {
	a := [8]byte{9, 9, 9, 9, 9, 9, 9, 9}
	b := [8]byte{1, 1, 1, 1, 1, 1, 1, 1}
	if linkSession(a, b) != linkSession(b, a) {
		t.Fatal("两边算出来的会话密钥必须一样")
	}
	if linkSession(a, b) == linkSession(a, a) {
		t.Fatal("不同对端不该撞密钥")
	}
}

// 同一台机器上绑两个回环端口，把连码里的地址换成 127.0.0.1 来跑完整的打洞 + QUIC 握手。
func newLoopLink(t *testing.T, tok [8]byte) *LinkServer {
	t.Helper()
	raw, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := raw.LocalAddr().(*net.UDPAddr).Port
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
	l := &LinkServer{raw: raw, pub: addr, lan: addr, token: tok, log: t.Logf}
	l.code = encodeLink(addr, addr, tok)
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestLinkPunchAndTunnel(t *testing.T) {
	a := newLoopLink(t, [8]byte{0x11, 0, 0, 0, 0, 0, 0, 1})
	b := newLoopLink(t, [8]byte{0x22, 0, 0, 0, 0, 0, 0, 2})

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	type res struct {
		tun *Tunnel
		err error
	}
	ca := make(chan res, 1)
	cb := make(chan res, 1)
	go func() { tun, err := a.Connect(ctx, b.code); ca <- res{tun, err} }()
	go func() { tun, err := b.Connect(ctx, a.code); cb <- res{tun, err} }()

	var ta, tb *Tunnel
	for i := 0; i < 2; i++ {
		select {
		case r := <-ca:
			if r.err != nil {
				t.Fatalf("A 侧失败: %v", r.err)
			}
			ta = r.tun
		case r := <-cb:
			if r.err != nil {
				t.Fatalf("B 侧失败: %v", r.err)
			}
			tb = r.tun
		case <-ctx.Done():
			t.Fatal("超时")
		}
	}
	defer ta.Close()
	defer tb.Close()

	// 用一条流验证通道真的能跑数据（远控 / 文件都靠它）
	sctx, scancel := context.WithTimeout(ctx, 10*time.Second)
	defer scancel()
	stream, err := ta.OpenStream(sctx)
	if err != nil {
		t.Fatalf("开流失败: %v", err)
	}
	want := []byte("yunremote-link-ok")
	if _, err := stream.Write(want); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	_ = stream.Close()

	as, err := tb.AcceptStream(sctx)
	if err != nil {
		t.Fatalf("收流失败: %v", err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(as, got); err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("数据不对: %q", got)
	}
}

func TestLinkRejectsSelfCode(t *testing.T) {
	a := newLoopLink(t, [8]byte{7})
	if _, err := a.Connect(context.Background(), a.code); err == nil {
		t.Fatal("填自己的连码应该被拦下")
	}
}
