package main

// util.go —— 面板里几个零碎的小工具。

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// randomDigits 生成 n 位纯数字串（配对码用）。
// 原来放在 hub/wireguard.go 里；5.0 清掉 WireGuard 后单独留在这里。
func randomDigits(n int) string {
	var b []byte
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return fmt.Sprintf("%0*d", n, 0)
		}
		b = append(b, byte('0'+v.Int64()))
	}
	return string(b)
}
