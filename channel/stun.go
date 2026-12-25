package channel

// 一个极小的 STUN 客户端（RFC 5389 Binding Request），只做一件事：
// 问公网上的 STUN 服务器「你看到我是哪个 IP 和端口」。
//
// 为什么需要它：「连线码」模式不经过会合服务器，两边都不知道自己的公网映射，
// 必须先各自问一下 STUN，才能把「往哪打我」写进连码里交给对方。
//
// 只支持 UDP、只需要 IPv4 的 XOR-MAPPED-ADDRESS，够用且没有依赖。

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"time"
)

const (
	stunMagicCookie = 0x2112A442
	stunBindRequest = 0x0001
	stunBindOK      = 0x0101
	attrMappedAddr  = 0x0001
	attrXorMapped   = 0x0020
)

// DefaultSTUN 依次尝试的公共 STUN 服务器。国内网络下第一个通常最快。
var DefaultSTUN = []string{
	"stun.miwifi.com:3478",
	"stun.cloudflare.com:3478",
	"stun.l.google.com:19302",
	"stun.qq.com:3478",
}

// StunMapped 用 pc 这个已绑定的 UDP socket 问出自己的公网映射。
// 同一个 socket 问出来的结果就是「对方该往哪打」，换 socket 就不对了。
func StunMapped(pc net.PacketConn, server string, timeout time.Duration) (net.IP, int, error) {
	ra, err := net.ResolveUDPAddr("udp", server)
	if err != nil {
		return nil, 0, fmt.Errorf("解析 STUN 地址失败: %w", err)
	}
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], stunBindRequest)
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	txid := req[8:20]
	if _, err := rand.Read(txid); err != nil {
		return nil, 0, err
	}
	if _, err := pc.WriteTo(req, ra); err != nil {
		return nil, 0, fmt.Errorf("发送 STUN 请求失败: %w", err)
	}

	if timeout <= 0 {
		timeout = 1800 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 1500)
	for {
		if err := pc.SetReadDeadline(deadline); err != nil {
			// 某些 PacketConn 不支持 deadline，也只能硬读一次
			_ = err
		}
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return nil, 0, fmt.Errorf("没等到 STUN 回应: %w", err)
		}
		if !sameUDP(from, ra) {
			continue // 别的包，扔掉继续等
		}
		ip, port, ok := parseStun(buf[:n], txid)
		if !ok {
			continue
		}
		return ip, port, nil
	}
}

func sameUDP(a, b net.Addr) bool {
	ua, ok1 := a.(*net.UDPAddr)
	ub, ok2 := b.(*net.UDPAddr)
	if !ok1 || !ok2 {
		return true
	}
	return ua.Port == ub.Port && ua.IP.Equal(ub.IP)
}

func parseStun(b []byte, txid []byte) (net.IP, int, bool) {
	if len(b) < 20 {
		return nil, 0, false
	}
	typ := binary.BigEndian.Uint16(b[0:2])
	if typ != stunBindOK {
		return nil, 0, false
	}
	if binary.BigEndian.Uint32(b[4:8]) != stunMagicCookie {
		return nil, 0, false
	}
	if string(b[8:20]) != string(txid) {
		return nil, 0, false
	}
	blen := int(binary.BigEndian.Uint16(b[2:4]))
	p := b[20:]
	if blen > len(p) {
		blen = len(p)
	}
	p = p[:blen]
	for len(p) >= 4 {
		at := binary.BigEndian.Uint16(p[0:2])
		al := int(binary.BigEndian.Uint16(p[2:4]))
		if 4+al > len(p) {
			return nil, 0, false
		}
		val := p[4 : 4+al]
		switch at {
		case attrXorMapped:
			if al < 8 || val[1] != 0x01 {
				return nil, 0, false
			}
			port := int(binary.BigEndian.Uint16(val[2:4]) ^ uint16(stunMagicCookie>>16))
			ip := net.IPv4(val[4]^0x21, val[5]^0x12, val[6]^0xA4, val[7]^0x42)
			return ip, port, true
		case attrMappedAddr:
			if al < 8 || val[1] != 0x01 {
				return nil, 0, false
			}
			port := int(binary.BigEndian.Uint16(val[2:4]))
			ip := net.IPv4(val[4], val[5], val[6], val[7])
			return ip, port, true
		}
		// 属性按 4 字节对齐
		step := 4 + al
		if al%4 != 0 {
			step += 4 - al%4
		}
		if step > len(p) {
			return nil, 0, false
		}
		p = p[step:]
	}
	return nil, 0, false
}
