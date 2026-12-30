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

	// 已经开着一个：把它的窗口叫出来就行，别起第二套服务（否则端口全冲突）
	if !singleInstance("Global\\YunRemote.Desktop" + portSuffix) {
		if !*background && !*noOpen {
			waitUI(url)
			_ = openWindow(url)
		}
		return
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Println("雲远程已在运行，正在打开窗口……")
		if !*background && !*noOpen {
			waitUI(url)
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

	// 开机自启项以配置为准：配置开着但注册表丢了（重装/清理工具删了），这里补回来
	if cfg, err := core.Load(); err == nil && cfg.AutoStart {
		if !autoStartRegistered() {
			if err := applyAutoStart(true); err == nil {
				app.logf("开机自启：注册表里没有这一项，已补上")
			}
		}
	}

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

// waitUI 等对面那个实例的界面服务能应答了再开窗口，最多等 3 秒。
// 不等的话，双击第二次会先看到一个「连不上」的白页。
func waitUI(url string) {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c := &http.Client{Timeout: 400 * time.Millisecond}
		if resp, err := c.Get(url + "api/state"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
}
