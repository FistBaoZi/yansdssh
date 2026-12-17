package files

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

// UploadTree and DownloadTree take the full source and destination folder paths.
// Scan before writing so an overwrite prompt never follows a partial transfer.
// After that each file commits independently, including when merging folders.
func UploadTree(ctx context.Context, c *sftp.Client, local, remote string, overwrite bool, progress func(done, total int64)) error {
	return copyTree(ctx, c, local, remote, true, overwrite, progress)
}

func DownloadTree(ctx context.Context, c *sftp.Client, local, remote string, overwrite bool, progress func(done, total int64)) error {
	return copyTree(ctx, c, local, remote, false, overwrite, progress)
}

type treeItem struct {
	local, remote  string
	source, target os.FileInfo
}

type treePlan struct {
	c                 *sftp.Client
	upload, overwrite bool
	items             []treeItem
	total             int64
}

func copyTree(ctx context.Context, c *sftp.Client, local, remote string, upload, overwrite bool, progress func(int64, int64)) error {
	if err := ctx.Err(); err != nil {
		return failure("无法传输文件夹", err)
	}
	if !filepath.IsAbs(local) || filepath.Clean(local) != local || filepath.Dir(local) == local ||
		!path.IsAbs(remote) || path.Clean(remote) != remote || remote == "/" || strings.ContainsAny(remote, "\\\x00") || !utf8.ValidString(remote) {
		return errors.New("文件夹路径无效，请选择完整的本地和远程目录路径")
	}
	if !validTreeName(filepath.Base(local)) {
		return errors.New("本地文件夹名称无效")
	}
	plan := treePlan{c: c, upload: upload, overwrite: overwrite}
	if err := checkParents(ctx, local, filepath.Dir, os.Lstat); err != nil {
		return err
	}
	if err := checkParents(ctx, remote, path.Dir, c.Lstat); err != nil {
		return err
	}
	if err := plan.scan(ctx, local, remote, true, true); err != nil {
		return err
	}
	return plan.run(ctx, progress)
}

func checkParents(ctx context.Context, name string, dir func(string) string, lstat func(string) (os.FileInfo, error)) error {
	parent := dir(name)
	if parent == name {
		return nil
	}
	if err := checkParents(ctx, parent, dir, lstat); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return failure("无法检查目录", err)
	}
	info, err := lstat(parent)
	if err != nil {
		return failure("无法检查上级文件夹「"+parent+"」", err)
	}
	if info.Mode().Type() != os.ModeDir {
		return fmt.Errorf("上级路径「%s」不是普通文件夹，请避开链接或重解析点", parent)
	}
	return nil
}

// Reject names that could escape the chosen folder or alias other Windows files,
// including alternate data streams and device aliases with an extension.
func validTreeName(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "<>:\"/\\|?*") ||
		strings.TrimRight(name, ". ") != name || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
		!filepath.IsLocal(name) {
		return false
	}
	n := 0
	for _, r := range name {
		n += utf16.RuneLen(r)
		if n > 255 {
			return false
		}
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		if d, size := utf8.DecodeRuneInString(base[3:]); len(base) == 3+size && strings.ContainsRune("123456789¹²³", d) {
			return false
		}
	}
	return true
}

func (p *treePlan) endpoints(local, remote string) (src, dst string, statSrc, statDst func(string) (os.FileInfo, error)) {
	if p.upload {
		return local, remote, os.Lstat, p.c.Lstat
	}
	return remote, local, p.c.Lstat, os.Lstat
}

// scan uses Lstat on both sides. In particular, IsDir alone is insufficient for
// Windows reparse points, and READDIR attributes may describe a symlink target.
func (p *treePlan) scan(ctx context.Context, local, remote string, root, parentExists bool) error {
	if err := ctx.Err(); err != nil {
		return failure("无法扫描目录", err)
	}
	src, dst, statSrc, statDst := p.endpoints(local, remote)
	source, err := statSrc(src)
	if err != nil {
		return failure("无法检查源路径「"+src+"」", err)
	}
	kind := source.Mode().Type()
	if kind != os.ModeDir && !source.Mode().IsRegular() {
		return fmt.Errorf("「%s」是链接、重解析点或特殊文件，无法传输此文件夹", src)
	}
	if root && !source.IsDir() {
		return errors.New("请选择普通文件夹")
	}
	var target os.FileInfo
	if parentExists {
		target, err = statDst(dst)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return failure("无法检查目标路径「"+dst+"」", err)
		}
		if target != nil {
			if target.Mode().Type() != kind {
				return fmt.Errorf("「%s」与源类型不同或是链接，请更改目标名称", dst)
			}
			if !source.IsDir() {
				if !p.overwrite {
					return ErrExists
				}
				if _, ok := p.c.HasExtension("posix-rename@openssh.com"); p.upload && !ok {
					return errors.New("服务器不支持安全覆盖，请更改文件名后再上传")
				}
			}
		}
	}
	p.items = append(p.items, treeItem{local, remote, source, target})
	if !source.IsDir() {
		if source.Size() < 0 || source.Size() > math.MaxInt64-p.total {
			return errors.New("文件夹内的文件大小无效")
		}
		p.total += source.Size()
		return nil
	}
	var names []string
	if p.upload {
		entries, err := os.ReadDir(local)
		if err != nil {
			return failure("无法读取本地文件夹「"+local+"」", err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
	} else {
		entries, err := p.c.ReadDirContext(ctx, remote)
		if err != nil {
			return failure("无法读取远程文件夹「"+remote+"」", err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
	}
	seen := make(map[string]string, len(names))
	for _, name := range names {
		if partialName(name) {
			continue
		}
		if !validTreeName(name) {
			return fmt.Errorf("文件名 %q 无法在 Windows 中使用，请先重命名", name)
		}
		key := strings.ToUpper(name)
		if prev, found := seen[key]; found {
			return fmt.Errorf("「%s」和「%s」在 Windows 中重名，请先重命名", prev, name)
		}
		seen[key] = name
		if err := p.scan(ctx, filepath.Join(local, name), path.Join(remote, name), false, target != nil); err != nil {
			return err
		}
	}
	return nil
}

func (p *treePlan) run(ctx context.Context, progress func(int64, int64)) error {
	var completed, reported int64
	var last time.Time
	if progress != nil {
		progress(0, p.total)
	}
	transfer := Download
	if p.upload {
		transfer = Upload
	}
	for _, item := range p.items {
		if err := ctx.Err(); err != nil {
			return failure("无法传输文件夹", err)
		}
		src, dst, statSrc, statDst := p.endpoints(item.local, item.remote)
		// Recheck after scanning and user-visible progress. Only overwrite files
		// that already existed during the approved scan.
		if err := checkParents(ctx, item.local, filepath.Dir, os.Lstat); err != nil {
			return err
		}
		if err := checkParents(ctx, item.remote, path.Dir, p.c.Lstat); err != nil {
			return err
		}
		source, err := statSrc(src)
		if err != nil {
			return failure("无法重新检查「"+src+"」", err)
		}
		if source.Mode().Type() != item.source.Mode().Type() || (!source.IsDir() && changed(source, item.source)) {
			return errChanged
		}
		if item.target != nil {
			target, err := statDst(dst)
			if err != nil {
				return failure("无法重新检查「"+dst+"」", err)
			}
			if target.Mode().Type() != item.target.Mode().Type() || (!target.IsDir() && changed(target, item.target)) {
				return fmt.Errorf("目标「%s」在扫描后发生变化，请重试", dst)
			}
		}
		if source.IsDir() {
			if item.target == nil {
				if p.upload {
					err = p.c.Mkdir(dst)
				} else {
					err = os.Mkdir(dst, 0700)
				}
				if err != nil {
					return failure("无法创建文件夹「"+dst+"」", err)
				}
			}
			continue
		}
		report := func(done, total int64) {
			if progress == nil || total != source.Size() || done == 0 {
				return
			}
			if completed+done > reported && (completed+done == p.total || time.Since(last) >= 100*time.Millisecond) {
				reported = completed + done
				last = time.Now()
				progress(reported, p.total)
			}
		}
		if item.target != nil && source.Size() == item.target.Size() && source.Size() > 0 {
			// A prior attempt may have committed complete files before being
			// interrupted. Reuse only byte-identical files after merge approval.
			if policy, ok := ctx.Value(resumeKey{}).(resumePolicy); ok {
				part := checkpoint{policy: policy}
				same, err := part.verify(ctx, p.c, item.local, item.remote, false, nil, source.Size())
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err == nil && same {
					latest, err := statSrc(src)
					if err != nil || changed(source, latest) {
						return errChanged
					}
					now, err := statDst(dst)
					if err != nil || changed(item.target, now) {
						return ErrExists
					}
					if policy.reused != nil {
						policy.reused(source.Size())
					}
					report(source.Size(), source.Size())
					completed += source.Size()
					continue
				}
			}
		}
		if err := transfer(ctx, p.c, item.local, item.remote, item.target != nil, report); err != nil {
			return fmt.Errorf("传输「%s」失败，%w", src, err)
		}
		completed += source.Size()
	}
	return nil
}
