// Package ui 把界面打包进二进制：桌面端只需要一个 exe，不依赖外部文件。
package ui

import (
	"embed"
	"io/fs"
)

//go:embed web
var raw embed.FS

// FS 是网站根目录（web 目录下的内容）。
var FS, _ = fs.Sub(raw, "web")
