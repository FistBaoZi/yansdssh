package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBlockedIPVault(t *testing.T) {
	dir := t.TempDir()
	a := unlockedTestApp(t, dir)
	if rows, err := a.store.blockedIPs(); rows == nil || len(rows) != 0 || err != nil {
		t.Fatalf("new vault: %+v, %v", rows, err)
	}
	const origin = "host-test.invalid:22"
	if err := a.store.rememberBlockedIP(" 192.0.2.1 ", origin); err != nil {
		t.Fatal(err)
	}
	if err := a.store.rememberBlockedIP("2001:DB8:0::2", origin); err != nil {
		t.Fatal(err)
	}
	before, err := a.store.blockedIPs()
	if err != nil || len(before) != 2 || before[0].Source != "2001:db8::2" {
		t.Fatal(before, err)
	}
	if err := a.store.rememberBlockedIP("192.0.2.1", "server2.invalid:2222"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateGroup("独立配置"); err != nil {
		t.Fatal(err)
	}
	backup, err := portableConfig(a.store.data)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := json.Marshal(backup)
	if err != nil || bytes.Contains(plain, []byte("192.0.2.1")) || bytes.Contains(plain, []byte(origin)) {
		t.Fatal("通用备份包含封禁信息", err)
	}
	if err := a.store.update(func(d *vaultData) error {
		configBackup{Groups: []Group{{ID: "remote", Name: "迁入"}}}.merge(d)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(a.store.file)
	if err != nil || bytes.Contains(raw, []byte(origin)) || bytes.Contains(raw, []byte("192.0.2.1")) {
		t.Fatal("本机文件泄露封禁信息", err)
	}
	a = unlockedTestApp(t, dir)
	rows, err := a.store.blockedIPs()
	if err != nil || len(rows) != 2 || rows[0].Source != "192.0.2.1" || rows[0].Origin != "server2.invalid:2222" ||
		rows[1] != before[0] || before[1].Origin != origin {
		t.Fatal(rows, before, err)
	}
	stamp, err := time.ParseInLocation(time.DateTime, rows[0].Time, time.FixedZone("UTC+8", 8*3600))
	if err != nil || time.Since(stamp).Abs() > time.Minute {
		t.Fatal("时间非北京时间", rows[0], err)
	}
	rows[0].Origin = "modified"
	remaining, err := a.ForgetBlockedIP("2001:DB8::2")
	if err != nil || len(remaining) != 1 || remaining[0].Origin != "server2.invalid:2222" {
		t.Fatal(remaining, err)
	}
	rows, err = unlockedTestApp(t, dir).store.blockedIPs()
	if err != nil || !slices.Equal(remaining, rows) {
		t.Fatal("未持久化本机移除", err)
	}
	if rows, err = a.ForgetBlockedIP("192.0.2.1"); err != nil || rows == nil || len(rows) != 0 {
		t.Fatal("最后一条移除异常", rows, err)
	}
}

func TestBlockedIPsTXT(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	if err := a.store.rememberBlockedIP("192.0.2.1", "origin.invalid:22"); err != nil {
		t.Fatal(err)
	}
	const file = "\uFEFF# 注释\r\n\r\n  192.0.2.1  # keep\n2001:DB8::3\r\n2001:db8:0::3\n"
	path := filepath.Join(t.TempDir(), "source.TXT")
	choose := func() (string, error) { return path, nil }
	if err := os.WriteFile(path, []byte(file), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := a.importBlockedIPsFrom(choose)
	if err != nil || len(rows) != 2 || rows[0].Source != "2001:db8::3" || rows[0].Origin != "文件导入" || rows[1].Origin != "origin.invalid:22" {
		t.Fatal(rows, err)
	}
	digest := a.store.digest
	again, err := a.importBlockedIPsFrom(choose)
	if err != nil || !slices.Equal(rows, again) || digest != a.store.digest {
		t.Fatal("重复导入修改了记录", err)
	}
	for _, invalid := range []string{"", "# comment\n", "192.0.2.5\n192.0.2.0/24", "192.0.2.1:22", "\xff", strings.Repeat("#", maxBlockedIPBytes+1)} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := a.importBlockedIPsFrom(choose); err == nil || got != nil || digest != a.store.digest {
			t.Fatal("接收了无效文件或部分导入", got, err)
		}
	}
	path = filepath.Join(t.TempDir(), "export")
	dest, err := a.exportBlockedIPsTo(choose)
	if err != nil || dest != path+".txt" {
		t.Fatal(dest, err)
	}
	txt, err := os.ReadFile(dest)
	if err != nil || string(txt) != "2001:db8::3\r\n192.0.2.1\r\n" {
		t.Fatal("导出应仅包含单个 IP", string(txt), err)
	}
	path = a.store.file
	if _, err := a.exportBlockedIPsTo(choose); err == nil {
		t.Fatal("允许覆盖本机会话库")
	}
}

func TestBlockedIPsLockAndCancel(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	if err := a.store.rememberBlockedIP("192.0.2.1", "origin.invalid:22"); err != nil {
		t.Fatal(err)
	}
	cancel := func() (string, error) { return "", nil }
	if got, err := a.importBlockedIPsFrom(cancel); got != nil || err != nil {
		t.Fatal(got, err)
	}
	if got, err := a.exportBlockedIPsTo(cancel); got != "" || err != nil {
		t.Fatal(got, err)
	}
	dest := filepath.Join(t.TempDir(), "ips.txt")
	if err := os.WriteFile(dest, []byte("192.0.2.5"), 0600); err != nil {
		t.Fatal(err)
	}
	reauthenticate := func() (string, error) {
		if err := a.Logout(); err != nil {
			t.Fatal(err)
		}
		if err := a.Unlock(testMaster); err != nil {
			t.Fatal(err)
		}
		return dest, nil
	}
	if _, err := a.importBlockedIPsFrom(reauthenticate); !errors.Is(err, errLocked) {
		t.Fatal("重新登录后仍导入", err)
	}
	if _, err := a.exportBlockedIPsTo(reauthenticate); !errors.Is(err, errLocked) {
		t.Fatal("重新登录后仍导出", err)
	}
	if raw, err := os.ReadFile(dest); err != nil || string(raw) != "192.0.2.5" {
		t.Fatal("导出失败后文件被改写", err)
	}
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.blockedIPs(); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
	if err := a.store.rememberBlockedIP("192.0.2.1", "fixture"); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
	if _, err := a.ForgetBlockedIP("192.0.2.1"); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
	if _, err := a.ImportBlockedIPs(); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
	if _, err := a.ExportBlockedIPs(); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
}

func TestBlockedIPsFailedSaveKeepsLocalData(t *testing.T) {
	a := unlockedTestApp(t, t.TempDir())
	if err := a.store.rememberBlockedIP("192.0.2.1", "origin.invalid:22"); err != nil {
		t.Fatal(err)
	}
	rows, err := a.store.blockedIPs()
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"127.0.0.1", "192.0.2.0/24", "192.0.2.1\n192.0.2.2"} {
		if err := a.store.rememberBlockedIP(source, "fixture"); err == nil {
			t.Fatal("记录了不可封禁的地址", source)
		}
	}
	if err := os.WriteFile(a.store.file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := a.ForgetBlockedIP("192.0.2.1"); got != nil || err == nil {
		t.Fatal("在配置外部变更后移除了 IP")
	}
	if got, err := a.store.blockedIPs(); err != nil || !slices.Equal(got, rows) {
		t.Fatal("保存失败后本机记录丢失", got, err)
	}
	if data, err := os.ReadFile(a.store.file); err != nil || string(data) != "changed" {
		t.Fatal("覆盖了本机外部变更", err)
	}
}
