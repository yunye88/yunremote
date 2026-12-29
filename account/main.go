// 雲远程账号服务（yunremote-account）
//
// 单文件 SQLite，装在哪都行：推荐跑在飞牛 NAS 上，桌面端/手机端通过
// http://<nas>:8090 登录、绑设备、拿授权。它不参与远控数据转发。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const version = "3.1.2"

func main() {
	listen := flag.String("listen", ":8090", "监听地址，默认 :8090（局域网可达）")
	tlsListen := flag.String("tls-listen", "", "额外的 HTTPS 监听地址（如 :8443），配合 -tls-cert/-tls-key 给外网反代用")
	tlsCert := flag.String("tls-cert", "", "HTTPS 证书（PEM，可含中间证书）")
	tlsKey := flag.String("tls-key", "", "HTTPS 私钥（PEM）")
	dbPath := flag.String("db", "account.db", "账号库路径（SQLite 单文件）")
	bootstrap := flag.String("bootstrap-admin", "", "首次启动时创建管理员：用户名:口令（库非空时忽略）")
	flag.Parse()

	if !strings.Contains(*listen, ":") {
		log.Fatalf("监听地址格式不对：%q", *listen)
	}
	if dir := filepath.Dir(*dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("创建数据目录失败: %v", err)
		}
	}

	st, err := OpenStore(*dbPath)
	if err != nil {
		log.Fatalf("打开账号库失败: %v", err)
	}
	defer st.Close()

	if err := seedAdmin(st, *bootstrap); err != nil {
		log.Printf("引导管理员失败: %v", err)
	}
	_ = st.PurgeExpired()

	srv := NewServer(st, version)
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 外网那一路：同进程再开一个 HTTPS 监听（证书走飞牛面板签的那张）
	tlsSrv, err := startTLS(*tlsListen, *tlsCert, *tlsKey, srv.Handler(), version)
	if err != nil {
		log.Printf("HTTPS 监听没起来（局域网照常）：%v", err)
		tlsSrv = nil
	}

	// 每小时清一次过期绑定码与久远会话，库不会越长越胖。
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = st.PurgeExpired()
			}
		}
	}()

	go func() {
		log.Printf("雲远程账号服务 %s 已启动：监听 %s，账号库 %s", version, *listen, *dbPath)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("服务启动失败: %v", err)
		}
	}()

	<-ctx.Done()
	log.Print("正在停止账号服务…")
	_ = tlsSrv.Close()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		log.Printf("停止时出错: %v", err)
	}
	log.Print("账号服务已停止")
}

// startTLS 在同进程里再开一个 HTTPS 监听（同一个库、同一套接口），
// 给外网反代/端口映射用；证书不存在或端口被占只记日志，不影响局域网那条。
func startTLS(addr, cert, key string, h http.Handler, version string) (*http.Server, error) {
	if addr == "" {
		return nil, nil
	}
	if cert == "" || key == "" {
		return nil, errors.New("配了 -tls-listen 就要一起给 -tls-cert 与 -tls-key")
	}
	if _, err := os.Stat(cert); err != nil {
		return nil, fmt.Errorf("证书读不到：%w", err)
	}
	if _, err := os.Stat(key); err != nil {
		return nil, fmt.Errorf("私钥读不到：%w", err)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		log.Printf("雲远程账号服务 %s 的 HTTPS 监听已开：%s", version, addr)
		if err := srv.ListenAndServeTLS(cert, key); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTPS 监听退出: %v", err)
		}
	}()
	return srv, nil
}

// seedAdmin 库里没有账号时，用 -bootstrap-admin 建第一个管理员。
// 这样飞牛应用首次启动就能拿到一个随机口令的管理员，不用手搓 SQL。
func seedAdmin(st *Store, spec string) error {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		if n, err := st.CountUsers(); err == nil && n == 0 {
			log.Print("账号库为空：请在应用里执行「重置管理员」，或带 -bootstrap-admin 用户名:口令 启动")
		}
		return nil
	}
	i := strings.IndexByte(spec, ':')
	if i <= 0 || i == len(spec)-1 {
		return errors.New("格式应为 用户名:口令")
	}
	name := strings.ToLower(strings.TrimSpace(spec[:i]))
	pw := spec[i+1:]
	if !validUsername(name) {
		return errors.New("用户名不合规（3~32 位字母数字下划线点短横）")
	}
	if n, err := st.CountUsers(); err != nil {
		return err
	} else if n > 0 {
		return nil // 已有账号，忽略
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	u, err := st.CreateUser(name, hash, "admin")
	if err != nil {
		return err
	}
	st.Audit(u.ID, "bootstrap_admin", name, "本地", "")
	log.Printf("已创建管理员账号：%s", name)
	return nil
}
