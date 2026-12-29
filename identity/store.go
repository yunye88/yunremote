package identity

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// 文件格式：magic(5) | nonce(12) | ciphertext
const fileMagic = "YRID1"

// 加密密钥与机器绑定，所以文件拷到别的机器上解不开。
const fileKeyPrefix = "yunremote-file-v1|"

var (
	// ErrForeignMachine 表示身份文件与本机指纹不匹配。
	ErrForeignMachine = errors.New("身份文件与本机指纹不匹配：可能换了主板/系统盘、重装过系统，或文件来自另一台机器")
	// ErrCorrupted 表示文件被截断或改动。
	ErrCorrupted = errors.New("身份文件已损坏或被篡改")
)

// Identity 是落盘的设备身份。私钥只存在于加密文件解密后的内存里。
type Identity struct {
	Schema    int       `json:"schema"`
	Code      string    `json:"code"`
	FPShort   string    `json:"fp_short"`
	PublicKey string    `json:"public_key"`
	Private   string    `json:"private_key"`
	Alias     string    `json:"alias,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// PublicKeyBytes 解码出 X25519 公钥。
func (i *Identity) PublicKeyBytes() ([]byte, error) {
	return base64.StdEncoding.DecodeString(i.PublicKey)
}

// PrivateKey 解出 X25519 私钥对象，用于后续建立加密通道。
func (i *Identity) PrivateKey() (*ecdh.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(i.Private)
	if err != nil {
		return nil, err
	}
	return ecdh.X25519().NewPrivateKey(raw)
}

// DefaultPath 返回身份文件位置：Windows 在 %LOCALAPPDATA%\YunRemote，Linux 在 $XDG_CONFIG_HOME/yunremote。
func DefaultPath() (string, error) {
	if runtime.GOOS == "windows" {
		dir := os.Getenv("LOCALAPPDATA")
		if dir == "" {
			return "", errors.New("找不到 LOCALAPPDATA")
		}
		return filepath.Join(dir, "YunRemote", "identity.dat"), nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "yunremote", "identity.dat"), nil
}

// LoadOrCreate 读取本机身份；没有则生成。created 表示本次是否新建。
func LoadOrCreate(fp Fingerprint, path string) (id *Identity, created bool, err error) {
	if path == "" {
		if path, err = DefaultPath(); err != nil {
			return nil, false, err
		}
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		id, err = decrypt(raw, fp)
		if err != nil {
			return nil, false, err
		}
		// 识别码升级（10 位 → 8 位）：老身份文件里的码位数不对就用同一指纹重算，
		// 签名密钥与设备名照旧保留，只换对外展示的那个短号码。
		if len(DigitsOnly(id.Code)) != 8 {
			fresh := DeriveCode(fp.Hash)
			if fresh != id.Code {
				id.Code = fresh
				if err := Save(id, fp, path); err != nil {
					return id, false, nil
				}
			}
		}
		return id, false, nil
	}
	if !os.IsNotExist(err) {
		return nil, false, err
	}

	id, err = newIdentity(fp)
	if err != nil {
		return nil, false, err
	}
	blob, err := encrypt(id, fp)
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	// 先写临时文件再改名，避免半截文件
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return nil, false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, false, err
	}
	return id, true, nil
}

// Save 覆盖写入身份文件（例如改别名后）。
func Save(id *Identity, fp Fingerprint, path string) error {
	blob, err := encrypt(id, fp)
	if err != nil {
		return err
	}
	return os.WriteFile(path, blob, 0o600)
}

// Reset 把现有身份文件改名备份，然后重新生成一份。
func Reset(fp Fingerprint, path string) (*Identity, string, error) {
	if path == "" {
		var err error
		if path, err = DefaultPath(); err != nil {
			return nil, "", err
		}
	}
	backup := ""
	if _, err := os.Stat(path); err == nil {
		backup = fmt.Sprintf("%s.bak-%s", path, time.Now().Format("20060102-150405"))
		if err := os.Rename(path, backup); err != nil {
			return nil, "", err
		}
	}
	id, _, err := LoadOrCreate(fp, path)
	return id, backup, err
}

func newIdentity(fp Fingerprint) (*Identity, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Identity{
		Schema:    1,
		Code:      DeriveCode(fp.Hash),
		FPShort:   fp.ShortHash(),
		PublicKey: base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Private:   base64.StdEncoding.EncodeToString(priv.Bytes()),
		CreatedAt: time.Now().Round(time.Second),
	}, nil
}

func fileKey(fp Fingerprint) []byte {
	sum := sha256.Sum256([]byte(fileKeyPrefix + fp.Hash))
	return sum[:]
}

func encrypt(id *Identity, fp Fingerprint) ([]byte, error) {
	plain, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(fileKey(fp))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(fileMagic), nonce...)
	return gcm.Seal(out, nonce, plain, []byte(fileMagic)), nil
}

func decrypt(raw []byte, fp Fingerprint) (*Identity, error) {
	if len(raw) < len(fileMagic)+12 || string(raw[:len(fileMagic)]) != fileMagic {
		return nil, ErrCorrupted
	}
	block, err := aes.NewCipher(fileKey(fp))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := raw[len(fileMagic) : len(fileMagic)+gcm.NonceSize()]
	ct := raw[len(fileMagic)+gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, []byte(fileMagic))
	if err != nil {
		// 解不开只有两种可能：机器不对，或文件被改
		return nil, fmt.Errorf("%w（%v）", ErrForeignMachine, err)
	}
	var id Identity
	if err := json.Unmarshal(plain, &id); err != nil {
		return nil, ErrCorrupted
	}
	if id.Code == "" || id.PublicKey == "" {
		return nil, ErrCorrupted
	}
	return &id, nil
}
