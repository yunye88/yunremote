package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 管理台要用的几个库操作：设置项、全量设备/会话、重置口令、热备份。
// 都放在这里，store.go 只管账号本身的读写。

// GetSetting 读一个设置项，没配过返回空串。
func (s *Store) GetSetting(k string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT v FROM settings WHERE k = ?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting 写一个设置项（存在即覆盖）。
func (s *Store) SetSetting(k, v string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings(k, v, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(k) DO UPDATE SET v = excluded.v, updated_at = excluded.updated_at`,
		k, v, now())
	return err
}

// OwnerName 设备列表要显示"这台设备归谁"，Device 结构体里加一列。
type ownedDevice struct {
	Device
	OwnerName string `json:"owner_name"`
}

// ListAllDevices 管理台看全量设备（不分归属）。
func (s *Store) ListAllDevices() ([]ownedDevice, error) {
	rows, err := s.db.Query(
		`SELECT d.id, d.device_code, d.name, d.platform, d.pubkey, d.owner_id,
		        d.last_seen, d.last_ip, d.created_at, COALESCE(u.username, '')
		   FROM devices d LEFT JOIN users u ON u.id = d.owner_id
		  ORDER BY d.last_seen DESC, d.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ownedDevice{}
	for rows.Next() {
		var d ownedDevice
		var created int64
		if err := rows.Scan(&d.ID, &d.DeviceCode, &d.Name, &d.Platform, &d.Pubkey,
			&d.OwnerID, &d.LastSeen, &d.LastIP, &created, &d.OwnerName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// adminSession 管理台看全量会话（谁、哪台机器、什么时候登的）。
type adminSession struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	DeviceID  int64  `json:"device_id"`
	Client    string `json:"client"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	RevokedAt int64  `json:"revoked_at"`
	IP        string `json:"ip"`
}

// ListAllSessions 全量会话，按登录时间倒序。
func (s *Store) ListAllSessions(limit int) ([]adminSession, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(
		`SELECT se.id, se.user_id, COALESCE(u.username, ''), COALESCE(se.device_id, 0),
		        se.client, se.created_at, se.expires_at, COALESCE(se.revoked_at, 0),
		        COALESCE(d.last_ip, '')
		   FROM sessions se
		   LEFT JOIN users u   ON u.id = se.user_id
		   LEFT JOIN devices d ON d.id = se.device_id
		  ORDER BY se.created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []adminSession{}
	for rows.Next() {
		var x adminSession
		if err := rows.Scan(&x.ID, &x.UserID, &x.Username, &x.DeviceID, &x.Client,
			&x.CreatedAt, &x.ExpiresAt, &x.RevokedAt, &x.IP); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RevokeSessionByIDActor 管理员踢任意一条会话。
func (s *Store) RevokeSessionByIDActor(id int64) error {
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeAllSessionsOf 管理员把某个账号的所有会话一脚踢掉（改口令时用）。
func (s *Store) RevokeAllSessionsOf(userID int64) error {
	_, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now(), userID)
	return err
}

// SetUserRole 改角色（admin/user）。
func (s *Store) SetUserRole(id int64, role string) error {
	if role != "admin" && role != "user" {
		return errors.New("角色只能是 admin 或 user")
	}
	res, err := s.db.Exec(`UPDATE users SET role = ?, updated_at = ? WHERE id = ?`, role, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ResetUserPassword 管理员改别人的口令：只换哈希 + 记时间，不动会话（要不要踢单独调）。
func (s *Store) ResetUserPassword(id int64, hash string) error {
	res, err := s.db.Exec(
		`UPDATE users SET password_hash = ?, password_changed_at = ?, updated_at = ? WHERE id = ?`,
		hash, now(), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountAudit 审计条数，管理台概览里显示。
func (s *Store) CountAudit() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n)
	return n, err
}

// TrimAudit 只留最近 keep 条审计，老的删掉。
func (s *Store) TrimAudit(keep int) (int64, error) {
	if keep < 100 {
		keep = 100
	}
	res, err := s.db.Exec(
		`DELETE FROM audit_log WHERE id NOT IN (SELECT id FROM audit_log ORDER BY at DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// BackupTo 用 VACUUM INTO 做一致性快照：不锁读、不用拷 WAL，落一个独立 .db 文件。
// 注意 VACUUM 的目标路径不能走占位符（SQLite 语法限制），所以自己转义单引号。
func (s *Store) BackupTo(dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	_ = os.Remove(dst) // VACUUM INTO 要求目标不存在
	quoted := strings.ReplaceAll(dst, "'", "''")
	_, err := s.db.Exec(`VACUUM INTO '` + quoted + `'`)
	return err
}

// Backups 列出备份目录里已有的快照，新的在前。
type BackupFile struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime"`
}

// ListBackups 列出备份目录里的 .db 快照。
func ListBackups(dir string) ([]BackupFile, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupFile{}, nil
		}
		return nil, err
	}
	out := []BackupFile{}
	for _, e := range ents {
		if e.IsDir() || filepath.Ext(e.Name()) != ".db" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupFile{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	return out, nil
}

// DBFilePath 账号库文件路径（概览里显示，备份时也用它的目录）。
func (s *Store) DBFilePath() string { return s.path }

// DBSize 账号库主文件大小（不含 WAL）。
func (s *Store) DBSize() int64 {
	if s.path == "" {
		return 0
	}
	if fi, err := os.Stat(s.path); err == nil {
		return fi.Size()
	}
	return 0
}

// Uptime 让概览显示"这个节点开了多久"。
func (s *Store) Uptime(started time.Time) int64 { return int64(time.Since(started).Seconds()) }
