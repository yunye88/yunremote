//go:build linux

package terminal

// spawn_linux.go —— 用 /dev/ptmx 起一个真终端（飞牛 / Debian 上跑节点时用）。

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

const (
	ioctlUnlockPT = 0x40045431 // TIOCSPTLCK
	ioctlGetPTN   = 0x80045430 // TIOCGPTN
	ioctlSetWinsz = 0x5414     // TIOCSWINSZ
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func setWinsz(fd uintptr, cols, rows int) error {
	ws := winsize{Row: uint16(clampDim(rows, 5, 400)), Col: uint16(clampDim(cols, 20, 1000))}
	return ioctl(fd, ioctlSetWinsz, unsafe.Pointer(&ws))
}

func spawn(shell, cwd string, cols, rows int) (*Session, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("打不开 /dev/ptmx: %w", err)
	}
	var unlock int32
	if err := ioctl(master.Fd(), ioctlUnlockPT, unsafe.Pointer(&unlock)); err != nil {
		master.Close()
		return nil, fmt.Errorf("解锁伪终端失败: %w", err)
	}
	var n uint32
	if err := ioctl(master.Fd(), ioctlGetPTN, unsafe.Pointer(&n)); err != nil {
		master.Close()
		return nil, fmt.Errorf("取伪终端编号失败: %w", err)
	}
	slavePath := "/dev/pts/" + strconv.Itoa(int(n))
	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, fmt.Errorf("打不开 %s: %w", slavePath, err)
	}
	_ = setWinsz(master.Fd(), cols, rows)

	cmd := exec.Command(shell)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if cwd != "" {
		cmd.Dir = cwd
	}
	if err := cmd.Start(); err != nil {
		slave.Close()
		master.Close()
		return nil, fmt.Errorf("起 shell 失败（%s）: %w", shell, err)
	}
	_ = slave.Close()

	var (
		wonce sync.Once
		wcode int
		wmsg  string
	)
	waitOnce := func() {
		wonce.Do(func() {
			if err := cmd.Wait(); err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					wcode = ee.ExitCode()
				} else {
					wcode, wmsg = -1, err.Error()
				}
			}
		})
	}

	s := &Session{
		Name: normalizeName(shell),
		In:   master,
		Out:  master,
	}
	s.resize = func(c, r int) error { return setWinsz(master.Fd(), c, r) }
	s.wait = func() (int, string) {
		waitOnce()
		return wcode, wmsg
	}
	s.kill = func() {
		_ = cmd.Process.Kill()
		_ = master.Close()
		waitOnce()
	}
	return s, nil
}

func availableShells() []ShellInfo {
	var out []ShellInfo
	seen := map[string]bool{}
	for _, id := range []struct{ id, name string }{
		{"bash", "Bash"}, {"zsh", "Zsh"}, {"fish", "Fish"}, {"sh", "Sh"},
	} {
		p, err := exec.LookPath(id.id)
		if err != nil || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, ShellInfo{ID: id.id, Name: id.name, Path: p})
	}
	return out
}

func defaultShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	for _, sh := range availableShells() {
		return sh.Path
	}
	return "/bin/sh"
}
