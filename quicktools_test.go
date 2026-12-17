package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestQuickToolsPersistence(t *testing.T) {
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	profile := Profile{Host: "Demo.invalid", Port: 22, Username: "operator"}
	const label = "当前工作目录"
	const command = "  pwd "
	const bookmark = "/备份 目录/示例 "
	if err := a.SaveCommand("", label, command); err != nil {
		t.Fatal(err)
	}
	rows, err := a.ListCommands()
	if err != nil || len(rows) != 1 || rows[0].ID == "" || rows[0].Name != label || rows[0].Text != command {
		t.Fatalf("未保存原始命令 %v", err)
	}
	id := rows[0].ID
	rows[0].Text = "临时修改"
	for _, path := range []string{bookmark, bookmark, "/"} {
		if err := a.SetBookmark(profile, path, true); err != nil {
			t.Fatal(err)
		}
	}
	// Any normal vault write or rotation must retain both tools.
	if _, err = a.SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	const next = "test-only-quick-tools-2026!"
	if err = a.ChangePassword(testMaster, next); err != nil {
		t.Fatal(err)
	}
	lib, err := json.Marshal(readLibrary(t, a))
	if err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(a.store.file)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{label, command, bookmark} {
		if bytes.Contains(lib, []byte(value)) || bytes.Contains(disk, []byte(value)) {
			t.Fatal("命令或书签出现在明文配置或常规会话列表")
		}
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	_, listErr := a.ListCommands()
	_, markErr := a.ListBookmarks(profile)
	for _, err := range []error{listErr, markErr, a.SetBookmark(profile, "/", false), a.SaveCommand("", label, command), a.DeleteCommand(id)} {
		if !errors.Is(err, errLocked) {
			t.Fatalf("锁定状态仍可读写命令或书签 %v", err)
		}
	}
	b := newApp(dir)
	if err := b.Unlock(next); err != nil {
		t.Fatal(err)
	}
	rows, err = b.ListCommands()
	if err != nil || len(rows) != 1 || rows[0].Text != command || rows[0].ID != id {
		t.Fatal("重新打开后命令丢失")
	}
	profile.Host = "demo.invalid"
	profile.KeyPath = "other.key"
	paths, err := b.ListBookmarks(profile)
	if err != nil || !slices.Equal(paths, []string{bookmark, "/"}) {
		t.Fatalf("书签去重或重启保留失败 %v", err)
	}
	for _, p := range []Profile{
		{Host: profile.Host, Port: 23, Username: profile.Username},
		{Host: profile.Host, Port: 22, Username: "Operator"},
		{Host: "another.invalid", Port: 22, Username: profile.Username},
	} {
		if paths, err := b.ListBookmarks(p); err != nil || len(paths) != 0 {
			t.Fatal("书签未按主机、端口和账号隔离")
		}
	}
	if err := b.SetBookmark(profile, bookmark, false); err != nil {
		t.Fatal(err)
	}
	if paths, err := b.ListBookmarks(profile); err != nil || !slices.Equal(paths, []string{"/"}) {
		t.Fatal("移除书签失败")
	}
	if err := b.SaveCommand(id, "新名称", "date"); err != nil {
		t.Fatal(err)
	}
	rows, err = b.ListCommands()
	if err != nil || len(rows) != 1 || rows[0].Name != "新名称" || rows[0].Text != "date" {
		t.Fatal("编辑命令失败")
	}
	if err := b.DeleteCommand(id); err != nil {
		t.Fatal(err)
	}
	if rows, err := b.ListCommands(); err != nil || len(rows) != 0 {
		t.Fatal("删除命令失败")
	}
	if b.SaveCommand(id, label, command) == nil || b.DeleteCommand(id) == nil {
		t.Fatal("过期命令标识不应可用")
	}
}

func TestQuickToolsValidation(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	for _, text := range []string{"", "  ", "\t", "pwd\n", "pwd\rdate", "pwd\x1b", "pwd\x7f", "pwd\u2028date", "pwd\u0085date", "pwd\u202edate", strings.Repeat("a", 4097)} {
		if a.SaveCommand("", "示例", text) == nil {
			t.Fatal("接受了无效命令")
		}
	}
	if a.SaveCommand("", " ", "pwd") == nil {
		t.Fatal("保存了空名称")
	}
	if err := a.SaveCommand("", "工作目录", "pwd"); err != nil {
		t.Fatal(err)
	}
	if a.SaveCommand("", " 工作目录 ", "date") == nil {
		t.Fatal("保存了重名命令")
	}
	p := Profile{Host: "example.invalid", Port: 22, Username: "user"}
	for _, bad := range []string{"", "relative", "/etc/../test", "/dir//test", "/dir\n", "/\x00", "/dir\u2028file"} {
		if a.SetBookmark(p, bad, true) == nil {
			t.Fatalf("接受了无效目录 %q", bad)
		}
	}
	if a.SetBookmark(Profile{}, "/", true) == nil {
		t.Fatal("无效主机不应保存书签")
	}
}
