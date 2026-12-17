package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readLibrary(t *testing.T, a *App) Library {
	t.Helper()
	lib, err := a.Library()
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestProfileLifecycle(t *testing.T) {
	dir := t.TempDir()
	app := unlockedTestApp(t, dir)
	p, err := app.SaveProfile(Profile{
		Host: " [2001:db8::5] ", Port: 2222, Username: " 测试 ", KeyPath: "私钥", LastUsed: 123,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Username != "测试" || p.Name != "2001:db8::5" ||
		p.address() != "[2001:db8::5]:2222" || p.LastUsed != 0 {
		t.Fatalf("保存后会话内容异常 %+v", p)
	}
	snapshot := readLibrary(t, app)
	p.Name = " 测试主机 "
	updated, err := app.SaveProfile(p)
	if err != nil || updated.ID != p.ID || updated.Name != "测试主机" {
		t.Fatalf("修改会话失败 %+v %v", updated, err)
	}
	if len(snapshot.Profiles) != 1 || snapshot.Profiles[0].Name != p.Host {
		t.Fatal("修改会话影响了已读取的配置快照")
	}
	reopened := unlockedTestApp(t, dir)
	if list := readLibrary(t, reopened).Profiles; len(list) != 1 || list[0] != updated {
		t.Fatalf("重启后会话与已保存的内容不同 %+v", list)
	}
	if err := reopened.DeleteProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.SaveProfile(updated); err == nil {
		t.Fatal("过期编辑请求不应恢复已删除的会话")
	}
	if len(readLibrary(t, unlockedTestApp(t, dir)).Profiles) != 0 {
		t.Fatal("删除会话后配置仍有记录")
	}
}

func TestInvalidProfiles(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	for _, p := range []Profile{
		{Host: "", Port: 22, Username: "user"},
		{Host: "server:22", Port: 22, Username: "user"},
		{Host: "ssh://user@server", Port: 22, Username: "user"},
		{Host: "server", Port: 22, Username: "  "},
		{Host: "server", Port: 0, Username: "user"},
		{Host: "server", Port: 65536, Username: "user"},
	} {
		if _, err := a.SaveProfile(p); err == nil {
			t.Errorf("保存了无效会话 %+v", p)
		}
	}
}

func TestGroupValidationAndLock(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	g, err := a.CreateGroup("  生产环境  ")
	if err != nil || g.ID == "" || g.Name != "生产环境" {
		t.Fatalf("创建分组失败 %+v %v", g, err)
	}
	other, err := a.CreateGroup("Dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{" ", " 未分组 ", " dev ", "换\n行", strings.Repeat("组", 65)} {
		if _, err := a.CreateGroup(name); err == nil || a.RenameGroup(g.ID, name) == nil {
			t.Fatalf("接受了无效的分组名 %q", name)
		}
	}
	snapshot := readLibrary(t, a)
	if err := a.RenameGroup(g.ID, " "+strings.Repeat("组", 64)+" "); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Groups) != 2 || snapshot.Groups[0] != g || snapshot.Groups[1] != other {
		t.Fatal("重命名分组修改了旧快照")
	}
	if a.DeleteGroup("") == nil || a.RenameGroup("", "临时") == nil || a.MoveProfile("missing", g.ID) == nil {
		t.Fatal("允许修改内置分组或移动不存在的会话")
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	_, err = a.CreateGroup("未解锁")
	for _, op := range []error{err, a.RenameGroup(g.ID, "修改"), a.DeleteGroup(g.ID), a.MoveProfile("id", g.ID)} {
		if !errors.Is(op, errLocked) {
			t.Fatalf("锁定后仍可管理分组 %v", op)
		}
	}
}

func TestLegacyProfileConcurrentGroupChanges(t *testing.T) {
	dir := t.TempDir()
	const old = `{"profiles":[{"id":"p","name":"旧主机","host":"demo.invalid","port":22,"username":"demo"}]}`
	if err := os.WriteFile(filepath.Join(dir, "library.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	a := unlockedTestApp(t, dir)
	lib := readLibrary(t, a)
	if len(lib.Groups) != 0 || len(lib.Profiles) != 1 || lib.Profiles[0].GroupID != "" {
		t.Fatal("旧版会话应自动位于未分组")
	}
	p := lib.Profiles[0]
	if p.Favorite {
		t.Fatal("旧版会话不应默认收藏")
	}
	g, err := a.CreateGroup("临时")
	if err != nil {
		t.Fatal(err)
	}
	// Both legal operation orders must leave this profile ungrouped.
	moved := make(chan error, 1)
	go func() { moved <- a.MoveProfile(p.ID, g.ID) }()
	if err := a.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-moved; err != nil && !errors.Is(err, errGroupMissing) {
		t.Fatal(err)
	}
	if err := a.store.remember(p); err != nil {
		t.Fatal(err)
	}
	lib = readLibrary(t, unlockedTestApp(t, dir))
	if len(lib.Groups) != 0 || len(lib.Profiles) != 1 || lib.Profiles[0] != p || len(lib.Recent) != 1 || lib.Recent[0].GroupID != "" {
		t.Fatal("并发移动和删除造成了失效的分组关联")
	}
}

func TestFavoritePersistence(t *testing.T) {
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	group, err := a.CreateGroup("测试环境")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.SaveProfile(Profile{Host: "example.invalid", Port: 22, Username: "demo", Favorite: true})
	if err != nil || p.Favorite {
		t.Fatalf("新建会话应默认未收藏 %v", err)
	}
	key := HostKey{Address: p.address(), Algorithm: "ssh-ed25519", Fingerprint: "fixture-fingerprint"}
	if err := a.store.trust(key); err != nil {
		t.Fatal(err)
	}
	auth := credential{Secret: []byte("fixture-password"), Fingerprint: key.Fingerprint}
	if err := a.store.record(context.Background(), p, &auth); err != nil {
		t.Fatal(err)
	}
	check := func(favorite bool, groupID string) {
		t.Helper()
		lib := readLibrary(t, a)
		if len(lib.Profiles) != 1 || len(lib.Recent) != 1 {
			t.Fatal("收藏操作改变了会话或最近记录数量")
		}
		for _, row := range []Profile{lib.Profiles[0], lib.Recent[0]} {
			if row.Favorite != favorite || row.GroupID != groupID || row.ID != p.ID || !row.Saved {
				t.Fatalf("会话或最近记录的收藏状态、分组或凭据错误 %+v", row)
			}
		}
	}
	if a.SetFavorite("", true) == nil || a.SetFavorite("missing", true) == nil {
		t.Fatal("不应收藏无效会话")
	}
	if err := a.SetFavorite(p.ID, true); err != nil {
		t.Fatal(err)
	}
	check(true, "")
	p.Name = "新名称"
	edited, err := a.SaveProfile(p)
	if err != nil || !edited.Favorite {
		t.Fatalf("旧的会话编辑请求覆盖了收藏状态 %v", err)
	}
	if err := a.MoveProfile(p.ID, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.store.remember(p); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(a.store.file); err != nil || bytes.Contains(raw, []byte("favorite")) {
		t.Fatal("收藏标记未加密保存")
	}
	a = unlockedTestApp(t, dir)
	check(true, group.ID)
	if err := a.SetFavorite(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := a.store.remember(edited); err != nil {
		t.Fatal(err)
	}
	check(false, group.ID)
	if err := a.SetFavorite(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(a.SetFavorite(p.ID, false), errLocked) {
		t.Fatal("锁定后仍可修改收藏")
	}
	a = unlockedTestApp(t, dir)
	check(true, group.ID)
	if err := a.DeleteProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if recent := readLibrary(t, a).Recent; len(recent) != 1 || recent[0].Favorite || recent[0].ID != "" {
		t.Fatal("删除会话后最近记录仍保留收藏关联")
	}
	if err := a.store.remember(edited); err != nil {
		t.Fatal(err)
	}
	if lib := readLibrary(t, a); len(lib.Profiles) != 0 || len(lib.Recent) != 1 || lib.Recent[0].Favorite || lib.Recent[0].ID != "" {
		t.Fatal("过期连接恢复了已删除会话的收藏状态")
	}
}

func TestGroupMoveDuringConnection(t *testing.T) {
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	g, err := a.CreateGroup("演示组")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.SaveProfile(Profile{Host: "server.invalid", Port: 22, Username: "demo", GroupID: g.ID})
	if err != nil {
		t.Fatal(err)
	}
	key := HostKey{Address: p.address(), Algorithm: "ssh-ed25519", Fingerprint: "fixture-fingerprint"}
	if err := a.store.trust(key); err != nil {
		t.Fatal(err)
	}
	auth := credential{Secret: []byte("fixture-password"), Fingerprint: key.Fingerprint}
	if err := a.store.record(context.Background(), p, &auth); err != nil {
		t.Fatal(err)
	}
	check := func(groupID string) {
		t.Helper()
		lib := readLibrary(t, a)
		if len(lib.Profiles) != 1 || len(lib.Recent) != 1 {
			t.Fatal("会话或最近记录丢失")
		}
		for _, row := range []Profile{lib.Profiles[0], lib.Recent[0]} {
			if row.GroupID != groupID || row.ID != p.ID || !row.Saved {
				t.Fatalf("分组或凭据状态错误 %+v", row)
			}
		}
		if c, err := a.store.retrieve(p); err != nil || !bytes.Equal(c.Secret, auth.Secret) {
			t.Fatal("移动或删除分组导致凭据不可用")
		}
	}
	check(g.ID)
	if err := a.RenameGroup(g.ID, "加密分组"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(a.store.file); err != nil || bytes.Contains(b, []byte("加密分组")) {
		t.Fatal("分组信息未加密保存")
	}
	a = unlockedTestApp(t, dir)
	if groups := readLibrary(t, a).Groups; len(groups) != 1 || groups[0].ID != g.ID || groups[0].Name != "加密分组" {
		t.Fatal("重启后分组未保留")
	}
	check(g.ID)
	if err := a.MoveProfile(p.ID, ""); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := a.store.record(context.Background(), p, &auth); err != nil {
		t.Fatal(err)
	}
	check("")
	if _, err := a.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	check(g.ID)
	if err := a.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	check("")
	if _, err := a.SaveProfile(p); err == nil || a.MoveProfile(p.ID, g.ID) == nil {
		t.Fatal("允许将会话移入已删除的分组")
	}
	if err := a.store.remember(p); err != nil {
		t.Fatal(err)
	}
	a = unlockedTestApp(t, dir)
	check("")
	if len(readLibrary(t, a).Groups) != 0 {
		t.Fatal("已删除的分组被旧连接恢复")
	}
	if err := a.DeleteProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.store.record(context.Background(), p, &auth); !errors.Is(err, errCredential) {
		t.Fatal("允许已删除的旧会话写入凭据")
	}
	if lib := readLibrary(t, a); len(lib.Profiles) != 0 || len(lib.Recent) != 1 || lib.Recent[0].ID != "" || lib.Recent[0].Saved {
		t.Fatal("删除会话后最近记录仍引用了旧会话")
	}
}

func TestRecentAndHostKeyPersistence(t *testing.T) {
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	p := Profile{Host: "Example.COM", Username: "test", Port: 22}
	if err := a.store.remember(p); err != nil {
		t.Fatal(err)
	}
	p.Host = "example.com"
	p.Name = "更新名称"
	if err := a.store.remember(p); err != nil {
		t.Fatal(err)
	}
	k := HostKey{Address: p.address(), Algorithm: "ssh-ed25519", Fingerprint: "SHA256:old"}
	if err := a.store.trust(k); err != nil {
		t.Fatal(err)
	}
	changed := k
	changed.Fingerprint = "SHA256:new"
	if err := a.store.trust(changed); err == nil {
		t.Fatal("不应直接覆盖已信任的指纹")
	}
	b := unlockedTestApp(t, dir)
	lib := readLibrary(t, b)
	if len(lib.Recent) != 1 || lib.Recent[0].LastUsed <= 0 || lib.Recent[0].Name != p.Name {
		t.Fatalf("最近连接去重错误 %+v", lib.Recent)
	}
	if len(lib.Trusted) != 1 || lib.Trusted[0] != k {
		t.Fatalf("主机指纹记录错误 %+v", lib.Trusted)
	}
	if err := b.ClearRecent(); err != nil {
		t.Fatal(err)
	}
	if err := b.ForgetKey(k); err != nil {
		t.Fatal(err)
	}
	if after := readLibrary(t, unlockedTestApp(t, dir)); len(after.Recent)+len(after.Trusted) != 0 {
		t.Fatalf("清理历史与指纹失败 %+v", after)
	}
}

func TestUnreadableConfigurationIsPreserved(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "library.json")
	const broken = "{\"profiles\":["
	if err := os.WriteFile(file, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp(dir)
	if _, err := a.Library(); err == nil || a.ClearRecent() == nil || a.SetAdminPassword(testMaster) == nil {
		t.Fatal("应报告配置异常并阻止写入")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != broken {
		t.Fatalf("损坏的配置未原样保留 %v", err)
	}
}

const testMaster = "test-only-local-2026!"

func unlockedTestApp(t *testing.T, dir string) *App {
	t.Helper()
	a := newApp(dir)
	status, err := a.AuthStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Configured {
		err = a.Unlock(testMaster)
	} else {
		err = a.SetAdminPassword(testMaster)
	}
	if err != nil {
		t.Fatal(err)
	}
	return a
}
