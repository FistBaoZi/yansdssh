package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The version fixes the salt size, Argon2id parameters and AEAD. The different
// authenticated prefix keeps a backup separate from the local login database.
const configMagic = "YansdSSH Config\x00v1\n"
const configExt = ".yansdssh"
const saltSize = 16

var errBackup = errors.New("备份密码错误，或配置文件已损坏")
var errConfig = errors.New("无效的配置备份，请使用烟神殿SSH 导出的 .yansdssh 文件")

type ConfigImportResult struct {
	Profiles    int `json:"profiles"`
	Groups      int `json:"groups"`
	Credentials int `json:"credentials"`
	Commands    int `json:"commands"`
	Bookmarks   int `json:"bookmarks"`
	Skipped     int `json:"skipped"`
	Conflicts   int `json:"conflicts"`
}

func configFilter() []runtime.FileFilter {
	return []runtime.FileFilter{{DisplayName: "烟神殿SSH 加密配置 (*.yansdssh)", Pattern: "*" + configExt}}
}

func (a *App) ExportConfig(current, password string) (string, error) {
	return a.exportConfigTo(current, password, func() (string, error) {
		return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title: "导出配置", DefaultFilename: "烟神殿SSH 配置 " + time.Now().Format("2006-01-02") + configExt, Filters: configFilter(),
		})
	})
}

func (a *App) ImportConfig(password string) (*ConfigImportResult, error) {
	return a.importConfigFrom(password, func() (string, error) {
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "导入配置", Filters: configFilter()})
	})
}

func (a *App) exportConfigTo(current, password string, choose func() (string, error)) (string, error) {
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
		return "", errors.New("备份密码不能与管理员密码相同")
	}
	dest, err := choose()
	if err != nil {
		return "", errors.New("无法打开文件保存窗口")
	}
	if dest == "" {
		return "", nil
	}
	if filepath.Ext(dest) == "" {
		dest += configExt
	}
	if !filepath.IsAbs(dest) || !strings.EqualFold(filepath.Ext(dest), configExt) {
		return "", errors.New("请保存为 .yansdssh 文件")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil || s.generation != generation {
		return "", errLocked
	}
	data, err := portableConfig(s.data)
	if err != nil {
		return "", err
	}
	raw, err := data.seal(password)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(dest, raw); err != nil {
		return "", errors.New("无法保存配置备份，请检查写入权限和磁盘空间")
	}
	return dest, nil
}

func (data configBackup) seal(password string) ([]byte, error) {
	plain, err := json.Marshal(data)
	if err != nil {
		return nil, errConfig
	}
	defer clear(plain)
	header := make([]byte, len(configMagic)+saltSize)
	copy(header, configMagic)
	salt := header[len(configMagic):]
	rand.Read(salt)
	key := derive(password, salt)
	defer clear(key)
	cipher, err := gcm(key)
	if err != nil {
		return nil, err
	}
	if len(header)+len(plain)+cipher.Overhead() > maxVaultSize {
		return nil, errors.New("配置备份过大")
	}
	return append(header, cipher.Seal(nil, nil, plain, header)...), nil
}

func (data *configBackup) open(raw []byte, password string) error {
	n := len(configMagic) + saltSize
	if len(raw) < n+28 || !bytes.HasPrefix(raw, []byte(configMagic)) {
		return errConfig
	}
	key := derive(password, raw[len(configMagic):n])
	defer clear(key)
	cipher, err := gcm(key)
	if err != nil {
		return err
	}
	plain, err := cipher.Open(nil, nil, raw[n:], raw[:n])
	if err != nil {
		return errBackup
	}
	defer clear(plain)
	if json.Unmarshal(plain, data) != nil {
		return errConfig
	}
	return data.validate()
}

func (a *App) importConfigFrom(password string, choose func() (string, error)) (*ConfigImportResult, error) {
	s := a.store
	s.mu.Lock()
	generation, unlocked := s.generation, s.key != nil
	s.mu.Unlock()
	if !unlocked {
		return nil, errLocked
	}
	if err := validatePassword(password); err != nil {
		return nil, err
	}
	src, err := choose()
	if err != nil {
		return nil, errors.New("无法打开文件选择窗口")
	}
	if src == "" {
		return nil, nil
	}
	if !filepath.IsAbs(src) || !strings.EqualFold(filepath.Ext(src), configExt) {
		return nil, errConfig
	}
	raw, exists, err := readConfig(src)
	if err != nil || !exists {
		return nil, errors.New("无法读取配置备份，请检查文件大小和访问权限")
	}
	var data configBackup
	defer data.clearSecrets()
	if err := data.open(raw, password); err != nil {
		return nil, err
	}

	var result ConfigImportResult
	err = s.update(func(d *vaultData) error {
		if s.generation != generation {
			return errLocked
		}
		result = data.merge(d)
		if result.Profiles+result.Groups+result.Bookmarks+result.Commands+result.Credentials == 0 {
			return errNoConfigChange
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoConfigChange) {
		return nil, err
	}
	return &result, nil
}

var errNoConfigChange = errors.New("配置已存在")
