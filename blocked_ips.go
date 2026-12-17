package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FistBaoZi/yansdssh/internal/remote"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Local history is independent of the active firewall on any one server.
// Only an explicit TXT export shares IPs. Origins and timestamps stay local.
type BlockedIP struct {
	Source string `json:"source"`
	Origin string `json:"origin"`
	Time   string `json:"time"`
}

const (
	maxBlockedIPs     = 10000
	maxBlockedIPBytes = 1 << 20
)

var errBlockedIPLimit = fmt.Errorf("本机封禁库最多保存 %d 个 IP", maxBlockedIPs)

func blockedIPTime() string {
	return time.Now().In(time.FixedZone("UTC+8", 8*60*60)).Format(time.DateTime)
}

func (s *store) blockedIPs() ([]BlockedIP, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return nil, s.readErr
	}
	if s.key == nil {
		return nil, errLocked
	}
	return append([]BlockedIP{}, s.data.BlockedIPs...), nil
}

func (s *store) rememberBlockedIP(source, origin string) error {
	return s.rememberBlockedIPs([]string{source}, origin)
}

// Commit the whole verified batch in one encrypted vault update.
func (s *store) rememberBlockedIPs(sources []string, origin string) error {
	return s.update(func(d *vaultData) error {
		if !validSingleLine(origin) {
			return errors.New("无效的封禁来源")
		}
		stamp := blockedIPTime()
		updates := make([]BlockedIP, 0, len(sources))
		seen := make(map[string]bool, len(sources))
		for _, source := range sources {
			ip, err := remote.BlockIPSource(strings.TrimSpace(source))
			if err != nil {
				return err
			}
			if !seen[ip] {
				updates = append(updates, BlockedIP{ip, origin, stamp})
				seen[ip] = true
			}
		}
		previous := slices.DeleteFunc(d.BlockedIPs, func(b BlockedIP) bool { return seen[b.Source] })
		if len(previous)+len(updates) > maxBlockedIPs {
			return errBlockedIPLimit
		}
		d.BlockedIPs = append(updates, previous...)
		return nil
	})
}

func (a *App) ForgetBlockedIP(source string) ([]BlockedIP, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.quitting || a.updating {
		return nil, errLocked
	}
	var result []BlockedIP
	err := a.store.update(func(d *vaultData) error {
		ip, err := remote.BlockIPSource(strings.TrimSpace(source))
		if err != nil {
			return err
		}
		i := slices.IndexFunc(d.BlockedIPs, func(b BlockedIP) bool { return b.Source == ip })
		if i < 0 {
			return errors.New("该 IP 已不在本机封禁库中，请刷新后重试")
		}
		d.BlockedIPs = slices.Delete(d.BlockedIPs, i, i+1)
		result = append([]BlockedIP{}, d.BlockedIPs...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func blockedIPFilter() []runtime.FileFilter {
	return []runtime.FileFilter{{DisplayName: "IP 列表 (*.txt)", Pattern: "*.txt"}}
}

func (a *App) ImportBlockedIPs() ([]BlockedIP, error) {
	return a.importBlockedIPsFrom(func() (string, error) {
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
			Title: "导入本机封禁库", Filters: blockedIPFilter(),
		})
	})
}

func (a *App) ExportBlockedIPs() (string, error) {
	return a.exportBlockedIPsTo(func() (string, error) {
		return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title: "导出本机封禁库", DefaultFilename: "烟神殿SSH 封禁 IP.txt", Filters: blockedIPFilter(),
		})
	})
}

// Never hold a lock while a native file picker is open. Recheck this generation
// when taking the snapshot or committing the import, even after a fresh unlock.
func (a *App) blockedIPGeneration() (uint64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return 0, s.readErr
	}
	if a.quitting || a.updating || s.key == nil {
		return 0, errLocked
	}
	return s.generation, nil
}

func readBlockedIPs(path string) ([]string, error) {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".txt") {
		return nil, errors.New("请选择 .txt 文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开 IP 列表，请检查文件访问权限")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBlockedIPBytes+1))
	if err != nil || len(raw) > maxBlockedIPBytes || !utf8.Valid(raw) {
		return nil, errors.New("请选择不超过 1 MiB 的 UTF-8 文本文件")
	}
	seen := map[string]bool{}
	var sources []string
	lineNo := 0
	for line := range strings.SplitSeq(strings.TrimPrefix(string(raw), "\uFEFF"), "\n") {
		lineNo++
		value, _, _ := strings.Cut(line, "#")
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		ip, err := remote.BlockIPSource(value)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行不是可封禁的单个 IP，未导入任何记录", lineNo)
		}
		if !seen[ip] {
			if len(sources) >= maxBlockedIPs {
				return nil, errBlockedIPLimit
			}
			sources = append(sources, ip)
			seen[ip] = true
		}
	}
	if len(sources) == 0 {
		return nil, errors.New("文件中没有可导入的 IP")
	}
	return sources, nil
}

func (a *App) importBlockedIPsFrom(choose func() (string, error)) ([]BlockedIP, error) {
	generation, err := a.blockedIPGeneration()
	if err != nil {
		return nil, err
	}
	path, err := choose()
	if err != nil {
		return nil, errors.New("无法打开文件选择窗口")
	}
	if path == "" {
		return nil, nil
	}
	sources, err := readBlockedIPs(path)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	var result []BlockedIP
	err = a.store.update(func(d *vaultData) error {
		if a.quitting || a.updating || generation != a.store.generation {
			return errLocked
		}
		existing := make(map[string]bool, len(d.BlockedIPs))
		for _, record := range d.BlockedIPs {
			existing[record.Source] = true
		}
		var added []BlockedIP
		stamp := blockedIPTime()
		for _, ip := range sources {
			if !existing[ip] {
				added = append(added, BlockedIP{ip, "文件导入", stamp})
			}
		}
		if len(added)+len(d.BlockedIPs) > maxBlockedIPs {
			return errBlockedIPLimit
		}
		d.BlockedIPs = append(added, d.BlockedIPs...)
		result = slices.Clone(d.BlockedIPs)
		if len(added) == 0 {
			return errNoConfigChange
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoConfigChange) {
		return nil, err
	}
	return result, nil
}

func (a *App) exportBlockedIPsTo(choose func() (string, error)) (string, error) {
	generation, err := a.blockedIPGeneration()
	if err != nil {
		return "", err
	}
	path, err := choose()
	if err != nil {
		return "", errors.New("无法打开文件保存窗口")
	}
	if path == "" {
		return "", nil
	}
	if filepath.Ext(path) == "" {
		path += ".txt"
	}
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".txt") {
		return "", errors.New("请保存为 .txt 文件")
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.quitting || a.updating || s.key == nil || generation != s.generation {
		return "", errLocked
	}
	if len(s.data.BlockedIPs) == 0 {
		return "", errors.New("本机封禁库为空")
	}
	var out bytes.Buffer
	for _, record := range s.data.BlockedIPs {
		out.WriteString(record.Source)
		out.WriteString("\r\n")
	}
	if err := writeAtomic(path, out.Bytes()); err != nil {
		return "", errors.New("无法保存 IP 列表，请检查写入权限和磁盘空间")
	}
	return path, nil
}
