package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"

	kdbx "github.com/tobischo/gokeepasslib/v3"
	"golang.org/x/crypto/ssh"
	"github.com/FistBaoZi/yansdssh/internal/testserver"
)

func TestVaultMigrationAndRotation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "library.json")
	legacy := Library{Profiles: []Profile{{ID: "old", Name: "旧版服务器", Host: "test.invalid", Port: 22, Username: "legacy-ssh"}}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp(dir)
	verifyLocked := func(a *App) {
		t.Helper()
		if _, err := a.Library(); !errors.Is(err, errLocked) {
			t.Fatal("锁定时读取到了会话库")
		}
		if _, err := a.SaveProfile(legacy.Profiles[0]); !errors.Is(err, errLocked) {
			t.Fatal("锁定时可修改会话库")
		}
		if err := a.Connect("tab", legacy.Profiles[0], ConnectionAuth{}, 80, 25); !errors.Is(err, errLocked) {
			t.Fatal("锁定时可发起 SSH 连接")
		}
		if _, err := a.PickKey(); !errors.Is(err, errLocked) {
			t.Fatal("锁定时可选择私钥")
		}
	}
	verifyLocked(a)
	if state, err := a.AuthStatus(); err != nil || state.Configured || state.Unlocked || a.Unlock(testMaster) == nil {
		t.Fatalf("首次打开应要求设置管理员密码，状态为 %+v，错误为 %v", state, err)
	}
	if a.SetAdminPassword("短密码") == nil {
		t.Fatal("允许了过短的管理员密码")
	}
	if err := a.SetAdminPassword(testMaster); err != nil {
		t.Fatal(err)
	}
	if state, err := a.AuthStatus(); err != nil || !state.Configured || !state.Unlocked {
		t.Fatalf("首次设置后应直接进入工作区，状态为 %+v，错误为 %v", state, err)
	}
	if a.SetAdminPassword(testMaster) == nil {
		t.Fatal("重复设置覆盖了原有数据")
	}
	if p := readLibrary(t, a).Profiles; p[0] != legacy.Profiles[0] {
		t.Fatal("旧会话未迁移")
	}
	b, err := os.ReadFile(file)
	if err != nil || bytes.Contains(b, []byte(testMaster)) || bytes.Contains(b, []byte("legacy-ssh")) {
		t.Fatal("迁移后的敏感信息暴露")
	}
	a = newApp(dir)
	verifyLocked(a)
	if a.SetAdminPassword("attempt-to-overwrite") == nil || a.Unlock("错误密码") == nil {
		t.Fatal("接受无效凭据")
	}
	if err := a.Unlock(testMaster); err != nil {
		t.Fatal(err)
	}
	const next = "另一个测试管理员密码!123"
	if a.ChangePassword("错误", next) == nil {
		t.Fatal("修改前未验证当前密码")
	}
	if err := a.ChangePassword(testMaster, next); err != nil {
		t.Fatal(err)
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	verifyLocked(a)
	if a.Unlock(testMaster) == nil {
		t.Fatal("修改后旧密码仍然有效")
	}
	if err := a.Unlock(next); err != nil {
		t.Fatal(err)
	}
	if len(readLibrary(t, a).Profiles) != 1 {
		t.Fatal("改密后会话丢失")
	}
	raw, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-6] ^= 1
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = newApp(dir).Unlock(next); err == nil {
		t.Fatal("篡改的数据库通过了验证")
	}
}

// Reproduce the 1.2.0 on-disk format independently of the new writer.
func TestUnlockLegacyEncryptedVault(t *testing.T) {
	const prefix = "YunQiaoSSH\x00v1\n"
	const username = "上个版本的本机账号"
	dir := t.TempDir()
	path := filepath.Join(dir, "library.json")
	p := Profile{ID: "ssh1", Name: "演示", Username: "demo", Host: "demo.invalid", Port: 22}
	h := HostKey{Address: p.address(), Fingerprint: "fixture-fingerprint"}
	data := vaultData{
		Library: Library{Profiles: []Profile{p}, Recent: []Profile{p}, Trusted: []HostKey{h}},
		Keys:    map[string]credential{p.ID: {Secret: []byte("fixture-ssh-password"), Fingerprint: h.Fingerprint}},
	}
	plain, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	block, err := gcm(derive(testMaster, salt))
	if err != nil {
		t.Fatal(err)
	}
	aad := append([]byte(prefix+username+"\x00"), salt...)
	header, err := json.Marshal(map[string]any{
		"Username": username, "Salt": salt, "Ciphertext": block.Seal(nil, nil, plain, aad),
	})
	if err != nil {
		t.Fatal(err)
	}
	original := append([]byte(prefix), header...)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp(dir)
	if state, err := a.AuthStatus(); err != nil || !state.Configured || state.Unlocked {
		t.Fatalf("旧版加密配置应要求解锁，状态为 %+v，错误为 %v", state, err)
	}
	if a.SetAdminPassword("new-test-password") == nil || a.Unlock("wrong-password") == nil {
		t.Fatal("未验证原密码就打开了旧配置")
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, original) {
		t.Fatal("解锁失败后旧配置已变化")
	}
	if err := a.Unlock(testMaster); err != nil {
		t.Fatal(err)
	}
	check := func(a *App) {
		t.Helper()
		lib := readLibrary(t, a)
		if len(lib.Profiles) != 1 || !lib.Profiles[0].Saved || len(lib.Trusted) != 1 || len(lib.Recent) != 1 {
			t.Fatal("升级后丢失了会话或主机指纹")
		}
		if c, err := a.store.retrieve(p); err != nil || string(c.Secret) != "fixture-ssh-password" {
			t.Fatal("升级后无法使用已有 SSH 凭据")
		}
	}
	check(a)
	p.Name = "重命名会话"
	if _, err := a.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(raw, []byte(vaultMagic)) || bytes.Contains(raw, []byte("Username")) || bytes.Contains(raw, []byte(username)) {
		t.Fatal("新格式仍保留本机账号名")
	}
	b := newApp(dir)
	if err := b.Unlock(testMaster); err != nil {
		t.Fatal(err)
	}
	check(b)
}

func TestCredentialsAndSelectedExport(t *testing.T) {
	c := setupController(t)
	p := c.profile
	if err := c.store.trust(HostKey{p.address(), ssh.KeyAlgoED25519, c.server.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	connect := func(id string, p Profile, auth ConnectionAuth) error { return c.Connect(id, p, auth, 80, 25) }
	if err := connect("wrong", p, ConnectionAuth{Secret: "fake-invalid", Remember: true}); err == nil || len(readLibrary(t, c.App).Profiles) != 0 {
		t.Fatal("不应保存未成功的登录")
	}
	if err := connect("session", p, ConnectionAuth{Secret: testserver.Password, Remember: true}); err != nil {
		t.Fatal(err)
	}
	lib := readLibrary(t, c.App)
	if len(lib.Profiles) != 1 || !lib.Profiles[0].Saved || !lib.Recent[0].Saved {
		t.Fatal("未保存成功登录的账号")
	}
	p = lib.Profiles[0]
	ui, _ := json.Marshal(lib)
	disk, err := os.ReadFile(c.store.file)
	if err != nil || bytes.Contains(ui, []byte(testserver.Password)) || bytes.Contains(disk, []byte(testserver.Password)) {
		t.Fatal("SSH 密码暴露")
	}
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.active("session"); err == nil {
		t.Fatal("退出后会话仍可用")
	}
	if err := c.Unlock(testMaster); err != nil {
		t.Fatal(err)
	}
	use := ConnectionAuth{UseSaved: true}
	if err := connect("retry", p, use); err != nil {
		t.Fatal(err)
	}
	different := p
	different.Port++
	if err := connect("bad", different, use); !errors.Is(err, errCredential) {
		t.Fatal("不应向不同服务器重用密码")
	}
	second := p
	second.ID = ""
	second.Name = "第二个记录"
	if err := connect("second", second, ConnectionAuth{Secret: testserver.Password, Remember: true}); err != nil {
		t.Fatal(err)
	}
	const exportPassword = "export-only-fake-123"
	target := filepath.Join(t.TempDir(), "账号.kdbx")
	choose := func() (string, error) { return target, nil }
	ids := []string{p.ID}
	if _, err := c.exportTo("wrong", exportPassword, ids, choose); err == nil {
		t.Fatal("错误的管理员密码允许导出")
	}
	if _, err := c.exportTo(testMaster, testMaster, ids, choose); err == nil {
		t.Fatal("导出密码未与管理员密码分离")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("失败时留下了文件")
	}
	if _, err := c.exportTo(testMaster, exportPassword, ids, choose); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil || bytes.Contains(raw, []byte(testserver.Password)) {
		t.Fatal("导出内容无效")
	}
	db := kdbx.NewDatabase()
	db.Credentials = kdbx.NewPasswordCredentials(exportPassword)
	if err := kdbx.NewDecoder(bytes.NewReader(raw)).Decode(db); err != nil {
		t.Fatal(err)
	}
	if err := db.UnlockProtectedEntries(); err != nil {
		t.Fatal(err)
	}
	entries := db.Content.Root.Groups[0].Entries
	if len(entries) != 1 || entries[0].GetTitle() != p.Name || entries[0].GetPassword() != testserver.Password || entries[0].GetContent("UserName") != p.Username {
		t.Fatal("导出结果与所选记录不符")
	}
	if err := c.ForgetCredential(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := connect("removed", p, use); !errors.Is(err, errCredential) {
		t.Fatal("移除后仍可重用保存的凭据")
	}
}

func TestViewPasswordRequiresCurrentAdminAndSavedLogin(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	p := Profile{Name: "测试会话", Host: "demo.invalid", Port: 22, Username: "demo"}
	host := HostKey{Address: p.address(), Fingerprint: "fixture-fingerprint"}
	if err := a.store.trust(host); err != nil {
		t.Fatal(err)
	}
	const password = "  仅测试 <&>  "
	for _, value := range []string{password, "other-test-value"} {
		auth := credential{Secret: []byte(value), Fingerprint: host.Fingerprint}
		if err := a.store.record(context.Background(), p, &auth); err != nil {
			t.Fatal(err)
		}
	}
	profiles := readLibrary(t, a).Profiles
	p = profiles[0]
	deny := func(current string, profile Profile) {
		t.Helper()
		if got, err := a.ViewPassword(current, profile); err == nil || got != "" {
			t.Fatal("验证失败时不应返回密码")
		}
	}
	deny("", p)
	deny("wrong", p)
	if got, err := a.ViewPassword(testMaster, p); err != nil || got != password {
		t.Fatal("未原样返回指定会话的密码", err)
	}
	deny("wrong", p)
	stale := p
	stale.Port++
	deny(testMaster, stale)
	deny(testMaster, Profile{})
	if err := a.ForgetCredential(p.ID); err != nil {
		t.Fatal(err)
	}
	deny(testMaster, p)
	p = profiles[1]
	const next = "rotated-admin-test"
	if err := a.ChangePassword(testMaster, next); err != nil {
		t.Fatal(err)
	}
	deny(testMaster, p)
	if got, err := a.ViewPassword(next, p); err != nil || got != "other-test-value" {
		t.Fatal("更换管理员密码后无法查看另一会话的密码", err)
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if got, err := a.ViewPassword(next, p); !errors.Is(err, errLocked) || got != "" {
		t.Fatal("锁定期间不应返回密码")
	}
}

func TestVaultReusesKeyAfterOriginalMoves(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := testserver.Start(public)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	a.ctx = context.Background()
	a.emit = func(string, ...any) {}
	const pass = "temporary-key-passphrase"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "fixture", []byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Host: "127.0.0.1", Username: testserver.User, Port: srv.Port, KeyPath: filepath.Join(dir, "temporary.key")}
	if err = os.WriteFile(p.KeyPath, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	if err = a.store.trust(HostKey{p.address(), ssh.KeyAlgoED25519, srv.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	if err = a.Connect("key", p, ConnectionAuth{Secret: pass, Remember: true}, 100, 25); err != nil {
		t.Fatal(err)
	}
	a.shutdown(a.ctx)
	if err = os.Rename(p.KeyPath, p.KeyPath+".moved"); err != nil {
		t.Fatal(err)
	}
	b := unlockedTestApp(t, dir)
	b.ctx = context.Background()
	b.emit = func(string, ...any) {}
	defer b.shutdown(b.ctx)
	p = readLibrary(t, b).Profiles[0]
	if secret, err := b.ViewPassword(testMaster, p); err == nil || secret != "" {
		t.Fatal("不能查看私钥口令")
	}
	disguised := p
	disguised.KeyPath = ""
	if secret, err := b.ViewPassword(testMaster, disguised); err == nil || secret != "" {
		t.Fatal("不能将私钥伪装成密码登录")
	}
	if err = b.Connect("key", p, ConnectionAuth{UseSaved: true}, 100, 25); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "excluded.kdbx")
	if _, err = b.exportTo(testMaster, "password-export-1", []string{p.ID}, func() (string, error) { return dest, nil }); err == nil {
		t.Fatal("不能把私钥当密码导出")
	}
	if err = b.ForgetKey(readLibrary(t, b).Trusted[0]); err != nil {
		t.Fatal(err)
	}
	if readLibrary(t, b).Profiles[0].Saved {
		t.Fatal("移除主机指纹后仍保留了私钥")
	}
}
