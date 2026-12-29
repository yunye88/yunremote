-- 雲远程账号库（SQLite）
-- 一张表管一件事：账号、设备、绑定码、会话、授权、审计。
-- 所有时间字段都是 Unix 秒（INTEGER），不用文本时间，避免时区问题。

PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS schema_version (
  version INTEGER NOT NULL
);

-- 账号：口令只存 argon2id 哈希；role 只有 admin / user 两级
-- recovery_hash 是「恢复码」的哈希：注册时发一串给用户自己保存，忘记口令时凭它重置，
-- 因为它也是一件凭据，所以同样只存哈希、明文只在生成时回一次。
CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT    NOT NULL UNIQUE,
  password_hash TEXT    NOT NULL,
  role          TEXT    NOT NULL DEFAULT 'user'   CHECK (role   IN ('admin','user')),
  status        TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  password_changed_at INTEGER NOT NULL DEFAULT 0,
  recovery_hash TEXT    NOT NULL DEFAULT '',
  recovery_set_at INTEGER NOT NULL DEFAULT 0
);

-- 设备：device_code 是客户端 identity 模块算出的 10 位识别码，全局唯一
CREATE TABLE IF NOT EXISTS devices (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  device_code TEXT    NOT NULL UNIQUE,
  name        TEXT    NOT NULL DEFAULT '',
  platform    TEXT    NOT NULL DEFAULT '',
  pubkey      TEXT    NOT NULL DEFAULT '',   -- X25519 公钥（base64）
  fingerprint TEXT    NOT NULL DEFAULT '',   -- 设备指纹摘要（可选）
  owner_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  last_seen   INTEGER NOT NULL DEFAULT 0,
  last_ip     TEXT    NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_devices_owner ON devices(owner_id);

-- 绑定码：6 位数字，5 分钟有效，一次性。kind=claim 表示"把这台设备绑到我名下"
CREATE TABLE IF NOT EXISTS bind_codes (
  code       TEXT    PRIMARY KEY,
  kind       TEXT    NOT NULL DEFAULT 'claim' CHECK (kind IN ('claim','join')),
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_id  INTEGER          REFERENCES devices(id) ON DELETE CASCADE,
  perms      TEXT    NOT NULL DEFAULT 'view',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER
);
CREATE INDEX IF NOT EXISTS idx_bind_codes_expires ON bind_codes(expires_at);

-- 会话：只存令牌的 SHA-256，明文令牌只在客户端手里
CREATE TABLE IF NOT EXISTS sessions (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  token_hash TEXT    NOT NULL UNIQUE,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_id  INTEGER          REFERENCES devices(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  client     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

-- 授权：把某台设备的使用权给某个账号；perms 是 view/control/file/shell 的空格分隔子集
CREATE TABLE IF NOT EXISTS grants (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id  INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  user_id    INTEGER NOT NULL REFERENCES users(id)   ON DELETE CASCADE,
  perms      TEXT    NOT NULL DEFAULT 'view',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL DEFAULT 0,   -- 0=永久；非 0 表示到期时间（Unix 秒）
  UNIQUE(device_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_grants_user ON grants(user_id);

-- 审计：登录、绑定、授权、删除设备都记一条，谁在什么时候从哪个 IP 干的
CREATE TABLE IF NOT EXISTS audit_log (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  at       INTEGER NOT NULL,
  actor_id INTEGER,
  action   TEXT    NOT NULL,
  target   TEXT    NOT NULL DEFAULT '',
  ip       TEXT    NOT NULL DEFAULT '',
  detail   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log(at DESC);

INSERT INTO schema_version(version)
SELECT 3 WHERE NOT EXISTS (SELECT 1 FROM schema_version);

-- 老库升级：v1/v2 → v3 由 store.go 的 migrate() 做 ALTER，这里只保证新库直接是 v3
UPDATE schema_version SET version = 3 WHERE version < 3;

-- 节点设置：一个键一行。存节点角色（master/member）、主节点地址、是否允许自助注册等
CREATE TABLE IF NOT EXISTS settings (
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL DEFAULT 0
);
