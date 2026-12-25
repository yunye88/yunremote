// Package identity 负责「设备身份」：采集机器码、派生识别码、加密落盘、托管设备密钥。
//
// 设计约束（来自产品定义）：
//  1. 硬件原始信息永不出本机，只有派生出的识别码与公钥可以外发；
//  2. 识别码必须稳定：换网卡/换 IP 不变，换主板或重装系统才变；
//  3. 身份文件与机器绑定：把文件拷到另一台机器上解不开。
package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
)

// ErrInsufficientHardware 表示采集到的可用硬件项太少，不足以生成稳定的识别码。
var ErrInsufficientHardware = errors.New("可用硬件信息不足，无法生成稳定识别码")

// Fingerprint 是一台机器的硬件指纹。原始值只在本进程内使用，不落盘、不外发。
type Fingerprint struct {
	Board   string `json:"-"` // 主板或整机 UUID
	CPU     string `json:"-"` // CPU 序列号 / ProcessorId
	Disk    string `json:"-"` // 系统盘序列号
	Machine string `json:"-"` // 系统安装标识（Windows MachineGuid / Linux machine-id）
	MAC     string `json:"-"` // 首个物理网卡 MAC

	// Hash 是四段规范化值拼接后的 SHA-256，作为后续一切派生的唯一输入。
	Hash string `json:"hash"`
}

// Collect 采集本机硬件指纹。
func Collect() (Fingerprint, error) {
	board, cpu, disk, machine, err := platformParts()
	if err != nil && board == "" && cpu == "" && disk == "" && machine == "" {
		return Fingerprint{}, err
	}
	f := Fingerprint{
		Board:   norm(board),
		CPU:     norm(cpu),
		Disk:    norm(disk),
		Machine: norm(machine),
		MAC:     norm(primaryMAC()),
	}
	present := 0
	for _, v := range []string{f.Board, f.CPU, f.Disk, f.Machine, f.MAC} {
		if v != "" {
			present++
		}
	}
	if present < 2 {
		return Fingerprint{}, ErrInsufficientHardware
	}
	f.Hash = f.compute()
	return f, nil
}

func (f Fingerprint) compute() string {
	material := strings.Join([]string{
		"yunremote-fp-v1",
		f.Board,
		f.CPU,
		f.Disk,
		f.Machine,
		f.MAC,
	}, "|")
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])
}

// ShortHash 返回指纹哈希前 12 位，用于日志与诊断，不可逆推原始硬件信息。
func (f Fingerprint) ShortHash() string {
	if len(f.Hash) < 12 {
		return f.Hash
	}
	return f.Hash[:12]
}

// Parts 返回采集到的非空硬件项名称，用于提示「换硬件会影响识别码」。
func (f Fingerprint) Parts() []string {
	var out []string
	if f.Board != "" {
		out = append(out, "主板")
	}
	if f.CPU != "" {
		out = append(out, "CPU")
	}
	if f.Disk != "" {
		out = append(out, "系统盘")
	}
	if f.Machine != "" {
		out = append(out, "系统标识")
	}
	if f.MAC != "" {
		out = append(out, "网卡")
	}
	return out
}

func norm(s string) string {
	s = strings.TrimSpace(strings.ToUpper(s))
	// 虚拟机的占位值不算有效硬件标识
	switch s {
	case "", "0", "NONE", "N/A", "NULL", "TO BE FILLED BY O.E.M.", "DEFAULT STRING",
		"00000000-0000-0000-0000-000000000000", "03000200-0400-0500-0006-000700080009":
		return ""
	}
	return s
}

// primaryMAC 取第一个「有 MAC、非回环、非虚拟」的网卡。
func primaryMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagLoopback != 0 || len(ifi.HardwareAddr) != 6 {
			continue
		}
		name := strings.ToLower(ifi.Name)
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "virbr") ||
			strings.HasPrefix(name, "vmnet") || strings.HasPrefix(name, "vboxnet") ||
			strings.HasPrefix(name, "zt") || strings.HasPrefix(name, "wg") ||
			strings.HasPrefix(name, "tailscale") {
			continue
		}
		mac := strings.ToUpper(ifi.HardwareAddr.String())
		// 全零或组播位不正常，跳过
		if mac == "" || strings.HasPrefix(mac, "00:00:00") || mac == "FF:FF:FF:FF:FF:FF" {
			continue
		}
		return mac
	}
	return ""
}

func fw(s string) string { return fmt.Sprintf("%q", s) }
