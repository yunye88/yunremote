package channel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"fmt"
	"math/big"
	"net"
	"time"

	"github.com/quic-go/quic-go"
)

// 数据面用 QUIC：一条打洞成功的 UDP 五元组（或一条中继 TCP 管道）之上，
// 一次握手得到加密、可靠、可多路复用的连接。
//
// 为什么必须可靠：远程桌面、SOCKS 代理、端口转发跑的都是 TCP 语义，
// 裸 UDP 丢一个包就得自己实现重传与拥塞控制——那是重写一遍 QUIC，不值。
//
// 身份如何互认：不用证书授权机构，配对码本身就当预共享密钥用。
// 两端由同一个配对码派生同一个 ed25519 私钥和自签证书，握手时互相比对公钥，
// 对不上就断开。等于「配对码不对，连不上」，而且不吃任何云服务。

const alpn = "yunremote/1"

// nodeIdentity 由配对码派生出确定性身份。同一个配对码在任何机器上算出同一把密钥。
func nodeIdentity(sess [8]byte) (tls.Certificate, ed25519.PublicKey, error) {
	seed := sha256.Sum256(append([]byte("yunremote-node-key-v1|"), sess[:]...))
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)

	serialBytes := sha256.Sum256(append([]byte("yunremote-node-serial-v1|"), sess[:]...))
	tmpl := &x509.Certificate{
		SerialNumber:          new(big.Int).SetBytes(serialBytes[:8]),
		Subject:               pkix.Name{CommonName: "yunremote", Organization: []string{"雲远程"}},
		NotBefore:             time.Now().Add(-24 * time.Hour),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("生成通道证书失败: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, pub, nil
}

// verifyPeer 只接受「公钥等于配对码派生值」的对端。
func verifyPeer(expected ed25519.PublicKey) func([][]byte, [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return fmt.Errorf("对端没有证书")
		}
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return fmt.Errorf("解析对端证书失败: %w", err)
		}
		got, ok := cert.PublicKey.(ed25519.PublicKey)
		if !ok || !got.Equal(expected) {
			return fmt.Errorf("配对码不一致：对端身份与本机派生的不一致")
		}
		return nil
	}
}

func tlsConfigFor(sess [8]byte, server bool) (*tls.Config, error) {
	cert, pub, err := nodeIdentity(sess)
	if err != nil {
		return nil, err
	}
	c := &tls.Config{
		Certificates:          []tls.Certificate{cert},
		NextProtos:            []string{alpn},
		MinVersion:            tls.VersionTLS13,
		InsecureSkipVerify:    true, // 校验交给下面的回调：只认配对码派生的公钥
		VerifyPeerCertificate: verifyPeer(pub),
	}
	if server {
		c.ClientAuth = tls.RequireAnyClientCert
	}
	return c, nil
}

func quicConf(kind string) *quic.Config {
	c := &quic.Config{
		HandshakeIdleTimeout:  8 * time.Second,
		MaxIdleTimeout:        90 * time.Second,
		KeepAlivePeriod:       15 * time.Second,
		MaxIncomingStreams:    512,
		MaxIncomingUniStreams: 8,
		InitialPacketSize:     1200, // 中继走 TCP 时也留出余量，避免超 MTU
	}
	if kind == "tcp-relay" {
		// 中继要多绕几跳（两端 → hub → 两端），握手 RTT 比直连高一个量级，
		// 8 秒的握手空闲超时会被打穿，表现就是「中继通道也没连上」。
		c.HandshakeIdleTimeout = 25 * time.Second
		c.MaxIdleTimeout = 120 * time.Second
		c.KeepAlivePeriod = 10 * time.Second
	}
	return c
}

// Tunnel 一条已建立的通道：加密、可靠、可开多条流。
type Tunnel struct {
	Conn *quic.Conn
	tr   *quic.Transport
	kind string
	owns bool // 只有主动拨号的一方拥有 transport；服务端是共享的，不能跟着单条通道关
}

// Kind 返回通道类型（udp-direct / tcp-relay）。
func (t *Tunnel) Kind() string { return t.kind }

// OpenStream 开一条新流（主控端用）。
func (t *Tunnel) OpenStream(ctx context.Context) (*quic.Stream, error) {
	return t.Conn.OpenStreamSync(ctx)
}

// AcceptStream 接收对方开来的流（被控端用）。
func (t *Tunnel) AcceptStream(ctx context.Context) (*quic.Stream, error) {
	return t.Conn.AcceptStream(ctx)
}

// RemoteAddr 对端地址。
func (t *Tunnel) RemoteAddr() net.Addr { return t.Conn.RemoteAddr() }

// Close 关连接并释放底层 transport。
func (t *Tunnel) Close() error {
	_ = t.Conn.CloseWithError(0, "")
	if t.owns && t.tr != nil {
		return t.tr.Close()
	}
	return nil
}

// DialTunnel 在给定 PacketConn 上主动握一条通道。peer 是对方地址（直连时是打洞学到的地址）。
func DialTunnel(ctx context.Context, pc net.PacketConn, peer net.Addr, sess [8]byte, kind string) (*Tunnel, error) {
	tc, err := tlsConfigFor(sess, false)
	if err != nil {
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	conn, err := tr.Dial(ctx, peer, tc, quicConf(kind))
	if err != nil {
		_ = tr.Close()
		return nil, fmt.Errorf("通道握手失败: %w", err)
	}
	return &Tunnel{Conn: conn, tr: tr, kind: kind, owns: true}, nil
}

// TunnelListener 服务端监听：等着别人连进来。
type TunnelListener struct {
	ln   *quic.Listener
	tr   *quic.Transport
	kind string
}

// ListenTunnel 在给定 PacketConn 上开始监听。
func ListenTunnel(pc net.PacketConn, sess [8]byte, kind string) (*TunnelListener, error) {
	tc, err := tlsConfigFor(sess, true)
	if err != nil {
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	ln, err := tr.Listen(tc, quicConf(kind))
	if err != nil {
		_ = tr.Close()
		return nil, fmt.Errorf("通道监听失败: %w", err)
	}
	return &TunnelListener{ln: ln, tr: tr, kind: kind}, nil
}

// Accept 等一条进来的通道。
func (l *TunnelListener) Accept(ctx context.Context) (*Tunnel, error) {
	conn, err := l.ln.Accept(ctx)
	if err != nil {
		return nil, err
	}
	return &Tunnel{Conn: conn, tr: l.tr, kind: l.kind}, nil
}

// Close 关闭监听。
func (l *TunnelListener) Close() error {
	_ = l.ln.Close()
	return l.tr.Close()
}

// SessionFromCode 便于外部把识别码直接变成会话号。
func SessionFromCode(code string) [8]byte { return Session(code) }

// SessionID 打印会话号，日志里用来区分不同配对。
func SessionID(sess [8]byte) string { return fmt.Sprintf("%08x", binary.BigEndian.Uint32(sess[:4])) }
