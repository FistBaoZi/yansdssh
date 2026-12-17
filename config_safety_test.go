package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigFailuresKeepLocalData(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	if _, err := a.CreateGroup("保留此分组"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(a.store.file)
	if err != nil {
		t.Fatal(err)
	}
	const password = "backup-test-only"
	filename := filepath.Join(t.TempDir(), "会话迁移")
	choose := func() (string, error) { return filename, nil }
	cancel := func() (string, error) { return "", nil }
	if _, err := a.exportConfigTo("not-the-master", password, choose); err == nil {
		t.Fatal("接受错误管理员密码")
	}
	if _, err := a.exportConfigTo(testMaster, testMaster, choose); err == nil {
		t.Fatal("接受管理员密码作为备份密码")
	}
	if result, err := a.importConfigFrom(password, cancel); result != nil || err != nil {
		t.Fatal("未正确处理取消选择")
	}
	saved, err := a.exportConfigTo(testMaster, password, choose)
	if err != nil || saved != filename+configExt {
		t.Fatalf("保存失败 %s %v", saved, err)
	}
	filename = saved
	if _, err := a.importConfigFrom("a-different-password", choose); !errors.Is(err, errBackup) {
		t.Fatal("接受错误密码", err)
	}
	raw, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if err := os.WriteFile(filename, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.importConfigFrom(password, choose); !errors.Is(err, errBackup) {
		t.Fatal("接受被修改的备份", err)
	}
	after, err := os.ReadFile(a.store.file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("失败的导入修改了本机数据")
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.importConfigFrom(password, choose); !errors.Is(err, errLocked) {
		t.Fatal("锁定时允许导入")
	}
	if _, err := a.exportConfigTo(testMaster, password, choose); !errors.Is(err, errLocked) {
		t.Fatal("锁定时允许导出")
	}
}

func TestConfigMergeKeepsLocalHostKeysAndCredentials(t *testing.T) {
	p := Profile{ID: "local", GroupID: "existing", Name: "主机", Host: "example.invalid", Port: 22, Username: "fixture"}
	h := HostKey{Address: p.address(), Algorithm: "ssh-ed25519", Fingerprint: "fixture-local"}
	local := vaultData{Library: Library{Groups: []Group{{ID: p.GroupID, Name: "DEV"}}, Profiles: []Profile{p}, Trusted: []HostKey{h}}, Keys: map[string]credential{p.ID: {Secret: []byte("original"), Fingerprint: h.Fingerprint}}}
	p.GroupID = "source"
	incoming := vaultData{Library: Library{Groups: []Group{{ID: p.GroupID, Name: "dev"}}, Profiles: []Profile{p}, Trusted: []HostKey{h}}, Keys: map[string]credential{p.ID: {Secret: []byte("different"), Fingerprint: h.Fingerprint}}}
	data, err := portableConfig(incoming)
	if err != nil {
		t.Fatal(err)
	}
	if got := data.merge(&local); got != (ConfigImportResult{Skipped: 1}) {
		t.Fatal(got)
	}
	incoming.Library.Trusted[0].Fingerprint = "fixture-other"
	incoming.Keys[p.ID] = credential{Secret: []byte("different"), Fingerprint: "fixture-other"}
	incoming.Library.Profiles[0].Name = "冲突"
	data, err = portableConfig(incoming)
	if err != nil {
		t.Fatal(err)
	}
	if got := data.merge(&local); got != (ConfigImportResult{Conflicts: 1}) {
		t.Fatal(got)
	}
	if len(local.Library.Profiles) != 1 || len(local.Library.Trusted) != 1 || local.Library.Trusted[0] != h || string(local.Keys[p.ID].Secret) != "original" {
		t.Fatal("导入替换了本机信息")
	}
	data.Sessions[0].Key.Fingerprint = "unrelated"
	if data.validate() == nil {
		t.Fatal("错误地接受了与主机指纹无关的凭据")
	}
	delete(incoming.Keys, p.ID)
	incoming.Library.Profiles[0].KeyPath = "source-only.key"
	data, err = portableConfig(incoming)
	if err != nil || data.Sessions[0].Key != nil || data.Sessions[0].Profile.KeyPath != importedKey {
		t.Fatal("未保存的私钥路径不应迁移", err)
	}
	data.Sessions[0].Profile.KeyPath = "unexpected.key"
	if data.validate() == nil {
		t.Fatal("接受了备份指定的本机路径")
	}
}
