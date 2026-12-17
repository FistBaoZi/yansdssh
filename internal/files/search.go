package files

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

const (
	searchResultLimit = 300
	searchDirLimit    = 200
	searchPathLimit   = 4096
)

type SearchEntry struct {
	Entry
	Dir string `json:"dir"`
}

type SearchResult struct {
	Entries []SearchEntry `json:"entries"`
	Skipped int           `json:"skipped"`
	Limited bool          `json:"limited"`
}

func searchNameValid(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\") &&
		utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func searchNameMatches(name string, words []string) bool {
	lower := strings.ToLower(name)
	for _, word := range words {
		if !strings.Contains(lower, word) {
			return false
		}
	}
	return true
}

// Search reports append-only snapshots so the UI can keep partial results
// on timeout even if a shared SFTP channel is waiting for an LSTAT or CLOSE.
// The caller must treat published entries as read-only.
func Search(ctx context.Context, c *sftp.Client, root, query string, publish func(SearchResult)) error {
	if len(root) > searchPathLimit || !path.IsAbs(root) || path.Clean(root) != root ||
		!utf8.ValidString(root) || strings.ContainsRune(root, '\\') || strings.IndexFunc(root, unicode.IsControl) >= 0 {
		return errors.New("请先打开有效的远程目录")
	}
	if len(query) > 1024 || !utf8.ValidString(query) {
		return errors.New("请缩短搜索关键词后重试")
	}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return errors.New("请输入文件名关键词")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkParents(ctx, root, path.Dir, c.Lstat); err != nil {
		return err
	}

	result := SearchResult{Entries: make([]SearchEntry, 0, searchResultLimit)}
	// Breadth first: finish the current directory even if it has too many
	// subdirectories. Each queued path counts towards the directory limit.
	dirs := []string{root}
	for i := 0; i < len(dirs); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := dirs[i]
		// Some servers report the target's mode in READDIR. Recheck before
		// opening a queued directory, without following its final component.
		info, err := c.Lstat(dir)
		if err == nil && info.Mode().Type() != os.ModeDir {
			err = errors.New("只能搜索普通文件夹，请避开链接")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var children []os.FileInfo
		if err == nil {
			children, err = c.ReadDirContext(ctx, dir)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if i == 0 {
				return failure("无法搜索此远程目录", err)
			}
			result.Skipped++
			publish(result)
			continue
		}
		for _, fi := range children {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := fi.Name()
			kind := fi.Mode().Type()
			if (kind != os.ModeDir && kind != 0) || !searchNameValid(name) {
				continue
			}
			if len(dir)+len(name)+1 > searchPathLimit {
				result.Limited = true
				continue
			}
			if kind == os.ModeDir {
				if len(dirs) < searchDirLimit {
					dirs = append(dirs, path.Join(dir, name))
				} else {
					result.Limited = true
				}
			}
			if !searchNameMatches(name, words) {
				continue
			}
			result.Entries = append(result.Entries, SearchEntry{
				Entry: Entry{Name: name, IsDir: fi.IsDir(), Size: fi.Size(), Modified: fi.ModTime().Unix(), Mode: fi.Mode().String()},
				Dir:   dir,
			})
			if len(result.Entries) == searchResultLimit {
				result.Limited = true
				publish(result)
				return nil
			}
		}
		publish(result)
	}
	return nil
}
