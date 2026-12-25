package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/curve25519"
)

// WireGuard 密钥对：私钥用于服务端，公钥写进客户端配置。
type WGKeys struct {
	Private string `json:"private"`
	Public  string `json:"public"`
	Address string `json:"address"`
	Port    int    `json:"port"`
}

func randomDigits(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			b.WriteByte('0')
			continue
		}
		b.WriteByte(byte('0' + v.Int64()))
	}
	return b.String()
}

func newWGKeys() (WGKeys, error) {
	priv := make([]byte, 32)
	if _, err := rand.Read(priv); err != nil {
		return WGKeys{}, err
	}
	// WireGuard 要求私钥做 clamp，否则与标准实现不互通。
	priv[0] &= 248
	priv[31] &= 127
	priv[31] |= 64
	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		return WGKeys{}, err
	}
	return WGKeys{
		Private: base64.StdEncoding.EncodeToString(priv),
		Public:  base64.StdEncoding.EncodeToString(pub),
		Address: "10.66.0.1/24",
		Port:    51820,
	}, nil
}

// RenderClientConfig 生成客户端可导入的 WireGuard 配置。
// allowedIPs 让手机能访问整个家庭内网，而不只是 NAS 本身。
func RenderClientConfig(k WGKeys, serverEndpoint, clientPriv, clientAddr, lanCIDR string) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", clientPriv)
	fmt.Fprintf(&b, "Address = %s\n", clientAddr)
	b.WriteString("DNS = 192.168.0.1\n\n")
	b.WriteString("[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", k.Public)
	fmt.Fprintf(&b, "Endpoint = %s\n", serverEndpoint)
	fmt.Fprintf(&b, "AllowedIPs = %s, %s\n", lanCIDR, k.Address)
	b.WriteString("PersistentKeepalive = 25\n")
	return b.String()
}
