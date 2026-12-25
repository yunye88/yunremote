package identity

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testFP(seed string) Fingerprint {
	f := Fingerprint{Board: "BOARD-" + seed, CPU: "CPU-" + seed, Disk: "DISK-" + seed, MAC: "AA:BB:CC:DD:EE:FF"}
	f.Hash = f.compute()
	return f
}

func TestLoadOrCreateRoundTrip(t *testing.T) {
	fp := testFP("1")
	path := filepath.Join(t.TempDir(), "identity.dat")

	id, created, err := LoadOrCreate(fp, path)
	if err != nil || !created {
		t.Fatalf("首次应创建: created=%v err=%v", created, err)
	}
	if id.Code != DeriveCode(fp.Hash) {
		t.Fatalf("识别码应为指纹派生值: %s", id.Code)
	}
	if _, err := id.PrivateKey(); err != nil {
		t.Fatalf("私钥无法解出: %v", err)
	}
	pub, err := id.PublicKeyBytes()
	if err != nil || len(pub) != 32 {
		t.Fatalf("公钥长度异常: %v len=%d", err, len(pub))
	}

	// 再读一次：不应重建，识别码与公钥保持一致
	id2, created2, err := LoadOrCreate(fp, path)
	if err != nil || created2 {
		t.Fatalf("二次读取不应新建: created=%v err=%v", created2, err)
	}
	if id2.Code != id.Code || id2.PublicKey != id.PublicKey {
		t.Fatal("二次读取的身份与首次不一致")
	}

	// 文件里不应出现明文识别码与私钥
	raw, _ := os.ReadFile(path)
	if string(raw[:5]) != fileMagic {
		t.Fatal("文件头不对")
	}
	if contains(raw, []byte(id.Code)) || contains(raw, []byte(id.Private)) {
		t.Fatal("落盘文件里出现了明文敏感信息")
	}
}

func contains(hay, needle []byte) bool {
	return len(needle) > 0 && len(hay) >= len(needle) && bytesIndex(hay, needle) >= 0
}

func bytesIndex(h, n []byte) int {
	for i := 0; i+len(n) <= len(h); i++ {
		match := true
		for j := range n {
			if h[i+j] != n[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func TestForeignMachineRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.dat")
	if _, _, err := LoadOrCreate(testFP("A"), path); err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	_, _, err := LoadOrCreate(testFP("B"), path)
	if !errors.Is(err, ErrForeignMachine) {
		t.Fatalf("换机器应拒绝解密，实际: %v", err)
	}
}

func TestTamperedFileRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.dat")
	fp := testFP("T")
	if _, _, err := LoadOrCreate(fp, path); err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	raw, _ := os.ReadFile(path)
	raw[len(raw)-1] ^= 0xFF
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreate(fp, path); err == nil {
		t.Fatal("被篡改的文件不应能解开")
	}

	// 截断
	if err := os.WriteFile(path, []byte("YRI"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreate(fp, path); !errors.Is(err, ErrCorrupted) {
		t.Fatalf("截断文件应报损坏，实际: %v", err)
	}
}

func TestSharedSecretBetweenDevices(t *testing.T) {
	// 两台设备的密钥应能协商出同一份共享密钥，验证后续通道可行
	a, _, _ := LoadOrCreate(testFP("x"), filepath.Join(t.TempDir(), "a.dat"))
	b, _, _ := LoadOrCreate(testFP("y"), filepath.Join(t.TempDir(), "b.dat"))

	ka, err := a.PrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	kb, err := b.PrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	pubA, _ := base64.StdEncoding.DecodeString(a.PublicKey)
	pubB, _ := base64.StdEncoding.DecodeString(b.PublicKey)
	peerA, err := ecdh.X25519().NewPublicKey(pubB)
	if err != nil {
		t.Fatal(err)
	}
	peerB, err := ecdh.X25519().NewPublicKey(pubA)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := ka.ECDH(peerA)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := kb.ECDH(peerB)
	if err != nil {
		t.Fatal(err)
	}
	if string(s1) != string(s2) {
		t.Fatal("两端协商出的共享密钥不一致")
	}
}

func TestSaveUpdatesAlias(t *testing.T) {
	fp := testFP("alias")
	path := filepath.Join(t.TempDir(), "identity.dat")
	id, _, err := LoadOrCreate(fp, path)
	if err != nil {
		t.Fatal(err)
	}
	id.Alias = "办公室台式机"
	if err := Save(id, fp, path); err != nil {
		t.Fatal(err)
	}
	got, _, err := LoadOrCreate(fp, path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Alias != "办公室台式机" || got.Code != id.Code {
		t.Fatalf("别名未持久化: %+v", got)
	}
}
