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
	Perms      string `json:"perms,omitempty"`
}

// Grant 一条授权。
type Grant struct {
	ID       int64  `json:"id"`
	DeviceID int64  `json:"device_id"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Perms    string `json:"perms"`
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
	db *sql.DB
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
	return &Store{db: db}, nil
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
	t := now()
	exp := t + int64(ttl.Seconds())
	var dev any
	if deviceID > 0 {
		dev = deviceID
	}
	res, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_id, device_id, created_at, expires_at)
		VALUES(?,?,?,?,?)`, tokenHash, userID, dev, t, exp)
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
		) ORDER BY last_seen DESC, name`, userID, userID, userID)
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
	res, err := s.db.Exec(`DELETE FROM devices WHERE id = ? AND owner_id = ?`, id, ownerID)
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
	rows, err := s.db.Query(`SELECT g.id, g.device_id, g.user_id, u.username, g.perms
		FROM grants g JOIN users u ON u.id = g.user_id
		WHERE g.device_id = ? ORDER BY g.id`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ID, &g.DeviceID, &g.UserID, &g.Username, &g.Perms); err != nil {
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
