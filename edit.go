package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

const (
	textLimit = 4 << 20
	utf8Mark  = "\xef\xbb\xbf"
)

var (
	errLargeText   = errors.New("编辑器支持最大 4 MiB 的文本文件，请下载后编辑较大的文件")
	errChangedText = errors.New("远程文件已发生变化，未覆盖原文件。请先复制保留你的修改，再重新加载")
	errTextFormat  = errors.New("仅支持 UTF-8 文本文件，请先下载此文件")
	// 同一应用内不同标签页可同时写入。串行化相同路径的最后一次核验和替换。
	textLocks [64]sync.Mutex
)

type TextDocument struct {
	Content  string `json:"content"`
	Revision string `json:"revision"`
	Encoding string `json:"encoding"`
	EOL      string `json:"eol"`
}

func (a *App) ReadText(id, dir, name string) (TextDocument, error) {
	s, err := a.active(id)
	if err != nil {
		return TextDocument{}, err
	}
	target, err := textPath(dir, name)
	if err != nil {
		return TextDocument{}, err
	}
	c, err := s.client.SFTP()
	if err != nil {
		return TextDocument{}, err
	}
	doc, _, err := readDocument(c, target)
	return doc, err
}

func (a *App) SaveText(id, dir, name, content, revision string) (TextDocument, error) {
	s, err := a.active(id)
	if err != nil {
		return TextDocument{}, err
	}
	target, err := textPath(dir, name)
	if err != nil {
		return TextDocument{}, err
	}
	if len(content) > textLimit {
		return TextDocument{}, errLargeText
	}
	if revision == "" {
		return TextDocument{}, errChangedText
	}
	c, err := s.client.SFTP()
	if err != nil {
		return TextDocument{}, err
	}
	doc, info, err := readDocument(c, target)
	if err != nil {
		return TextDocument{}, err
	}
	if doc.Revision != revision {
		return TextDocument{}, errChangedText
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if doc.Content == content {
		return doc, nil
	}
	if _, ok := c.HasExtension("posix-rename@openssh.com"); !ok {
		return TextDocument{}, errors.New("服务器不支持安全替换文件，请先复制保留你的修改")
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return TextDocument{}, errors.New("此文件有特殊权限，无法安全替换")
	}
	raw := content
	if doc.EOL == "CRLF" {
		raw = strings.ReplaceAll(raw, "\n", "\r\n")
	}
	if doc.Encoding == "UTF-8 BOM" {
		raw = utf8Mark + raw
	}
	if len(raw) > textLimit {
		return TextDocument{}, errLargeText
	}
	data := []byte(raw)
	next, err := decodeDocument(target, data, info)
	if err != nil {
		return TextDocument{}, err
	}
	if next.Content != content {
		return TextDocument{}, errors.New("文本开头的标记或换行符无法原样保存，请检查输入")
	}
	if err := replaceText(s.ctx, c, target, info, data, revision); err != nil {
		return TextDocument{}, err
	}
	return next, nil
}

func textPath(dir, name string) (string, error) {
	if !path.IsAbs(dir) || !utf8.ValidString(dir) || strings.ContainsRune(dir, 0) ||
		name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) {
		return "", errors.New("远程文件路径无效")
	}
	return path.Join(dir, name), nil
}

func textOwner(info os.FileInfo) (uint32, uint32) {
	if stat, ok := info.Sys().(*sftp.FileStat); ok {
		return stat.UID, stat.GID
	}
	return 0, 0
}

func decodeDocument(target string, data []byte, info os.FileInfo) (TextDocument, error) {
	if !utf8.Valid(data) {
		return TextDocument{}, errTextFormat
	}
	var crlf, lf bool
	for i, b := range data {
		switch b {
		case '\t':
		case '\r':
			if i+1 >= len(data) || data[i+1] != '\n' {
				return TextDocument{}, errTextFormat
			}
		case '\n':
			if i > 0 && data[i-1] == '\r' {
				crlf = true
			} else {
				lf = true
			}
		default:
			if b < 32 || b == 127 {
				return TextDocument{}, errTextFormat
			}
		}
	}
	if crlf && lf {
		return TextDocument{}, errors.New("文件同时使用 LF 和 CRLF 换行，请下载后编辑，以免改变原有格式")
	}
	// 摘要基于原始字节，能识别时间戳和大小相同的改动。权限变化也视为冲突。
	uid, gid := textOwner(info)
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%d %d %d\x00", target, info.Mode(), uid, gid)
	hash.Write(data)
	doc := TextDocument{Revision: fmt.Sprintf("%x", hash.Sum(nil)), Encoding: "UTF-8", EOL: "LF"}
	if bytes.HasPrefix(data, []byte(utf8Mark)) {
		doc.Encoding = "UTF-8 BOM"
		data = data[len(utf8Mark):]
	}
	doc.Content = string(data)
	if crlf {
		doc.EOL = "CRLF"
		doc.Content = strings.ReplaceAll(doc.Content, "\r\n", "\n")
	}
	return doc, nil
}

func readDocument(c *sftp.Client, target string) (TextDocument, os.FileInfo, error) {
	info, err := c.Lstat(target)
	if err != nil {
		return TextDocument{}, nil, errors.New("无法读取远程文件信息，文件可能已移除或无权访问")
	}
	if !info.Mode().IsRegular() {
		return TextDocument{}, nil, errors.New("仅可编辑普通文件，不能编辑目录、符号链接或设备")
	}
	if info.Size() < 0 || info.Size() > textLimit {
		return TextDocument{}, nil, errLargeText
	}
	f, err := c.Open(target)
	if err != nil {
		return TextDocument{}, nil, errors.New("无法打开远程文件，请检查读取权限")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, textLimit+1))
	if err != nil {
		return TextDocument{}, nil, errors.New("读取远程文件失败，请检查连接后重试")
	}
	if len(data) > textLimit {
		return TextDocument{}, nil, errLargeText
	}
	if int64(len(data)) != info.Size() {
		return TextDocument{}, nil, errChangedText
	}
	doc, err := decodeDocument(target, data, info)
	return doc, info, err
}

// 同目录临时文件只在服务器端存在。写入和权限检查完成后，再做一次版本校验。
func replaceText(ctx context.Context, c *sftp.Client, target string, info os.FileInfo, data []byte, revision string) error {
	if ctx.Err() != nil {
		return errOffline
	}
	tmp := path.Join(path.Dir(target), ".yunqiao-"+rand.Text()+".part")
	dst, err := c.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return errors.New("无法创建远程临时文件，请检查目录的写入权限")
	}
	committed := false
	defer func() {
		if !committed {
			_ = dst.Close()
			_ = c.Remove(tmp)
		}
	}()
	if err := dst.Chmod(0600); err != nil {
		return errors.New("无法设置临时文件权限，已取消保存")
	}
	if n, err := dst.Write(data); err != nil || n != len(data) {
		return errors.New("远程文件写入失败，请检查可用空间和连接")
	}
	staged, err := c.Lstat(tmp)
	if err != nil {
		return errors.New("无法核验临时文件，已取消保存")
	}
	uid, gid := textOwner(info)
	if u, g := textOwner(staged); u != uid || g != gid {
		if err := dst.Chown(int(uid), int(gid)); err != nil {
			return errors.New("无法保留原文件的所有者和用户组，已取消保存")
		}
	}
	if err := dst.Chmod(info.Mode().Perm()); err != nil {
		return errors.New("无法保留原文件权限，已取消保存")
	}
	if version, ok := c.HasExtension("fsync@openssh.com"); ok && version == "1" {
		if err := dst.Sync(); err != nil {
			return errors.New("远程文件同步失败，已取消保存")
		}
	}
	if err := dst.Close(); err != nil {
		return errors.New("远程文件写入失败，已取消保存")
	}
	staged, err = c.Lstat(tmp)
	if err != nil || staged.Size() != int64(len(data)) || staged.Mode() != info.Mode() {
		return errors.New("远程临时文件的大小或权限校验失败，已取消保存")
	}
	if u, g := textOwner(staged); u != uid || g != gid {
		return errors.New("远程临时文件的所有者或用户组校验失败，已取消保存")
	}
	key := sha256.Sum256([]byte(target))
	lock := &textLocks[int(key[0])%len(textLocks)]
	lock.Lock()
	defer lock.Unlock()
	current, _, err := readDocument(c, target)
	if err != nil {
		return err
	}
	if current.Revision != revision {
		return errChangedText
	}
	if ctx.Err() != nil {
		return errOffline
	}
	if err := c.PosixRename(tmp, target); err != nil {
		return errors.New("远程文件替换失败，请重新读取文件以核实保存结果")
	}
	committed = true
	return nil
}
