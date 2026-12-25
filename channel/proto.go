// Package channel 是雲远程的 M2 通道层：负责让两台设备「先试直连，直连不行再走中继」。
//
// 设计要点：
//   - 不依赖任何第三方库，UDP 与 TCP 中继共用同一套报文格式；
//   - 打洞只做一件事：双方互相往对方的公网地址发 HELLO，谁先收到 HELLO 就回 ACK，
//     之后这条五元组就被两边的 NAT 记住了；
//   - 报文里带会话号（由配对码派生），串到别人会话的包直接丢；
//   - 直连与中继之上都跑 PING/PONG，用同一套指标衡量线路好不好。
package channel

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

const (
	magic0 = 'Y'
	magic1 = 'R'
	magic2 = '2'
	protoV = 1
)

// 报文类型。
const (
	TypeHello    byte = 1 // 打洞：我来找你了
	TypeHelloAck byte = 2 // 打洞：收到，回你一个
	TypePing     byte = 3 // 延迟探测，payload = seq(4) + 发送时刻毫秒(4)
	TypePong     byte = 4 // 延迟探测回包，payload 原样带回
)

// headerLen = magic(3) + ver(1) + type(1) + session(8)
const headerLen = 13

// ErrBadPacket 报文格式不对（长度、魔数、版本）。
var ErrBadPacket = errors.New("channel: 报文格式错误")

// Session 由配对码派生 8 字节会话号，两边算出来必须一样。
func Session(pairCode string) [8]byte {
	sum := sha256.Sum256([]byte("yunremote-session-v1|" + pairCode))
	var s [8]byte
	copy(s[:], sum[:8])
	return s
}

// Packet 一个通道报文。
type Packet struct {
	Type    byte
	Session [8]byte
	Payload []byte
}

// Encode 序列化成线上字节（UDP 直接发，TCP 前面再补 2 字节长度）。
func Encode(p Packet) []byte {
	buf := make([]byte, headerLen+len(p.Payload))
	buf[0], buf[1], buf[2] = magic0, magic1, magic2
	buf[3] = protoV
	buf[4] = p.Type
	copy(buf[5:13], p.Session[:])
	copy(buf[headerLen:], p.Payload)
	return buf
}

// Decode 解析字节，校验魔数与版本。
func Decode(buf []byte) (Packet, error) {
	if len(buf) < headerLen || buf[0] != magic0 || buf[1] != magic1 || buf[2] != magic2 {
		return Packet{}, ErrBadPacket
	}
	if buf[3] != protoV {
		return Packet{}, fmt.Errorf("%w: 版本 %d 不支持", ErrBadPacket, buf[3])
	}
	var p Packet
	p.Type = buf[4]
	copy(p.Session[:], buf[5:13])
	if len(buf) > headerLen {
		p.Payload = append([]byte(nil), buf[headerLen:]...)
	}
	return p, nil
}

// PingPayload 组 PING 的 8 字节负载。
func PingPayload(seq uint32, sendMS uint32) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint32(b[0:4], seq)
	binary.BigEndian.PutUint32(b[4:8], sendMS)
	return b
}

// ParsePing 解析 PING/PONG 的 8 字节负载。
func ParsePing(payload []byte) (seq uint32, sendMS uint32, ok bool) {
	if len(payload) < 8 {
		return 0, 0, false
	}
	return binary.BigEndian.Uint32(payload[0:4]), binary.BigEndian.Uint32(payload[4:8]), true
}

// UDPAddrString 便于日志里统一打印 ip:port。
func UDPAddrString(a *net.UDPAddr) string {
	if a == nil {
		return ""
	}
	return a.String()
}
