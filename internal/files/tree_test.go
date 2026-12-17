package files

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeRoundTrip(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	src := t.TempDir()
	out := filepath.Join(t.TempDir(), "本地 记录")
	must(t, os.MkdirAll(filepath.Join(src, "中文", "空文件夹"), 0700))
	data := bytes.Repeat([]byte{0, 1, 12, 255}, 18013)
	must(t, os.WriteFile(filepath.Join(src, "中文", "文件 名"), data, 0600))
	must(t, os.WriteFile(filepath.Join(src, "a"), []byte("abc"), 0600))
	must(t, os.WriteFile(filepath.Join(src, ".空"), nil, 0600))
	want := int64(len(data)) + 3
	last := int64(-1)
	progress := func(done, total int64) {
		if total != want || done < last || done > total {
			t.Fatalf("unexpected progress %d/%d after %d", done, total, last)
		}
		last = done
	}
	must(t, UploadTree(ctx, c, src, "/目录", false, progress))
	if last != want {
		t.Fatal("incomplete upload progress", last)
	}
	last = -1
	must(t, DownloadTree(ctx, c, out, "/目录", false, progress))
	if last != want {
		t.Fatal("incomplete download progress", last)
	}
	checkContents(t, c, filepath.Join(out, "中文", "文件 名"), "/目录/中文/文件 名", data)
	checkContents(t, c, filepath.Join(out, ".空"), "/目录/.空", nil)
	checkContents(t, c, filepath.Join(out, "a"), "/目录/a", []byte("abc"))
	empty, err := os.ReadDir(filepath.Join(out, "中文", "空文件夹"))
	must(t, err)
	if len(empty) > 0 {
		t.Fatal("empty folder has unexpected contents")
	}
}

func TestTreeMergeAndConflicts(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	local := t.TempDir()
	src := filepath.Join(local, "src")
	dst := filepath.Join(local, "dst")
	must(t, os.Mkdir(src, 0700))
	must(t, os.Mkdir(dst, 0700))
	must(t, c.Mkdir("/dst"))
	putRemote(t, c, "/dst/保留", []byte("kept"))
	must(t, os.WriteFile(filepath.Join(dst, "本地"), []byte("kept"), 0600))
	must(t, os.WriteFile(filepath.Join(src, "z"), []byte("old"), 0600))
	must(t, UploadTree(ctx, c, src, "/dst", false, nil))
	must(t, DownloadTree(ctx, c, dst, "/dst", false, nil))
	must(t, os.WriteFile(filepath.Join(src, "z"), []byte("updated"), 0600))
	must(t, os.WriteFile(filepath.Join(src, "a"), nil, 0600))
	if err := UploadTree(ctx, c, src, "/dst", false, nil); !errors.Is(err, ErrExists) {
		t.Fatalf("expected upload conflict, got %v", err)
	}
	if _, err := c.Stat("/dst/a"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("upload changed destination before approval", err)
	}
	checkContents(t, c, filepath.Join(dst, "z"), "/dst/z", []byte("old"))
	must(t, UploadTree(ctx, c, src, "/dst", true, nil))
	if err := DownloadTree(ctx, c, dst, "/dst", false, nil); !errors.Is(err, ErrExists) {
		t.Fatalf("expected download conflict, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("download changed destination before approval", err)
	}
	must(t, DownloadTree(ctx, c, dst, "/dst", true, nil))
	checkContents(t, c, filepath.Join(dst, "z"), "/dst/z", []byte("updated"))
	checkContents(t, c, filepath.Join(dst, "本地"), "/dst/保留", []byte("kept"))
	must(t, os.Mkdir(filepath.Join(src, "保留"), 0700))
	if err := UploadTree(ctx, c, src, "/dst", true, nil); err == nil {
		t.Fatal("directory would overwrite a regular file")
	}
	checkContents(t, c, filepath.Join(dst, "本地"), "/dst/保留", []byte("kept"))
}

func TestTreeCancellation(t *testing.T) {
	c := testClient(t)
	src, dst := t.TempDir(), t.TempDir()
	must(t, c.Mkdir("/dir"))
	must(t, c.Mkdir("/upload"))
	data := bytes.Repeat([]byte{1, 2, 3, 4}, 100000)
	must(t, os.WriteFile(filepath.Join(src, "large"), data, 0600))
	putRemote(t, c, "/dir/large", data)
	putRemote(t, c, "/upload/large", []byte("old"))
	must(t, os.WriteFile(filepath.Join(dst, "large"), []byte("old"), 0600))
	for _, upload := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		stop := func(done, total int64) {
			if done > 0 && done < total {
				cancel()
			}
		}
		var err error
		if upload {
			err = UploadTree(ctx, c, src, "/upload", true, stop)
		} else {
			err = DownloadTree(ctx, c, dst, "/dir", true, stop)
		}
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("upload=%v cancellation returned %v", upload, err)
		}
		checkContents(t, c, filepath.Join(dst, "large"), "/upload/large", []byte("old"))
	}
}

func TestTreeRejectUnsafeWindowsNames(t *testing.T) {
	for _, name := range []string{".", "..", "..\\x", "../x", "dir\\x", "d:", "A:a", "NUL", "aux.txt", "con .txt", "LPT².log", "x.", "x ", "x\"", "a\n", "x\x00", "CONOUT$", "?", strings.Repeat("a", 256)} {
		if validTreeName(name) {
			t.Errorf("name accepted %q", name)
		}
	}
	// The in-memory SFTP server normalizes backslashes as separators on
	// Windows. Test them directly on the root path and in validTreeName.
	for _, names := range [][]string{{"A", "a"}, {"a:b"}, {"foo."}, {"test\x00.txt"}, {"AUX.txt"}} {
		c := testClient(t)
		must(t, c.Mkdir("/src"))
		for _, name := range names {
			putRemote(t, c, "/src/"+name, nil)
		}
		dst := filepath.Join(t.TempDir(), "do-not-create")
		if err := DownloadTree(t.Context(), c, dst, "/src", true, nil); err == nil {
			t.Errorf("unsafe names accepted %q", names)
		}
		if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("created destination %q (%v)", names, err)
		}
	}
}

func TestTreeRemoteLinks(t *testing.T) {
	c := testClient(t)
	must(t, c.Mkdir("/src"))
	must(t, c.Mkdir("/outside"))
	must(t, c.Symlink("/outside", "/src/link"))
	must(t, c.Symlink("/src", "/alias"))
	ctx := t.Context()
	dst := filepath.Join(t.TempDir(), "dest")
	for _, p := range []string{"/alias", "/src", "/alias/link", "/src/link/child", "/src/../outside", "/src/..\\outside"} {
		if err := DownloadTree(ctx, c, dst, p, true, nil); err == nil {
			t.Errorf("download followed %q", p)
		}
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unsafe download changed destination")
	}
	must(t, os.MkdirAll(filepath.Join(dst, "link"), 0700))
	must(t, os.WriteFile(filepath.Join(dst, "link", "test"), nil, 0600))
	for _, p := range []string{"/alias", "/src", "/alias/child"} {
		if err := UploadTree(ctx, c, dst, p, true, nil); err == nil {
			t.Errorf("upload followed %q", p)
		}
	}
	files, err := c.ReadDir("/outside")
	must(t, err)
	if len(files) > 0 {
		t.Fatal("uploaded into outside folder")
	}
}

func TestTreeLocalLinks(t *testing.T) {
	c := testClient(t)
	src, other := t.TempDir(), t.TempDir()
	if err := os.Symlink(other, filepath.Join(src, "link")); err != nil {
		t.Skip("no symlink privileges", err)
	}
	if err := UploadTree(t.Context(), c, src, "/dest", false, nil); err == nil {
		t.Fatal("uploaded from local link")
	}
	must(t, c.Mkdir("/src"))
	must(t, c.Mkdir("/src/link"))
	putRemote(t, c, "/src/link/data", nil)
	if err := DownloadTree(t.Context(), c, src, "/src", true, nil); err == nil {
		t.Fatal("followed local link")
	}
	if err := DownloadTree(t.Context(), c, filepath.Join(src, "link", "child"), "/src", true, nil); err == nil {
		t.Fatal("followed local link parent")
	}
	children, err := os.ReadDir(other)
	must(t, err)
	if len(children) > 0 {
		t.Fatal("downloaded into outside folder")
	}
}
