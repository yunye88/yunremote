package main

import (
	_ "embed"
	"net/http"
)

// 管理界面是单文件 HTML（内联 CSS/JS），编进二进制，
// 于是飞牛应用装好就能用浏览器打开 http://<节点>:8090/ 管数据，不用另起静态服务。
//
//go:embed console.html
var consoleHTML []byte

func (s *Server) console(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(consoleHTML)
}
