package gateway

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// DialFunc 拿到一条「能连到对方内网」的连接。
type DialFunc func(ctx context.Context, target string) (net.Conn, error)

// ServeSOCKS5 在本机开一个 SOCKS5 代理，请求全部顺着通道送到对方内网执行。
//
// 用法：浏览器、下载器、播放器里把代理设成 127.0.0.1:1080，
// 访问 192.168.0.x 的任何服务都等于在家里的网络里访问。
func ServeSOCKS5(ctx context.Context, listen string, dial DialFunc, log func(string, ...any)) error {
	if log == nil {
		log = func(string, ...any) {}
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", listen, err)
	}
	log("SOCKS5 代理已监听 %s", ln.Addr())
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
				return err
			}
		}
		go serveSocksConn(ctx, c, dial, log)
	}
}

func serveSocksConn(ctx context.Context, c net.Conn, dial DialFunc, log func(string, ...any)) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))

	// 握手：VER NMETHODS METHODS...
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil { // 不要求认证
		return
	}

	// 请求：VER CMD RSV ATYP ADDR PORT
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return
	}
	if req[0] != 5 || req[1] != 1 { // 只支持 CONNECT
		_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	host, err := readSocksAddr(c, req[3])
	if err != nil {
		_, _ = c.Write([]byte{5, 8, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(p[:]))))

	up, err := dial(ctx, target)
	if err != nil {
		log("代理 %s 失败：%v", target, err)
		_, _ = c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0}) // host unreachable
		return
	}
	defer up.Close()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	log("代理已接通 %s", target)
	pipe(pairConn{c}, pairConn{up})
}

// pairConn 让 net.Conn 满足 io.ReadWriteCloser。
type pairConn struct{ net.Conn }

func readSocksAddr(r io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 1:
		b := make([]byte, 4)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case 4:
		b := make([]byte, 16)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return "", err
		}
		b := make([]byte, l[0])
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		return string(b), nil
	}
	return "", fmt.Errorf("不支持的地址类型 %d", atyp)
}
