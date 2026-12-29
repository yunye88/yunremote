package main

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

var (
	// ErrNotFound 找不到记录（账号、设备、授权都共用）。
	ErrNotFound = errors.New("找不到记录")
	// ErrDeviceTaken 设备已被别的账号绑定。
	ErrDeviceTaken = errors.New("设备已被其他账号绑定")
	// ErrCodeInvalid 绑定码不存在、过期或已用。
	ErrCodeInvalid = errors.New("绑定码无效或已过期")
	// ErrDuplicate 唯一约束冲突（比如用户名已存在）。
	ErrDuplicate = errors.New("已存在同名记录")
)

// User 一个账号；口令哈希不出库，所以不放进结构体。
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

// Device 一台设备；Perms 只在"列举我能用的设备"时填，表示当前账号对它的权限。
type Device struct {
	ID         int64  `json:"id"`
	DeviceCode string `json:"device_code"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	Pubkey     string `json:"pubkey,omitempty"`
	OwnerID    int64  `json:"owner_id"`
	LastSeen   int64  `json:"last_seen"`
	LastIP     string `json:"last_ip,omitempty"`
	CreatedAt  int64  `json:"created_at,omitempty"`
	Perms      string `json:"perms,omitempty"`
}

// Grant 一条授权。
type Grant struct {
	ID        int64  `json:"id"`
	DeviceID  int64  `json:"device_id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Perms     string `json:"perms"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // 0=永久
}

// AuditEntry 一条审计。
type AuditEntry struct {
	ID       int64  `json:"id"`
	At       int64  `json:"at"`
	ActorID  int64  `json:"actor_id"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	IP       string `json:"ip"`
	Detail   string `json:"detail"`
}

// Store 账号库。SQLite 单文件，WAL 模式，备份就是拷文件。
type Store struct {
	db   *sql.DB
	path string
}

// OpenStore 打开（必要时新建）账号库并建表。
func OpenStore(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 单写入者，彻底避开 SQLITE_BUSY
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("建库失败: %w", err)
	}
	st := &Store{db: db, path: path}
	if err := st.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("升级库结构失败: %w", err)
	}
	return st, nil
}

// migrate 把老库补到当前结构（当前 v3）：
// v1 → v2 补 password_changed_at / last_ip / expires_at / client；
// v2 → v3 补恢复码两列 recovery_hash / recovery_set_at。
// 新库在 schema.sql 里已经带齐，ALTER 会被 hasColumn 跳过。
func (s *Store) migrate() error {
	cols := []struct{ table, col, ddl string }{
		{"users", "password_changed_at", "ALTER TABLE users ADD COLUMN password_changed_at INTEGER NOT NULL DEFAULT 0"},
		{"devices", "last_ip", "ALTER TABLE devices ADD COLUMN last_ip TEXT NOT NULL DEFAULT ''"},
		{"grants", "expires_at", "ALTER TABLE grants ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0"},
		{"sessions", "client", "ALTER TABLE sessions ADD COLUMN client TEXT NOT NULL DEFAULT ''"},
		{"users", "recovery_hash", "ALTER TABLE users ADD COLUMN recovery_hash TEXT NOT NULL DEFAULT ''"},
		{"users", "recovery_set_at", "ALTER TABLE users ADD COLUMN recovery_set_at INTEGER NOT NULL DEFAULT 0"},
	}
	for _, c := range cols {
		ok, err := s.hasColumn(c.table, c.col)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.db.Exec(c.ddl); err != nil {
			return fmt.Errorf("%s.%s: %w", c.table, c.col, err)
		}
	}
	_, err := s.db.Exec(`UPDATE schema_version SET version = 3 WHERE version < 3`)
	return err
}

func (s *Store) hasColumn(table, col string) (bool, error) {
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Close 关闭库。
func (s *Store) Close() error { return s.db.Close() }

func now() int64 { return time.Now().Unix() }

// ---------- 账号 ----------

// CountUsers 库里有多少账号（用于判断要不要引导创建管理员）。
func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser 新建账号；role 传 admin 或 user。
func (s *Store) CreateUser(username, hash, role string) (*User, error) {
	if role != "admin" && role != "user" {
		return nil, fmt.Errorf("非法角色 %q", role)
	}
	t := now()
	res, err := s.db.Exec(`INSERT INTO users(username, password_hash, role, status, created_at, updated_at)
		VALUES(?,?,?,'active',?,?)`, username, hash, role, t, t)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, Username: username, Role: role, Status: "active", CreatedAt: t}, nil
}

// UserByUsername 按用户名取账号与口令哈希。
func (s *Store) UserByUsername(username string) (*User, string, error) {
	var u User
	var hash string
	err := s.db.QueryRow(`SELECT id, username, password_hash, role, status, created_at
		FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &hash, &u.Role, &u.Status, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return &u, hash, err
}

// UserByID 按 id 取账号。
func (s *Store) UserByID(id int64) (*User, error) {
	var u User
	err := s.db.QueryRow(`SELECT id, username, role, status, created_at FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

// ListUsers 列出全部账号（管理页用）。
func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, username, role, status, created_at FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetRecoveryHash 写入账号的恢复码哈希（明文只在生成时回过一次，库里永远只有哈希）。
func (s *Store) SetRecoveryHash(userID int64, hash string) error {
	_, err := s.db.Exec(`UPDATE users SET recovery_hash = ?, recovery_set_at = ?, updated_at = ? WHERE id = ?`,
		hash, now(), now(), userID)
	return err
}

// RecoveryHash 取账号的恢复码哈希（顺便把账号一起带回来，省一次查询）。
func (s *Store) RecoveryHash(username string) (*User, string, error) {
	var u User
	var hash string
	err := s.db.QueryRow(`SELECT id, username, role, status, created_at, recovery_hash
		FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.CreatedAt, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return &u, hash, err
}

// HasRecovery 这个账号有没有配过恢复码。
func (s *Store) HasRecovery(userID int64) bool {
	var h string
	if err := s.db.QueryRow(`SELECT recovery_hash FROM users WHERE id = ?`, userID).Scan(&h); err != nil {
		return false
	}
	return strings.TrimSpace(h) != ""
}

// SetUserStatus 启用/停用账号。
func (s *Store) SetUserStatus(id int64, status string) error {
	if status != "active" && status != "disabled" {
		return fmt.Errorf("非法状态 %q", status)
	}
	res, err := s.db.Exec(`UPDATE users SET status = ?, updated_at = ? WHERE id = ?`, status, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 会话 ----------

// CreateSession 记一条会话，返回会话 id；令牌明文不进库。
func (s *Store) CreateSession(tokenHash string, userID, deviceID int64, ttl time.Duration) (int64, int64, error) {
	return s.CreateSessionFor(tokenHash, userID, deviceID, ttl, "")
}

// CreateSessionFor 带客户端标识的会话（界面里显示「哪台机器登录的」）。
func (s *Store) CreateSessionFor(tokenHash string, userID, deviceID int64, ttl time.Duration, client string) (int64, int64, error) {
	t := now()
	exp := t + int64(ttl.Seconds())
	var dev any
	if deviceID > 0 {
		dev = deviceID
	}
	res, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_id, device_id, created_at, expires_at, client)
		VALUES(?,?,?,?,?,?)`, tokenHash, userID, dev, t, exp, client)
	if err != nil {
		return 0, 0, err
	}
	id, _ := res.LastInsertId()
	return id, exp, nil
}

// SessionUser 用令牌哈希换账号；顺便把会话绑定的设备 id 带回来（0 表示没绑）。
func (s *Store) SessionUser(tokenHash string) (*User, int64, error) {
	var u User
	var dev sql.NullInt64
	err := s.db.QueryRow(`SELECT u.id, u.username, u.role, u.status, u.created_at, s.device_id
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.revoked_at IS NULL AND s.expires_at > ?`, tokenHash, now()).
		Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.CreatedAt, &dev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	if u.Status != "active" {
		return nil, 0, ErrNotFound
	}
	return &u, dev.Int64, nil
}

// RevokeSession 吊销会话（退出登录）。
func (s *Store) RevokeSession(tokenHash string) error {
	_, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL`, now(), tokenHash)
	return err
}

// PurgeExpired 清掉过期绑定码与久远会话，防止库无限变大。
func (s *Store) PurgeExpired() error {
	t := now()
	if _, err := s.db.Exec(`DELETE FROM bind_codes WHERE expires_at < ?`, t-86400); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, t-7*86400)
	return err
}

// ---------- 设备 ----------

// BindDevice 把设备登记到账号名下；已属于别人的设备拒绝抢占。
func (s *Store) BindDevice(ownerID int64, code, name, platform, pubkey string) (*Device, error) {
	t := now()
	var oldOwner int64
	err := s.db.QueryRow(`SELECT owner_id FROM devices WHERE device_code = ?`, code).Scan(&oldOwner)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// 新设备
	case err != nil:
		return nil, err
	case oldOwner != ownerID:
		return nil, ErrDeviceTaken
	}
	_, err = s.db.Exec(`INSERT INTO devices(device_code, name, platform, pubkey, owner_id, last_seen, created_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(device_code) DO UPDATE SET
			name = excluded.name, platform = excluded.platform, pubkey = excluded.pubkey,
			last_seen = excluded.last_seen`,
		code, name, platform, pubkey, ownerID, t, t)
	if err != nil {
		return nil, err
	}
	return s.DeviceByCode(code)
}

// DeviceByCode 按识别码取设备。
func (s *Store) DeviceByCode(code string) (*Device, error) {
	var d Device
	err := s.db.QueryRow(`SELECT id, device_code, name, platform, pubkey, owner_id, last_seen
		FROM devices WHERE device_code = ?`, code).
		Scan(&d.ID, &d.DeviceCode, &d.Name, &d.Platform, &d.Pubkey, &d.OwnerID, &d.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &d, err
}

// DeviceByID 按主键取设备。
func (s *Store) DeviceByID(id int64) (*Device, error) {
	var d Device
	err := s.db.QueryRow(`SELECT id, device_code, name, platform, pubkey, owner_id, last_seen
		FROM devices WHERE id = ?`, id).
		Scan(&d.ID, &d.DeviceCode, &d.Name, &d.Platform, &d.Pubkey, &d.OwnerID, &d.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &d, err
}

// ListDevicesForUser 我名下的 + 别人授权给我的，带权限。
// 过期授权（expires_at 非 0 且已过）自动排除。
func (s *Store) ListDevicesForUser(userID int64) ([]Device, error) {
	rows, err := s.db.Query(`
		SELECT id, device_code, name, platform, pubkey, owner_id, last_seen, perms FROM (
			SELECT d.id, d.device_code, d.name, d.platform, d.pubkey, d.owner_id, d.last_seen,
			       'view control file shell' AS perms
			FROM devices d WHERE d.owner_id = ?
			UNION ALL
			SELECT d.id, d.device_code, d.name, d.platform, d.pubkey, d.owner_id, d.last_seen, g.perms
			FROM devices d JOIN grants g ON g.device_id = d.id
			WHERE g.user_id = ? AND d.owner_id <> ?
			  AND (g.expires_at = 0 OR g.expires_at > ?)
		) ORDER BY last_seen DESC, name`, userID, userID, userID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.DeviceCode, &d.Name, &d.Platform, &d.Pubkey, &d.OwnerID, &d.LastSeen, &d.Perms); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TouchDevice 记录设备最近在线时间。
func (s *Store) TouchDevice(code string) error {
	_, err := s.db.Exec(`UPDATE devices SET last_seen = ? WHERE device_code = ?`, now(), code)
	return err
}

// DeleteDevice 删除设备，仅限所有者。
func (s *Store) DeleteDevice(id, ownerID int64) error {
	var res sql.Result
	var err error
	if ownerID > 0 {
		res, err = s.db.Exec(`DELETE FROM devices WHERE id = ? AND owner_id = ?`, id, ownerID)
	} else {
		// ownerID=0：管理员删任意设备（管理台用）
		res, err = s.db.Exec(`DELETE FROM devices WHERE id = ?`, id)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 绑定码 ----------

// NewBindCode 生成 6 位一次性绑定码，默认 5 分钟有效。
func (s *Store) NewBindCode(userID int64, ttl time.Duration) (string, int64, error) {
	t := now()
	exp := t + int64(ttl.Seconds())
	for i := 0; i < 12; i++ {
		code, err := randomDigits(6)
		if err != nil {
			return "", 0, err
		}
		_, err = s.db.Exec(`INSERT INTO bind_codes(code, kind, user_id, perms, created_at, expires_at)
			VALUES(?, 'claim', ?, '', ?, ?)`, code, userID, t, exp)
		if err == nil {
			return code, exp, nil
		}
		if !strings.Contains(err.Error(), "UNIQUE") {
			return "", 0, err
		}
	}
	return "", 0, errors.New("无法生成不重复的绑定码")
}

// ConsumeBindCode 原子地消费绑定码，返回它属于谁。
func (s *Store) ConsumeBindCode(code string) (int64, error) {
	t := now()
	res, err := s.db.Exec(`UPDATE bind_codes SET used_at = ?
		WHERE code = ? AND used_at IS NULL AND expires_at > ? AND kind = 'claim'`, t, code, t)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrCodeInvalid
	}
	var userID int64
	if err := s.db.QueryRow(`SELECT user_id FROM bind_codes WHERE code = ?`, code).Scan(&userID); err != nil {
		return 0, err
	}
	return userID, nil
}

func randomDigits(n int) (string, error) {
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		out[i] = byte('0' + v.Int64())
	}
	return string(out), nil
}

// ---------- 授权 ----------

// UpsertGrant 新增或更新一条授权。
func (s *Store) UpsertGrant(deviceID, userID int64, perms string) (*Grant, error) {
	t := now()
	_, err := s.db.Exec(`INSERT INTO grants(device_id, user_id, perms, created_at)
		VALUES(?,?,?,?)
		ON CONFLICT(device_id, user_id) DO UPDATE SET perms = excluded.perms`,
		deviceID, userID, perms, t)
	if err != nil {
		return nil, err
	}
	var g Grant
	err = s.db.QueryRow(`SELECT g.id, g.device_id, g.user_id, u.username, g.perms
		FROM grants g JOIN users u ON u.id = g.user_id
		WHERE g.device_id = ? AND g.user_id = ?`, deviceID, userID).
		Scan(&g.ID, &g.DeviceID, &g.UserID, &g.Username, &g.Perms)
	return &g, err
}

// ListGrants 某台设备的授权名单。
func (s *Store) ListGrants(deviceID int64) ([]Grant, error) {
	rows, err := s.db.Query(`SELECT g.id, g.device_id, g.user_id, u.username, g.perms, g.expires_at
		FROM grants g JOIN users u ON u.id = g.user_id
		WHERE g.device_id = ? ORDER BY g.id`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ID, &g.DeviceID, &g.UserID, &g.Username, &g.Perms, &g.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GrantByID 取一条授权（删之前确认归属用）。
func (s *Store) GrantByID(id int64) (*Grant, error) {
	var g Grant
	err := s.db.QueryRow(`SELECT g.id, g.device_id, g.user_id, '', g.perms FROM grants g WHERE g.id = ?`, id).
		Scan(&g.ID, &g.DeviceID, &g.UserID, &g.Username, &g.Perms)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

// DeleteGrant 撤销授权。
func (s *Store) DeleteGrant(id int64) error {
	res, err := s.db.Exec(`DELETE FROM grants WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 3.1 新增：改密 / 会话管理 / 连接授权 / 心跳 / 统计 ----------

// SetUserPassword 改口令：写新哈希与改动时间，并吊销除当前令牌外的所有会话。
// keepTokenHash 传当前会话的哈希（空表示全部吊销，比如管理员重置别人）。
func (s *Store) SetUserPassword(userID int64, hash, keepTokenHash string) error {
	t := now()
	res, err := s.db.Exec(`UPDATE users SET password_hash = ?, password_changed_at = ?, updated_at = ? WHERE id = ?`,
		hash, t, t, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if keepTokenHash == "" {
		_, err = s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, t, userID)
	} else {
		_, err = s.db.Exec(`UPDATE sessions SET revoked_at = ?
			WHERE user_id = ? AND revoked_at IS NULL AND token_hash <> ?`, t, userID, keepTokenHash)
	}
	return err
}

// Session 一条登录会话（不含令牌明文，只有哈希的前 8 位给人看）。
type Session struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	DeviceID  int64  `json:"device_id,omitempty"`
	Client    string `json:"client"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	Current   bool   `json:"current"`
}

// ListSessions 某账号的有效会话；currentHash 用来标出「当前这条」。
func (s *Store) ListSessions(userID int64, currentHash string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, user_id, COALESCE(device_id, 0), client, created_at, expires_at, token_hash
		FROM sessions WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?
		ORDER BY id DESC`, userID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var hash string
		if err := rows.Scan(&x.ID, &x.UserID, &x.DeviceID, &x.Client, &x.CreatedAt, &x.ExpiresAt, &hash); err != nil {
			return nil, err
		}
		x.Current = currentHash != "" && hash == currentHash
		out = append(out, x)
	}
	return out, rows.Err()
}

// RevokeSessionByID 吊销自己名下的某条会话。
func (s *Store) RevokeSessionByID(userID, id int64) error {
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, now(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Heartbeat 设备上报在线：更新 last_seen 与来源 IP。
func (s *Store) Heartbeat(code, ip string) error {
	res, err := s.db.Exec(`UPDATE devices SET last_seen = ?, last_ip = ? WHERE device_code = ?`, now(), ip, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Authz 判断账号对某台设备（按识别码）能做什么：返回权限集合与是否允许。
// 所有者拿全量；被授权的按 grants.perms；管理员视同全量。
func (s *Store) Authz(u *User, code string) (string, bool, error) {
	d, err := s.DeviceByCode(code)
	if err != nil {
		return "", false, err
	}
	if d.OwnerID == u.ID || u.Role == "admin" {
		return "view control file shell", true, nil
	}
	var perms string
	err = s.db.QueryRow(`SELECT perms FROM grants
		WHERE device_id = ? AND user_id = ? AND (expires_at = 0 OR expires_at > ?)`,
		d.ID, u.ID, now()).Scan(&perms)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return perms, true, nil
}

// UpsertGrantExp 带有效期的授权；expires 为 0 表示永久。
func (s *Store) UpsertGrantExp(deviceID, userID int64, perms string, expires int64) (*Grant, error) {
	t := now()
	_, err := s.db.Exec(`INSERT INTO grants(device_id, user_id, perms, created_at, expires_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(device_id, user_id) DO UPDATE SET perms = excluded.perms, expires_at = excluded.expires_at`,
		deviceID, userID, perms, t, expires)
	if err != nil {
		return nil, err
	}
	var g Grant
	err = s.db.QueryRow(`SELECT g.id, g.device_id, g.user_id, u.username, g.perms, g.expires_at
		FROM grants g JOIN users u ON u.id = g.user_id
		WHERE g.device_id = ? AND g.user_id = ?`, deviceID, userID).
		Scan(&g.ID, &g.DeviceID, &g.UserID, &g.Username, &g.Perms, &g.ExpiresAt)
	return &g, err
}

// Stats 运维看一眼的总量（管理员页用）。
func (s *Store) Stats() (map[string]int64, error) {
	out := map[string]int64{}
	pairs := []struct {
		key string
		sql string
	}{
		{"users", `SELECT COUNT(*) FROM users`},
		{"users_active", `SELECT COUNT(*) FROM users WHERE status='active'`},
		{"devices", `SELECT COUNT(*) FROM devices`},
		{"devices_online", `SELECT COUNT(*) FROM devices WHERE last_seen > ?`},
		{"grants", `SELECT COUNT(*) FROM grants WHERE expires_at = 0 OR expires_at > ?`},
		{"sessions", `SELECT COUNT(*) FROM sessions WHERE revoked_at IS NULL AND expires_at > ?`},
		{"audit", `SELECT COUNT(*) FROM audit_log`},
	}
	for _, p := range pairs {
		var n int64
		var err error
		if strings.Contains(p.sql, "?") {
			err = s.db.QueryRow(p.sql, now()-600).Scan(&n)
		} else {
			err = s.db.QueryRow(p.sql).Scan(&n)
		}
		if err != nil {
			return nil, err
		}
		out[p.key] = n
	}
	return out, nil
}

// ---------- 审计 ----------

// Audit 记一条审计。actorID 允许为 0（比如失败登录）。
func (s *Store) Audit(actorID int64, action, target, ip, detail string) {
	var actor any
	if actorID > 0 {
		actor = actorID
	}
	_, _ = s.db.Exec(`INSERT INTO audit_log(at, actor_id, action, target, ip, detail) VALUES(?,?,?,?,?,?)`,
		now(), actor, action, target, ip, detail)
}

// ListAudit 最近的审计记录。
func (s *Store) ListAudit(limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, at, COALESCE(actor_id, 0), action, target, ip, detail
		FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Action, &e.Target, &e.IP, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
