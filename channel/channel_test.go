package channel

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestSessionStable(t *testing.T) {
	a := Session("9648556711")
	b := Session("9648556711")
	if a != b {
		t.Fatalf("同一个配对码必须派生出同一个会话号")
	}
	if Session("9648556712") == a {
		t.Fatalf("不同配对码不该撞会话号")
	}
}

func TestEncodeDecode(t *testing.T) {
	s := Session("abc")
	raw := Encode(Packet{Type: TypePing, Session: s, Payload: PingPayload(7, 1234)})
	pkt, err := Decode(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if pkt.Type != TypePing || pkt.Session != s {
		t.Fatalf("解析结果不对: %+v", pkt)
	}
	seq, ms, ok := ParsePing(pkt.Payload)
	if !ok || seq != 7 || ms != 1234 {
		t.Fatalf("负载不对: seq=%d ms=%d ok=%v", seq, ms, ok)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	if _, err := Decode([]byte("XX")); err == nil {
		t.Fatal("短包应报错")
	}
	raw := Encode(Packet{Type: TypeHello, Session: Session("x")})
	raw[0] = 'Z'
	if _, err := Decode(raw); err == nil {
		t.Fatal("魔数不对应报错")
	}
	raw = Encode(Packet{Type: TypeHello, Session: Session("x")})
	raw[3] = 9
	if _, err := Decode(raw); err == nil {
		t.Fatal("版本不对应报错")
	}
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	pkt := Encode(Packet{Type: TypePong, Session: Session("f"), Payload: PingPayload(1, 2)})
	if err := WriteFrame(&buf, pkt); err != nil {
		t.Fatalf("写帧失败: %v", err)
	}
	got, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("读帧失败: %v", err)
	}
	if !bytes.Equal(got, pkt) {
		t.Fatal("帧内容不一致")
	}
}

// TestPunchAndMeasure 两个 socket 互相打洞，然后测 5 个包，全收才算通。
func TestPunchAndMeasure(t *testing.T) {
	sess := Session("punch-test")
	a, err := ListenUDP("127.0.0.1:0", sess)
	if err != nil {
		t.Fatalf("A 监听失败: %v", err)
	}
	defer a.Close()
	b, err := ListenUDP("127.0.0.1:0", sess)
	if err != nil {
		t.Fatalf("B 监听失败: %v", err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.Serve(ctx)
	b.Serve(ctx)

	bAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: b.LocalPort()}
	if err := a.Punch(ctx, bAddr, 10, 100*time.Millisecond); err != nil {
		t.Fatalf("打洞失败: %v", err)
	}
	if a.Peer() == nil || b.Peer() == nil {
		t.Fatalf("打洞后两边都该学到对方地址: a=%v b=%v", a.Peer(), b.Peer())
	}

	st := Measure(a, 5, 20*time.Millisecond, 1*time.Second)
	if st.Recv != 5 {
		t.Fatalf("应收到 5 个回包，实际 %d（丢 %d）", st.Recv, st.Lost)
	}
	// 注意：Windows 时钟粒度约 0.5ms，本机回环的 RTT 常被量成 0，
	// 所以这里只校验「收到回包」与「评价非空」，不强制 RTT > 0。
	if st.Grade() == "" {
		t.Fatal("评价不该为空")
	}
	if st.LossPercent() != 0 {
		t.Fatalf("本机回环不该丢包: %+v", st)
	}
}

// TestWrongSessionIgnored 会话号不同的包必须被丢掉，防止串线。
func TestWrongSessionIgnored(t *testing.T) {
	a, _ := ListenUDP("127.0.0.1:0", Session("one"))
	defer a.Close()
	b, _ := ListenUDP("127.0.0.1:0", Session("two"))
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a.Serve(ctx)
	b.Serve(ctx)

	bAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: b.LocalPort()}
	cctx, c2 := context.WithTimeout(ctx, 600*time.Millisecond)
	defer c2()
	if err := a.Punch(cctx, bAddr, 3, 100*time.Millisecond); err == nil {
		t.Fatal("会话号不同却打洞成功了，说明过滤失效")
	}
	if b.Peer() != nil {
		t.Fatal("B 不该学到 A 的地址")
	}
}
