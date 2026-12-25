//go:build linux

package identity

import (
	"os"
	"path/filepath"
	"strings"
)

// platformParts 在 Linux 上读 sysfs/dmi，不依赖外部命令。
// 虚拟机（如 ESXi 上的飞牛）通常能拿到 product_uuid，board_serial 可能为空。
func platformParts() (board, cpu, disk, machine string, err error) {
	board = firstNonEmpty(
		readTrim("/sys/class/dmi/id/product_uuid"),
		readTrim("/sys/class/dmi/id/product_name"),
	)
	cpu = firstNonEmpty(
		readTrim("/sys/class/dmi/id/board_serial"),
		readTrim("/sys/class/dmi/id/product_serial"),
	)
	// machine-id 在 Debian/飞牛上极稳定，且不随网卡变化——NAS 这类虚拟机主要靠它
	machine = firstNonEmpty(
		readTrim("/etc/machine-id"),
		readTrim("/var/lib/dbus/machine-id"),
	)
	disk = rootDiskSerial()
	return board, cpu, disk, machine, nil
}

func readTrim(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// rootDiskSerial 找到挂载 "/" 的块设备，再取其序列号。
func rootDiskSerial() string {
	mi, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	dev := ""
	for _, line := range strings.Split(string(mi), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[4] != "/" {
			continue
		}
		dev = fields[2] // 主:次
		break
	}
	if dev == "" {
		return ""
	}
	// 顺着 /sys/dev/block/<maj:min> 找到真实块设备名
	link, err := filepath.EvalSymlinks("/sys/dev/block/" + dev)
	if err != nil {
		return ""
	}
	name := filepath.Base(link)
	// 分区则回退到父设备
	if serial := readTrim(filepath.Join("/sys/class/block", name, "device", "serial")); serial != "" {
		return serial
	}
	parent := filepath.Base(filepath.Dir(link))
	return readTrim(filepath.Join("/sys/class/block", parent, "device", "serial"))
}
