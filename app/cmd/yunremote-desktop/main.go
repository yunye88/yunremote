// yunremote-desktop：Windows 桌面端。一个 exe，双角色：
//   - 待命（被控）：别人可以连进这台机器所在的内网
//   - 主控：内网代理、端口转发、远控入口
//
// 界面是本机的一个 HTTP 服务（内嵌毛玻璃页面），用应用窗口打开，关掉窗口进程仍在后台跑。
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"yunremote/app/internal/core"
)

var portSuffix = ":8899"

func main() {
	setConsole()
	port := flag.Int("port", 8899, "本地界面端口")
	background := flag.Bool("background", false, "后台运行，不打开窗口")
	noOpen := flag.Bool("no-open", false, "启动时不自动打开窗口")
	flag.Parse()

	portSuffix = fmt.Sprintf(":%d", *port)

	// 打开「允许手机访问」时监听所有网卡，否则只给本机用（更安全）
	host := "127.0.0.1"
	if pre, err := core.Load(); err == nil && pre.LanOn {
		host = "0.0.0.0"
	}
	addr := host + portSuffix
	url := "http://127.0.0.1" + portSuffix + "/"

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// 已经有一个实例在跑：只把窗口叫出来，不重复起服务
		fmt.Println("雲远程已在运行，正在打开窗口……")
		if !*background {
			_ = openWindow(url)
		}
		return
	}
	_ = ln.Close() // 只是探测端口是否被占；真正监听由下面用 Listen 再拿一次

	ln, err = net.Listen("tcp", addr)
	if err != nil {
		fmt.Println("界面端口被占用：", err)
		return
	}

	app := NewApp()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app.Start(ctx)

	srv := &http.Server{Handler: app.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Println("界面服务启动失败：", err)
		}
	}()
	app.logf("雲远程已启动（v%s），界面 %s", core.Version, url)

	if !*background && !*noOpen {
		go func() {
			time.Sleep(600 * time.Millisecond)
			if err := openWindow(url); err != nil {
				app.logf("没能打开应用窗口：%v（可手动访问 %s）", err, url)
			}
		}()
	}

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	app.logf("已退出")
}
