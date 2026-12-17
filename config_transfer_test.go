package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/FistBaoZi/yansdssh/internal/testserver"
	"golang.org/x/crypto/ssh"
)

func TestConfigTransferRoundTrip(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	authorized, err := ssh.NewPublicKey(pub)
	check(err)
	server, err := testserver.Start(authorized)
	check(err)
	defer server.Close()

	const passphrase = "test-key-passphrase"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "fixture", []byte(passphrase))
	check(err)
	srcDir := t.TempDir()
	src := unlockedTestApp(t, srcDir)
	src.ctx, src.emit = t.Context(), func(string, ...any) {}
	defer src.shutdown(src.ctx)
	group, err := src.CreateGroup("测试服务器")
	check(err)
	p := Profile{Name: "密码登录", Host: "127.0.0.1", Port: server.Port, Username: testserver.User, GroupID: group.ID}
	check(src.store.trust(HostKey{p.address(), ssh.KeyAlgoED25519, server.Fingerprint}))
	check(src.Connect("password", p, ConnectionAuth{Secret: testserver.Password, Remember: true}, 80, 25))
	check(src.SetFavorite(readLibrary(t, src).Profiles[0].ID, true))
	check(src.SaveCommand("", "当前目录", "pwd"))
	check(src.SetBookmark(p, "/文档", true))

	p.Name, p.KeyPath = "私钥登录", filepath.Join(srcDir, "fixture.key")
	check(os.WriteFile(p.KeyPath, pem.EncodeToMemory(block), 0600))
	check(src.Connect("key", p, ConnectionAuth{Secret: passphrase, Remember: true}, 80, 25))
	// The backup must work even when the original key is already gone.
	check(os.Remove(p.KeyPath))
	const backupPassword = "test-transfer-password"
	file := filepath.Join(t.TempDir(), "迁移.yansdssh")
	choose := func() (string, error) { return file, nil }
	_, err = src.exportConfigTo(testMaster, backupPassword, choose)
	check(err)
	check(src.Logout())
	raw, err := os.ReadFile(file)
	check(err)
	for _, secret := range []string{p.Name, testserver.Password, passphrase, testMaster, backupPassword} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("配置备份包含明文")
		}
	}

	const newMaster = "test-second-computer"
	destDir := t.TempDir()
	dest := newApp(destDir)
	check(dest.SetAdminPassword(newMaster))
	added, err := dest.importConfigFrom(backupPassword, choose)
	check(err)
	if added == nil || added.Profiles != 2 || added.Credentials != 2 || added.Groups != 1 || added.Commands != 1 || added.Bookmarks != 1 {
		t.Fatalf("导入统计不符 %+v", added)
	}
	check(dest.Logout())

	restored := newApp(destDir)
	restored.ctx, restored.emit = t.Context(), func(string, ...any) {}
	defer restored.shutdown(restored.ctx)
	check(restored.Unlock(newMaster))
	again, err := restored.importConfigFrom(backupPassword, choose)
	check(err)
	if again == nil || again.Skipped != 2 || again.Profiles+again.Credentials+again.Groups+again.Commands+again.Bookmarks != 0 {
		t.Fatalf("重复导入未跳过已有配置 %+v", again)
	}
	lib := readLibrary(t, restored)
	if len(lib.Profiles) != 2 || len(lib.Groups) != 1 || lib.Groups[0].Name != group.Name || len(lib.Trusted) != 1 {
		t.Fatal("会话、分组或主机指纹未正确还原")
	}
	for _, profile := range lib.Profiles {
		if !profile.Saved || profile.GroupID != lib.Groups[0].ID || profile.Favorite != (profile.Name == "密码登录") ||
			(profile.KeyPath != "") != (profile.Name == "私钥登录") {
			t.Fatalf("会话 %q 未正确还原", profile.Name)
		}
		check(restored.Connect(profile.Name, profile, ConnectionAuth{UseSaved: true}, 80, 25))
	}
	commands, err := restored.ListCommands()
	check(err)
	dirs, err := restored.ListBookmarks(lib.Profiles[0])
	check(err)
	if len(commands) != 1 || commands[0].Name != "当前目录" || commands[0].Text != "pwd" || len(dirs) != 1 || dirs[0] != "/文档" {
		t.Fatal("常用命令或目录书签未正确还原")
	}
}
