//go:build windows

package terminal

// spawn_windows.go —— Windows 上起终端，两条路：
//
//	1. ConPTY（Win10 1809+）：真正的伪终端，回显、颜色、方向键、Ctrl+C、
//	   vim / top 这类全屏程序都正常。优先走它。
//	2. 管道模式：某些受限环境（沙箱、被策略禁掉 ConDrv 的机器）拿不到伪终端，
//	   CreatePseudoConsole 会返回 0x80070006。这时退回「管道 + cmd /Q /K」：
//	   能执行命令、能看到输出，但没有回显和光标控制，界面会标出来。
//
// 判据不是猜的：先真调一次 CreatePseudoConsole，失败就地降级，并把原因写进日志。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procCreatePseudoConsole = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole  = kernel32.NewProc("ClosePseudoConsole")
	procInitAttributeList   = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateAttribute     = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteAttributeList = kernel32.NewProc("DeleteProcThreadAttributeList")
	procCreateProcessW      = kernel32.NewProc("CreateProcessW")
	procGetExitCodeProcess  = kernel32.NewProc("GetExitCodeProcess")
	procTerminateProcess    = kernel32.NewProc("TerminateProcess")
)

// STARTUPINFOEXW = STARTUPINFOW + 一个属性表指针
type startupInfoEx struct {
	syscall.StartupInfo
	AttributeList uintptr
}

const (
	attribPseudoConsole = 0x00020016
	extendedStartupInfo = 0x00080000
	createUnicodeEnv    = 0x00000400
	createNoWindow      = 0x08000000
)

// 最近一次 ConPTY 的失败原因，给界面显示（只用于解释降级）。
var ptyFail string

// PtyIssue 上一次为什么没用上伪终端（空 = 用上了或没试过）。
func PtyIssue() string { return ptyFail }

func spawn(shell, cwd string, cols, rows int) (*Session, error) {
	s, err := spawnConPTY(shell, cwd, cols, rows)
	if err == nil {
		ptyFail = ""
		return s, nil
	}
	ptyFail = err.Error()
	s2, err2 := spawnPipe(shell, cwd, cols, rows)
	if err2 != nil {
		return nil, fmt.Errorf("伪终端与管道都起不来：%v / %v", err, err2)
	}
	s2.Mode = "pipe"
	s2.Note = "当前环境拿不到伪终端（" + ptyFail + "），已降级为管道终端：能执行命令、能看输出，但没有回显与全屏程序。"
	return s2, nil
}

func spawnConPTY(shell, cwd string, cols, rows int) (*Session, error) {
	cols = clampDim(cols, 20, 1000)
	rows = clampDim(rows, 5, 400)

	var inR, inW, outR, outW syscall.Handle
	// 管道句柄必须不可继承：CreatePseudoConsole 对可继承句柄会直接判 ERROR_INVALID_HANDLE
	if err := syscall.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("建输入管道失败: %w", err)
	}
	if err := syscall.CreatePipe(&outR, &outW, nil, 0); err != nil {
		syscall.CloseHandle(inR)
		syscall.CloseHandle(inW)
		return nil, fmt.Errorf("建输出管道失败: %w", err)
	}

	var hpc syscall.Handle
	size := uintptr(uint32(uint16(cols)) | uint32(uint16(rows))<<16)
	r1, _, e1 := procCreatePseudoConsole.Call(size, uintptr(inR), uintptr(outW), 0, uintptr(unsafe.Pointer(&hpc)))
	if hpc == 0 {
		for _, h := range []syscall.Handle{inR, inW, outR, outW} {
			syscall.CloseHandle(h)
		}
		return nil, fmt.Errorf("CreatePseudoConsole 失败，HRESULT 0x%08X（%v）", uint32(r1), e1)
	}
	syscall.CloseHandle(inR)
	syscall.CloseHandle(outW)

	var attrSize uintptr
	procInitAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&attrSize)))
	if attrSize == 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("拿不到属性表大小")
	}
	attrBuf := make([]byte, attrSize)
	attr := unsafe.Pointer(&attrBuf[0])
	if r, _, e := procInitAttributeList.Call(uintptr(attr), 1, 0, uintptr(unsafe.Pointer(&attrSize))); r == 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("初始化属性表失败: %v", e)
	}
	defer procDeleteAttributeList.Call(uintptr(attr))
	if r, _, e := procUpdateAttribute.Call(uintptr(attr), 0, attribPseudoConsole,
		uintptr(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc), 0, 0); r == 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("绑定伪终端失败: %v", e)
	}

	var si startupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.AttributeList = uintptr(attr)

	cmdline, _ := syscall.UTF16PtrFromString(`"` + shell + `"`)
	var cwdPtr *uint16
	if cwd != "" {
		cwdPtr, _ = syscall.UTF16PtrFromString(cwd)
	}
	var pi syscall.ProcessInformation
		r, _, e := procCreateProcessW.Call(
		0,
		uintptr(unsafe.Pointer(cmdline)),
		0, 0,
		1, // 继承句柄：conhost 这边要能拿到标准句柄（管道本身不可继承，伪终端走属性表）
		uintptr(extendedStartupInfo|createUnicodeEnv),
		0,
		uintptr(unsafe.Pointer(cwdPtr)),
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if r == 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("起 shell 失败（%s）: %v", shell, e)
	}
	_ = syscall.CloseHandle(pi.Thread)

	in := os.NewFile(uintptr(inW), "conin")
	out := os.NewFile(uintptr(outR), "conout")

	s := &Session{Name: normalizeName(shell), In: in, Out: out, Mode: "pty"}
	s.resize = func(c, r int) error {
		c = clampDim(c, 20, 1000)
		r = clampDim(r, 5, 400)
		sz := uintptr(uint32(uint16(c)) | uint32(uint16(r))<<16)
		hr, _, _ := procResizePseudoConsole.Call(uintptr(hpc), sz)
		if int32(hr) < 0 {
			return fmt.Errorf("改窗口大小失败")
		}
		return nil
	}
	s.wait = func() (int, string) {
		syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
		var code uint32
		procGetExitCodeProcess.Call(uintptr(pi.Process), uintptr(unsafe.Pointer(&code)))
		return int(code), ""
	}
	s.kill = func() {
		procTerminateProcess.Call(uintptr(pi.Process), 1)
		_ = in.Close()
		_ = out.Close()
		procClosePseudoConsole.Call(uintptr(hpc))
		syscall.CloseHandle(pi.Process)
	}
	return s, nil
}

// spawnPipe 管道模式：没有伪终端时的兜底，只做 cmd（PowerShell 在管道下不能交互）。
func spawnPipe(shell, cwd string, cols, rows int) (*Session, error) {
	name := strings.ToLower(filepath.Base(shell))
	if !strings.HasPrefix(name, "cmd") {
		return nil, fmt.Errorf("%s 需要伪终端才能交互", name)
	}
	// chcp 走 /K 参数：cmd 会先执行它再打第一行提示符。如果改成往 stdin 里写，
	// 那条提示符已经按 GBK 出去了，中文路径在界面上就是乱码。
	cmd := exec.Command(shell, "/Q", "/K", "chcp 65001>nul")
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// 兜底：万一 /K 里的 chcp 没生效（比如被组策略限制），这里再设一次
	_, _ = stdin.Write([]byte("chcp 65001 >nul\r\n"))

	var once sync.Once
	var code int
	var msg string
	waitOnce := func() {
		once.Do(func() {
			if err := cmd.Wait(); err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
				} else {
					code, msg = -1, err.Error()
				}
			}
		})
	}
	s := &Session{Name: normalizeName(shell), In: stdin, Out: stdout, Mode: "pipe"}
	s.resize = func(c, r int) error { return nil }
	s.wait = func() (int, string) { waitOnce(); return code, msg }
	s.kill = func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		waitOnce()
	}
	return s, nil
}

func availableShells() []ShellInfo {
	var out []ShellInfo
	seen := map[string]bool{}
	add := func(id, name, path string) {
		if path == "" {
			return
		}
		k := strings.ToLower(path)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, ShellInfo{ID: id, Name: name, Path: path})
	}
	if c := os.Getenv("COMSPEC"); c != "" {
		add("cmd", "命令提示符 cmd", c)
	}
	if p, err := exec.LookPath("cmd.exe"); err == nil {
		add("cmd", "命令提示符 cmd", p)
	}
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		add("powershell", "Windows PowerShell", p)
	}
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		add("pwsh", "PowerShell 7", p)
	}
	if len(out) == 0 {
		if p := `C:\Windows\System32\cmd.exe`; fileExists(p) {
			add("cmd", "命令提示符 cmd", p)
		}
	}
	return out
}

func defaultShell() string {
	if c := os.Getenv("COMSPEC"); c != "" && fileExists(c) {
		return c
	}
	for _, s := range availableShells() {
		return s.Path
	}
	return "cmd.exe"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
