package files

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
)

// ErrExists lets the caller ask before retrying with overwrite=true.
var ErrExists = errors.New("目标文件已存在")
var errChanged = errors.New("传输期间源文件发生变化，请重试")

// Upload and Download always take the local path first. Copy to an exclusive
// temporary file in the destination directory before publishing the result.
func Upload(ctx context.Context, c *sftp.Client, local, remote string, overwrite bool, progress func(done, total int64)) error {
	if err := ctx.Err(); err != nil {
		return failure("无法上传", err)
	}
	src, err := os.Open(local)
	if err != nil {
		return failure("无法打开本地文件", err)
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return failure("无法读取本地文件信息", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("只能上传普通文件")
	}
	old, err := destination(c.Lstat, remote, overwrite)
	if err != nil {
		return err
	}
	if _, ok := c.HasExtension("posix-rename@openssh.com"); old != nil && !ok {
		return errors.New("服务器不支持安全覆盖，请更改文件名后再上传")
	}

	part, err := beginPart(ctx, c, local, remote, true, src, info)
	if err != nil {
		return err
	}
	defer part.release()
	tmp := part.name
	if tmp == "" {
		tmp = path.Join(path.Dir(remote), ".yunqiao-"+rand.Text()+".part")
	}
	flags := os.O_WRONLY
	if part.offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	}
	dst, err := c.OpenFile(tmp, flags)
	if err != nil {
		if part.offset == 0 {
			part.clear()
		}
		return failure("无法在远程目录创建临时文件", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = dst.Close()
			if !part.saved {
				_ = c.Remove(tmp)
			} else if part.offset == 0 {
				if pending, err := c.Lstat(tmp); err == nil && pending.Mode().IsRegular() && pending.Size() == 0 {
					if c.Remove(tmp) == nil {
						part.clear()
					}
				}
			}
		}
	}()

	// A private replacement must never be staged with broader permissions.
	// Preserve the server's default file mode on a fresh upload. If chmod is
	// unavailable on a new file, retain the old non-resumable behavior.
	var finalMode os.FileMode
	restoreMode := false
	if old != nil {
		finalMode, restoreMode = old.Mode().Perm(), true
	} else if part.saved && part.offset == 0 {
		if initial, err := c.Lstat(tmp); err == nil && initial.Mode().IsRegular() {
			finalMode, restoreMode = initial.Mode().Perm(), true
		}
	}
	if part.saved && part.offset == 0 {
		if err := dst.Chmod(0600); err != nil {
			if old != nil {
				return failure("无法保护远程临时文件权限", err)
			}
			part.clear()
			restoreMode = false
		}
	}
	if old != nil && !part.saved {
		if err := dst.Chmod(old.Mode().Perm()); err != nil {
			return failure("无法保留远程文件权限", err)
		}
		restoreMode = false
	}
	m, err := part.meter(ctx, src, dst, info.Size(), progress)
	if err != nil {
		return err
	}
	n, err := dst.ReadFromWithConcurrency(io.TeeReader(src, m), 16)
	if err := m.check("上传失败", n+part.offset, err, info, src.Stat); err != nil {
		return err
	}
	if version, ok := c.HasExtension("fsync@openssh.com"); ok && version == "1" {
		if err := dst.Sync(); err != nil {
			return failure("远程文件写入失败", err)
		}
	}
	if restoreMode && finalMode != 0600 {
		if err := dst.Chmod(finalMode); err != nil {
			return failure("无法保留远程文件权限", err)
		}
	}
	if err := dst.Close(); err != nil {
		return failure("远程文件写入失败", err)
	}
	written, err := c.Lstat(tmp)
	if err != nil {
		return failure("无法核验远程文件", err)
	}
	if !written.Mode().IsRegular() || written.Size() != info.Size() {
		return errors.New("远程文件大小不一致，上传已中止")
	}
	replace, err := canReplace(ctx, c.Lstat, remote, old)
	if err != nil {
		return err
	}
	if replace {
		err = c.PosixRename(tmp, remote)
	} else {
		// Plain SFTP rename must refuse a destination created during the copy.
		err = c.Rename(tmp, remote)
		if err != nil {
			if _, statErr := c.Lstat(remote); statErr == nil {
				return ErrExists
			}
		}
	}
	if err != nil {
		return failure("无法保存远程文件", err)
	}
	committed = true
	part.clear()
	return nil
}

func Download(ctx context.Context, c *sftp.Client, local, remote string, overwrite bool, progress func(done, total int64)) error {
	if err := ctx.Err(); err != nil {
		return failure("无法下载", err)
	}
	old, err := destination(os.Lstat, local, overwrite)
	if err != nil {
		return err
	}
	info, err := c.Stat(remote)
	if err != nil {
		return failure("无法读取远程文件信息", err)
	}
	// Check before opening. A pipe or device can block indefinitely.
	if !info.Mode().IsRegular() {
		return errors.New("只能下载普通文件")
	}
	src, err := c.Open(remote)
	if err != nil {
		return failure("无法打开远程文件", err)
	}
	defer src.Close()
	part, err := beginPart(ctx, c, local, remote, false, nil, info)
	if err != nil {
		return err
	}
	defer part.release()
	var dst *os.File
	if part.name == "" {
		dst, err = os.CreateTemp(filepath.Dir(local), ".yunqiao-*.part")
	} else {
		flags := os.O_WRONLY
		if part.offset == 0 {
			flags |= os.O_CREATE | os.O_EXCL
		}
		dst, err = os.OpenFile(part.name, flags, 0600)
	}
	if err != nil {
		if part.offset == 0 {
			part.clear()
		}
		return failure("无法在本地目录创建临时文件", err)
	}
	defer func() {
		_ = dst.Close()
		if !part.saved {
			_ = os.Remove(dst.Name())
		} else if part.offset == 0 {
			if pending, err := os.Lstat(dst.Name()); err == nil && pending.Mode().IsRegular() && pending.Size() == 0 {
				if os.Remove(dst.Name()) == nil {
					part.clear()
				}
			}
		}
	}()
	m, err := part.meter(ctx, src, dst, info.Size(), progress)
	if err != nil {
		return err
	}
	n, err := src.WriteTo(io.MultiWriter(dst, m))
	// Use STAT instead of FSTAT for servers that disallow it on open handles.
	stat := func() (os.FileInfo, error) { return c.Stat(remote) }
	if err := m.check("下载失败", n+part.offset, err, info, stat); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return failure("本地文件写入失败", err)
	}
	if err := dst.Close(); err != nil {
		return failure("本地文件写入失败", err)
	}
	written, err := os.Lstat(dst.Name())
	if err != nil || !written.Mode().IsRegular() || written.Size() != info.Size() {
		return errors.New("本地文件大小不一致，下载已中止")
	}
	replace, err := canReplace(ctx, os.Lstat, local, old)
	if err != nil {
		return err
	}
	if replace {
		err = os.Rename(dst.Name(), local)
	} else {
		err = publishNew(dst.Name(), local)
	}
	if errors.Is(err, os.ErrExist) {
		return ErrExists
	}
	if err != nil {
		return failure("无法保存本地文件", err)
	}
	part.clear()
	return nil
}

func destination(lstat func(string) (os.FileInfo, error), filename string, overwrite bool) (os.FileInfo, error) {
	info, err := lstat(filename)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, failure("无法检查目标路径", err)
	case !info.Mode().IsRegular():
		return nil, errors.New("不能覆盖文件夹、符号链接或特殊文件")
	case !overwrite:
		return nil, ErrExists
	default:
		return info, nil
	}
}

func changed(a, b os.FileInfo) bool {
	return a.Size() != b.Size() || a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime())
}

// Check again after a long transfer. If the approved destination changed,
// require a fresh confirmation. If it disappeared, publish exclusively.
func canReplace(ctx context.Context, lstat func(string) (os.FileInfo, error), name string, old os.FileInfo) (bool, error) {
	current, err := destination(lstat, name, old != nil)
	if err != nil {
		return false, err
	}
	if old != nil && current != nil && changed(old, current) {
		return false, ErrExists
	}
	if err := ctx.Err(); err != nil {
		return false, failure("无法保存文件", err)
	}
	return current != nil, nil
}

// Meter the local side of the copy. This lets the SFTP library pipeline the
// network requests in both directions, while checking cancellation per chunk.
type meter struct {
	ctx         context.Context
	report      func(done, total int64)
	done, total int64
	last        time.Time
}

func newMeter(ctx context.Context, size int64, report func(int64, int64)) *meter {
	if report != nil {
		report(0, size)
	}
	return &meter{ctx: ctx, total: size, report: report}
}

func (m *meter) Write(p []byte) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > m.total-m.done {
		return 0, errChanged
	}
	m.done += int64(len(p))
	if m.report != nil && (m.done == m.total || time.Since(m.last) >= 100*time.Millisecond) {
		m.report(m.done, m.total)
		m.last = time.Now()
	}
	return len(p), m.ctx.Err()
}

func (m *meter) check(action string, copied int64, err error, before os.FileInfo, stat func() (os.FileInfo, error)) error {
	switch {
	case m.ctx.Err() != nil:
		return failure(action, m.ctx.Err())
	case errors.Is(err, errChanged):
		return errChanged
	case err != nil:
		return failure(action, err)
	case copied != m.total || copied != m.done:
		return errChanged
	}
	after, err := stat()
	if err != nil {
		return failure("无法核验源文件", err)
	}
	if changed(before, after) {
		return errChanged
	}
	return nil
}
