// Package drag hands a copy of a remote file or directory to Windows Explorer.
package drag

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const cacheDir = "YunQiaoSSH-Drag"

// Explorer and other drop targets can keep copying after DoDragDrop returns.
// Keep successful data for a grace period and collect interrupted cleanups on
// the next run. Never follow a junction used in place of our cache directory.
const gracePeriod = time.Hour

func validName(name string) bool {
	if name == "." || !filepath.IsLocal(name) || filepath.Base(name) != name ||
		!utf8.ValidString(name) || strings.ContainsAny(name, "<>:\"/\\|?*") ||
		strings.TrimRight(name, ". ") != name || len(utf16.Encode([]rune(name))) > 255 {
		return false
	}
	// Windows versions vary in their treatment of device names with extensions.
	stem, _, _ := strings.Cut(name, ".")
	if stem != "" && !filepath.IsLocal(strings.TrimRight(stem, " ")) {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) < 0
}

func isPlain(info os.FileInfo) bool {
	if info == nil || !(info.IsDir() || info.Mode().IsRegular()) {
		return false
	}
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func cache(create bool) (*os.Root, error) {
	path := filepath.Join(os.TempDir(), cacheDir)
	if !filepath.IsAbs(path) {
		return nil, errors.New("临时目录必须为绝对路径")
	}
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !isPlain(info) || !info.IsDir() {
		return nil, errors.New("拖拽下载临时目录无效")
	}
	return os.OpenRoot(path)
}

func isStageDir(name string) bool {
	// crypto/rand.Text currently produces a 26-character base32 string.
	s, ok := strings.CutPrefix(name, "drop-")
	return ok && len(s) >= 26 && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

// Cleanup removes only old staging directories in the dedicated cache. It is
// safe to call at app startup, including when no downloads have been made.
func Cleanup() {
	root, err := cache(false)
	if err != nil {
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	entries, _ := dir.ReadDir(-1)
	cutoff := time.Now().Add(-gracePeriod)
	for _, entry := range entries {
		if !isStageDir(entry.Name()) {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err == nil && isPlain(info) && info.IsDir() && info.ModTime().Before(cutoff) {
			_ = root.RemoveAll(entry.Name())
		}
	}
}

// stage guards against repeated GetData calls (including drag previews).
// The application's transfer code owns the file or tree creation.
type stage struct {
	ctx    context.Context
	name   string
	fetch  func(string) error
	mu     sync.Mutex
	closed bool
	once   sync.Once
	path   string
	err    error
	root   *os.Root
	subdir string
}

func (s *stage) prepare() error {
	s.once.Do(func() {
		if s.ctx.Err() != nil {
			s.err = context.Canceled
			return
		}
		if !validName(s.name) || s.fetch == nil {
			s.err = errors.New("此名称无法用作 Windows 文件名")
			return
		}
		root, err := cache(true)
		if err != nil {
			s.err = errors.New("无法打开拖拽下载临时目录，请检查临时目录权限")
			return
		}
		subdir := "drop-" + rand.Text()
		if err = root.Mkdir(subdir, 0700); err != nil {
			root.Close()
			s.err = errors.New("无法创建拖拽下载临时目录")
			return
		}
		s.root, s.subdir = root, subdir
		s.path = filepath.Join(root.Name(), subdir, s.name)
		s.err = s.fetch(s.path)
		s.fetch = nil
		if s.err == nil && s.ctx.Err() != nil {
			s.err = context.Canceled
		}
		if s.err == nil {
			info, err := root.Lstat(filepath.Join(subdir, s.name))
			if err != nil || !isPlain(info) {
				s.err = errors.New("未能生成可复制的文件或文件夹")
			}
		}
	})
	return s.err
}

func (s *stage) cleanup(dropped bool) {
	root, name := s.root, s.subdir
	if root == nil {
		return
	}
	// Keep the directory handle instead of resolving a mutable path later.
	remove := func() {
		defer root.Close()
		if isStageDir(name) {
			_ = root.RemoveAll(name)
		}
	}
	if dropped {
		time.AfterFunc(gracePeriod, remove)
	} else {
		remove()
	}
}
