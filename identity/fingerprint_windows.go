//go:build windows

package identity

import (
	"encoding/json"
	"os/exec"
	"strings"
)

// platformParts 用一条 PowerShell 取回三项硬件标识，避免多次起进程。
// 取不到时退回 wmic（老系统），仍失败则返回空值，由 Collect 判断是否够用。
func platformParts() (board, cpu, disk, machine string, err error) {
	const script = `$ErrorActionPreference='SilentlyContinue'
$o=@{}
try{$o.board=(Get-CimInstance Win32_ComputerSystemProduct).UUID}catch{}
try{$o.cpu=(Get-CimInstance Win32_Processor | Select-Object -First 1).ProcessorId}catch{}
try{$o.disk=(Get-CimInstance Win32_DiskDrive | Where-Object {$_.Index -eq 0} | Select-Object -First 1).SerialNumber}catch{}
try{$o.machine=(Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Cryptography').MachineGuid}catch{}
$o|ConvertTo-Json -Compress`

	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err == nil {
		var v struct {
			Board   string `json:"board"`
			CPU     string `json:"cpu"`
			Disk    string `json:"disk"`
			Machine string `json:"machine"`
		}
		if json.Unmarshal(out, &v) == nil {
			board, cpu, disk, machine = v.Board, v.CPU, v.Disk, v.Machine
		}
	}
	if board == "" && cpu == "" && disk == "" {
		if b, e := wmic("csproduct", "get", "uuid"); e == nil {
			board = b
		}
		if c, e := wmic("cpu", "get", "ProcessorId"); e == nil {
			cpu = c
		}
		if d, e := wmic("diskdrive", "get", "SerialNumber"); e == nil {
			disk = d
		}
	}
	return board, cpu, disk, machine, nil
}

func wmic(args ...string) (string, error) {
	out, err := exec.Command("wmic", append(args, "/value")...).Output()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if i := strings.Index(line, "="); i > 0 {
			if v := strings.TrimSpace(line[i+1:]); v != "" {
				return v, nil
			}
		}
	}
	return "", nil
}
