//go:build windows

package main

// 开机自启：写 HKCU 的 Run 键，登录后自动进托盘。
// 用 reg.exe 而不是引 syscall 包：这一条就三行命令，够用且不动依赖。

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	runVal = "YunRemote"
)

func autoStartArg() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// --background：起来就缩进托盘，不弹窗打扰
	return `"` + exe + `" --background`, nil
}

// applyAutoStart 把「开机自启」落到注册表，和配置保持一致。
func applyAutoStart(on bool) error {
	if !on {
		out, err := exec.Command("reg", "delete", runKey, "/v", runVal, "/f").CombinedOutput()
		if err != nil && !strings.Contains(strings.ToLower(string(out)), "unable to find") {
			// 本来就没有这一项时 reg 会报错，不必打扰用户
			if !strings.Contains(string(out), "找不到") {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
		}
		return nil
	}
	arg, err := autoStartArg()
	if err != nil {
		return err
	}
	out, err := exec.Command("reg", "add", runKey, "/v", runVal, "/t", "REG_SZ", "/d", arg, "/f").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func autoStartRegistered() bool {
	out, err := exec.Command("reg", "query", runKey, "/v", runVal).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), runVal)
}
