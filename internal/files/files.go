// Package files handles SFTP paths as slash-separated paths, including on Windows.
package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

type Listing struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
}

type Entry struct {
	Name     string `json:"name"`
	IsDir    bool   `json:"isDir"`
	IsLink   bool   `json:"isLink"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Mode     string `json:"mode"`
}

// List resolves the directory on the server, where "." is the initial working
// directory of the SFTP session. Do not clean ".." locally ahead of symlinks.
func List(c *sftp.Client, dir string) (Listing, error) {
	if dir == "" {
		dir = "."
	}
	absolute, err := c.RealPath(dir)
	if err != nil {
		return Listing{}, failure("无法解析远程路径", err)
	}
	if !utf8.ValidString(absolute) || !path.IsAbs(absolute) || strings.ContainsRune(absolute, 0) {
		return Listing{}, errors.New("服务器返回的路径无效")
	}
	infos, err := c.ReadDir(absolute)
	if err != nil {
		return Listing{}, failure("无法读取远程目录", err)
	}

	entries := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		// Invalid UTF-8 cannot round-trip through JSON. Replacing bytes might
		// expose a different file under the same displayed name.
		name := fi.Name()
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) {
			continue
		}
		entries = append(entries, Entry{
			Name: name, IsDir: fi.IsDir(), IsLink: fi.Mode()&os.ModeSymlink != 0,
			Size: fi.Size(), Modified: fi.ModTime().Unix(), Mode: fi.Mode().String(),
		})
	}

	// Resolve directory links without blocking on each round trip in turn.
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range entries {
		if !entries[i].IsLink {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			target, err := c.Stat(path.Join(absolute, entries[i].Name))
			if err == nil {
				entries[i].IsDir, entries[i].Size = target.IsDir(), target.Size()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return Listing{Path: absolute, Entries: entries}, nil
}

func Mkdir(c *sftp.Client, dir, name string) error {
	if strings.TrimSpace(name) == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || !utf8.ValidString(name) {
		return errors.New("请输入有效的文件夹名称，不能包含路径分隔符")
	}
	target := path.Join(dir, name)
	if err := c.Mkdir(target); err != nil {
		if _, statErr := c.Lstat(target); statErr == nil {
			return errors.New("已存在同名文件或文件夹")
		}
		return failure("无法创建远程文件夹", err)
	}
	return nil
}

// Keep the underlying error available to errors.Is while exposing only a
// localized description to the UI.
type operationError struct {
	message string
	cause   error
}

func (e *operationError) Error() string { return e.message }
func (e *operationError) Unwrap() error { return e.cause }

func failure(message string, err error) error {
	var status *sftp.StatusError
	switch {
	case errors.Is(err, context.Canceled):
		message = "传输已取消"
	case errors.Is(err, context.DeadlineExceeded):
		message += "，操作超时"
	case errors.Is(err, os.ErrPermission):
		message += "，权限不足"
	case errors.Is(err, os.ErrNotExist):
		message += "，文件或目录不存在"
	case errors.Is(err, io.EOF), errors.Is(err, os.ErrClosed):
		message += "，连接已关闭"
	case errors.As(err, &status):
		switch status.FxCode() {
		case sftp.ErrSSHFxConnectionLost, sftp.ErrSSHFxNoConnection:
			message += "，与服务器的连接已断开"
		case sftp.ErrSSHFxOpUnsupported:
			message += "，服务器不支持此操作"
		}
	}
	return &operationError{message: message, cause: err}
}
