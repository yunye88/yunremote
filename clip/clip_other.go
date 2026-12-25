//go:build !windows

package clip

import "fmt"

// 飞牛那边是纯后台节点，没有人坐那儿复制粘贴，剪贴板互传只在 Windows 上有意义。
func getText() (string, error) {
	return "", fmt.Errorf("这台机器没有剪贴板（仅 Windows 支持）")
}

func setText(string) error {
	return fmt.Errorf("这台机器没有剪贴板（仅 Windows 支持）")
}
