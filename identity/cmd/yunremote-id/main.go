// 命令行工具：查看/校验本机识别码，验证身份文件与机器绑定是否正常。
//
//	go run ./cmd/yunremote-id show
//	go run ./cmd/yunremote-id show --wait     给快捷方式用：输出后等回车再关窗
//	go run ./cmd/yunremote-id verify 123 456 789-0
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"yunremote/identity"
)

// waitFlag 从参数里摘掉 --wait，剩下去掉该标志的参数列表。
func waitFlag(args []string) ([]string, bool) {
	out := make([]string, 0, len(args))
	wait := false
	for _, a := range args {
		if a == "--wait" || a == "-wait" {
			wait = true
			continue
		}
		out = append(out, a)
	}
	return out, wait
}

// waitEnter 在独立控制台窗口里等一次回车，避免窗口一闪而过。
func waitEnter() {
	fmt.Print("\n按回车键关闭窗口……")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

// pauseOnExit 由 --wait 打开：出错退出时也留住窗口，否则用户看不到原因。
var pauseOnExit bool

func main() {
	setupConsole()
	args, wait := waitFlag(os.Args[1:])
	pauseOnExit = wait
	if len(args) < 1 {
		usage()
	}
	switch args[0] {
	case "show", "id":
		show(false)
	case "json":
		show(true)
	case "verify":
		if len(args) < 2 {
			fmt.Println("用法: yunremote-id verify <识别码>")
			os.Exit(2)
		}
		code := strings.Join(args[1:], " ")
		if identity.ValidCode(code) {
			fmt.Printf("✓ 识别码格式有效: %s\n", identity.FormatCode(code))
			if wait {
				waitEnter()
			}
			return
		}
		fmt.Printf("✗ 识别码无效（位数不对或校验位错误）: %s\n", code)
		if wait {
			waitEnter()
		}
		os.Exit(1)
	case "reset":
		reset()
	case "path":
		p, err := identity.DefaultPath()
		if err != nil {
			fail(err)
		}
		fmt.Println(p)
	default:
		usage()
	}
	if wait {
		waitEnter()
	}
}

func show(asJSON bool) {
	fp, err := identity.Collect()
	if err != nil {
		fail(err)
	}
	path, err := identity.DefaultPath()
	if err != nil {
		fail(err)
	}
	id, created, err := identity.LoadOrCreate(fp, path)
	if errors.Is(err, identity.ErrForeignMachine) {
		fail(fmt.Errorf("%v\n  当前文件: %s", err, path))
	}
	if err != nil {
		fail(err)
	}

	if asJSON {
		fmt.Printf("{\"code\":%q,\"public_key\":%q,\"fp_short\":%q,\"alias\":%q,\"path\":%q,\"created\":%v}\n",
			id.Code, id.PublicKey, id.FPShort, id.Alias, path, created)
		return
	}
	flag := "已存在"
	if created {
		flag = "本次新生成"
	}
	fmt.Println("雲远程 · 设备身份")
	fmt.Println("-----------------------------")
	fmt.Printf("识别码   %s\n", identity.FormatCode(id.Code))
	fmt.Printf("公钥     %s\n", id.PublicKey)
	fmt.Printf("指纹     %s（采集到 %s）\n", id.FPShort, strings.Join(fp.Parts(), "、"))
	fmt.Printf("存放     %s（%s）\n", path, flag)
	fmt.Printf("创建     %s\n", id.CreatedAt.Format("2006-01-02 15:04:05"))
	if id.Alias != "" {
		fmt.Printf("别名     %s\n", id.Alias)
	}
	fmt.Println()
	fmt.Println("换网卡或换 IP 不影响识别码；换主板/系统盘会变化。")
}

func reset() {
	fp, err := identity.Collect()
	if err != nil {
		fail(err)
	}
	path, err := identity.DefaultPath()
	if err != nil {
		fail(err)
	}
	id, backup, err := identity.Reset(fp, path)
	if err != nil {
		fail(err)
	}
	if backup != "" {
		fmt.Printf("旧文件已备份到 %s\n", backup)
	}
	fmt.Printf("新识别码 %s\n公钥 %s\n", identity.FormatCode(id.Code), id.PublicKey)
}

func usage() {
	fmt.Print(`用法:
  yunremote-id show      查看本机识别码（首次运行会生成）
  yunremote-id json      以 JSON 输出，便于其它程序接
  yunremote-id verify X  校验一个识别码的校验位
  yunremote-id reset     备份旧身份文件并重新生成（换硬件后用）
  yunremote-id path      打印身份文件位置

附加参数:
  --wait                 输出结束后等回车再退出（桌面快捷方式用）
`)
	if pauseOnExit {
		waitEnter()
	}
	os.Exit(2)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "错误:", err)
	if pauseOnExit {
		waitEnter()
	}
	os.Exit(1)
}
