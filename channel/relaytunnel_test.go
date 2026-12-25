package channel

import (
	"context"
	"net"
	"testing"
	"time"
)

// 中继路径：把两条 TCP 连接（相当于中继服务器配对好的两条腿）各自伪装成 UDP socket，
// 在它们上面跑同一套 QUIC 握手与开流，证明「打不通直连也能用」。
func TestRelayTunnelRoundTrip(t *testing.T) {
	sess := Session("987654321")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	lnTCP, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("假中继监听失败: %v", err)
	}
	defer lnTCP.Close()

	accept := make(chan net.Conn, 1)
	go func() {
		c, err := lnTCP.Accept()
		if err == nil {
			accept <- c
		}
	}()

	c1, err := net.Dial("tcp", lnTCP.Addr().String())
	if err != nil {
		t.Fatalf("第一条腿拨号失败: %v", err)
	}
	c2 := <-accept
	defer c2.Close()
	defer c1.Close()

	// 服务端在中继腿上监听
	ln, err := ListenTunnel(newRelayPacketConn(c1), sess, "tcp-relay")
	if err != nil {
		t.Fatalf("中继 QUIC 监听失败: %v", err)
	}
	defer ln.Close()

	done := make(chan error, 1)
	go func() {
		tun, err := ln.Accept(ctx)
		if err != nil {
			done <- err
			return
		}
		st, err := tun.AcceptStream(ctx)
		if err != nil {
			done <- err
			return
		}
		buf := make([]byte, 4)
		if _, err := st.Read(buf); err != nil {
			done <- err
			return
		}
		_, err = st.Write([]byte("ok!!"))
		done <- err
	}()

	tun, err := DialTunnel(ctx, newRelayPacketConn(c2), &net.UDPAddr{}, sess, "tcp-relay")
	if err != nil {
		t.Fatalf("中继拨号失败: %v", err)
	}
	defer tun.Close()

	st, err := tun.OpenStream(ctx)
	if err != nil {
		t.Fatalf("开流失败: %v", err)
	}
	if _, err := st.Write([]byte("hey!")); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := st.Read(buf); err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if string(buf) != "ok!!" {
		t.Fatalf("回包不对: %q", buf)
	}
	if err := <-done; err != nil {
		t.Fatalf("服务端出错: %v", err)
	}
}
