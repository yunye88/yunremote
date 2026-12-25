//go:build linux

package camera

import "syscall"

// 录像文件要让同组的服务（面板以 yunremote 用户跑）也读得到：
// 默认 umask 022 会让 ffmpeg 产出 644，之后按组共享还得再 chmod；
// 直接调成 007，新文件是 660、新目录是 770，一次到位。
func init() { syscall.Umask(0o007) }
