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

const version = "5.2.0"

func main() {
	listen := flag.String("listen", ":8090", "监听地址，默认 :8090（局域网可达）")
	tlsListen := flag.String("tls-listen", "", "额外的 HTTPS 监听地址（如 :8443），配合 -tls-cert/-tls-key 给外网反代用")
	tlsCert := flag.String("tls-cert", "", "HTTPS 证书（PEM，可含中间证书）")
	tlsKey := flag.String("tls-key", "", "HTTPS 私钥（PEM）")
	dbPath := flag.String("db", "account.db", "账号库路径（SQLite 单文件）")
	bootstrap := flag.String("bootstrap-admin", "", "首次启动时创建管理员：用户名:口令（库非空时忽略）")
	mode := flag.String("mode", "", "节点角色：master=自己存账号库（默认）；member=只转给主节点，本地只留基础设置")
	master := flag.String("master", "", "member 节点的主节点地址，如 https://nas00.cn:8443")
	resetAdmin := flag.String("reset-admin", "", "强制重置某个账号的口令：用户名:新口令（忘记管理员口令时用）")
	lanCIDR := flag.String("lan-cidr", "192.168.0.0/24", "组网宣告的局域网段（5.0 核心模块，主节点用）")
	flag.Parse()

	nodeMode := strings.ToLower(strings.TrimSpace(*mode))
	if nodeMode != "" && nodeMode != "master" && nodeMode != "member" {
		log.Fatalf("节点角色只能是 master 或 member：%q", *mode)
	}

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

	// 先定节点角色：master 才在本机建管理员；member 的用户数据在主节点，本地不建账号。
	if nodeMode == "" {
		if v, _ := st.GetSetting("node_mode"); v == "member" || v == "master" {
			nodeMode = v
		} else {
			nodeMode = "master"
		}
	}
	_ = st.SetSetting("node_mode", nodeMode)

	if nodeMode == "master" {
		if err := seedAdmin(st, *bootstrap); err != nil {
			log.Printf("引导管理员失败: %v", err)
		}
	}
	if err := forceReset(st, *resetAdmin, nodeMode); err != nil {
		log.Fatalf("重置口令失败: %v", err)
	}
	_ = st.PurgeExpired()

	masterURL := strings.TrimRight(strings.TrimSpace(*master), "/")
	if masterURL == "" {
		masterURL, _ = st.GetSetting("master_url")
		masterURL = strings.TrimRight(masterURL, "/")
	}
	if nodeMode == "member" && masterURL == "" {
		log.Printf("成员节点还没配主节点地址：管理界面里填，或加 -master https://<域名>:8443")
	}

	srv := NewServer(st, version)
	srv.mode = nodeMode
	srv.masterURL = masterURL
	srv.listen = *listen
	srv.tlsAddr = *tlsListen
	// 5.0：组网凭据的权威副本与账号库放在同一数据目录
	srv.net = NewNet(filepath.Dir(*dbPath), *lanCIDR)
	if nodeMode == "member" {
		log.Printf("节点角色：member（账号数据不在本机，全部转给 %s）", masterURL)
	} else {
		log.Printf("节点角色：master（账号库在本机 %s）", *dbPath)
	}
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

// forceReset 忘了管理员口令时的逃生门：直接在库里换哈希，不要求原口令。
// member 节点本地没有账号表内容，什么都不做（账号在主节点上重置）。
func forceReset(st *Store, spec, mode string) error {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil
	}
	i := strings.IndexByte(spec, ':')
	if i <= 0 || i == len(spec)-1 {
		return errors.New("格式应为 用户名:新口令")
	}
	name := strings.ToLower(strings.TrimSpace(spec[:i]))
	pw := spec[i+1:]
	u, _, err := st.UserByUsername(name)
	if err != nil {
		if mode == "member" {
			log.Print("成员节点本地没有这个账号，口令请到主节点上重置")
			return nil
		}
		return fmt.Errorf("找不到账号 %s：%w", name, err)
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	if err := st.ResetUserPassword(u.ID, hash); err != nil {
		return err
	}
	_ = st.RevokeAllSessionsOf(u.ID)
	st.Audit(0, "cli_reset_password", name, "本机", "")
	log.Printf("已重置账号 %s 的口令（该账号的登录会话全部失效）", name)
	writeRecoveryNote(st, u.ID, name)
	return nil
}

// writeRecoveryNote 给账号发一串新恢复码，并把它写到库同级的 account-recovery.txt。
func writeRecoveryNote(st *Store, userID int64, name string) {
	code, err := NewRecoveryCode()
	if err != nil {
		return
	}
	hash, err := HashPassword(normalizeRecovery(code))
	if err != nil {
		return
	}
	if err := st.SetRecoveryHash(userID, hash); err != nil {
		return
	}
	dir := filepath.Dir(st.DBFilePath())
	p := filepath.Join(dir, "account-recovery.txt")
	_ = os.WriteFile(p, []byte(name+":"+code+"\n"), 0o600)
	log.Printf("账号 %s 的新恢复码：%s（也写在 %s）", name, code, p)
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
	writeRecoveryNote(st, u.ID, name)
	return nil
}
