package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/FistBaoZi/yansdssh/internal/backup"
)

// Bound to the desktop only. Neither the password list nor the encrypted
// database is passed through the WebView.
func (a *App) ExportPasswords(current, password string, ids []string) (string, error) {
	return a.exportTo(current, password, ids, func() (string, error) {
		return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "保存加密账号文件",
			DefaultFilename: "烟神殿SSH 账号 " + time.Now().Format("2006-01-02") + ".kdbx",
			Filters:         []runtime.FileFilter{{DisplayName: "KeePass 加密数据库 (*.kdbx)", Pattern: "*.kdbx"}},
		})
	})
}

func (a *App) exportTo(current, password string, ids []string, choose func() (string, error)) (string, error) {
	s := a.store
	s.mu.Lock()
	err := s.confirm(current)
	generation := s.generation
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if err := validatePassword(password); err != nil {
		return "", err
	}
	if current == password {
		return "", errors.New("请设置与管理员密码不同的导出密码")
	}
	if len(ids) == 0 {
		return "", errors.New("请选择要导出的密码账号")
	}
	dest, err := choose()
	if err != nil {
		return "", errors.New("无法打开文件保存窗口")
	}
	if dest == "" {
		return "", nil
	}
	if filepath.Ext(dest) == "" {
		dest += ".kdbx"
	}
	if !strings.EqualFold(filepath.Ext(dest), ".kdbx") || !filepath.IsAbs(dest) {
		return "", errors.New("请选择扩展名为 .kdbx 的本地文件")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil || generation != s.generation {
		return "", errLocked
	}
	items := make([]backup.Entry, 0, len(ids))
	seen := make(map[string]bool)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := s.data.find(id)
		c := s.data.Keys[id]
		if !ok || !s.data.valid(p, c) || p.KeyPath != "" || len(c.Key) != 0 || len(c.Secret) == 0 {
			return "", errors.New("仅可导出已保存密码的 SSH 账号，请刷新后重新选择")
		}
		items = append(items, backup.Entry{Title: p.Name, Username: p.Username, Password: string(c.Secret), URL: "ssh://" + p.address()})
	}
	var buf bytes.Buffer
	if err := backup.Export(&buf, password, items); err != nil {
		return "", err
	}
	if err := writeAtomic(dest, buf.Bytes()); err != nil {
		return "", errors.New("无法保存加密文件，请检查写入权限和磁盘空间")
	}
	return dest, nil
}
