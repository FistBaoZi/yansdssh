package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
)

func TestResumeInterruptedFiles(t *testing.T) {
	for _, upload := range []bool{false, true} {
		for _, tree := range []bool{false, true} {
			name := "download"
			if upload {
				name = "upload"
			}
			if tree {
				name += "-tree"
			}
			t.Run(name, func(t *testing.T) {
				c := testClient(t)
				index := t.TempDir()
				local := filepath.Join(t.TempDir(), "项目")
				remote := "/项目"
				must(t, c.Mkdir(remote))
				must(t, os.Mkdir(local, 0700))
				const filename = "大文件.bin"
				src, dst := filepath.Join(local, filename), remote+"/"+filename
				data := bytes.Repeat([]byte("abcdefghijklmn"), 200000)
				old := []byte("previous")
				var op = Download
				if upload {
					op = Upload
					must(t, os.WriteFile(src, data, 0600))
					putRemote(t, c, dst, old)
				} else {
					putRemote(t, c, dst, data)
					must(t, os.WriteFile(src, old, 0600))
				}
				if tree {
					if upload {
						op = UploadTree
					} else {
						op = DownloadTree
					}
				} else {
					local = src
					remote = dst
				}
				var used int64
				report := func(n int64) { used += n }
				start, cancel := context.WithCancel(WithResume(t.Context(), index, "endpoint", nil, report))
				defer cancel()
				err := op(start, c, local, remote, true, func(n, total int64) {
					if n > 0 {
						cancel()
					}
				})
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("未取消传输 %v", err)
				}
				if used != 0 {
					t.Fatal("首次传输误报续传")
				}
				if upload {
					f, err := c.Open(dst)
					must(t, err)
					stat, err := f.Stat()
					must(t, err)
					must(t, f.Close())
					if stat.Size() != int64(len(old)) {
						t.Fatal("取消上传改写原文件")
					}
				} else if actual, err := os.ReadFile(src); err != nil || !bytes.Equal(actual, old) {
					t.Fatal("取消下载改写原文件")
				}
				items, err := os.ReadDir(index)
				must(t, err)
				if len(items) != 1 {
					t.Fatalf("中断后索引异常 %v", items)
				}
				payload, err := os.ReadFile(filepath.Join(index, items[0].Name()))
				must(t, err)
				if len(payload) != 16 || len(items[0].Name()) != 64 {
					t.Fatal("索引包含路径等意外信息")
				}
				ctx := WithResume(t.Context(), index, "endpoint", nil, report)
				if err := op(ctx, c, local, remote, false, nil); !errors.Is(err, ErrExists) {
					t.Fatalf("未确认覆盖 %v", err)
				}
				var last int64
				must(t, op(ctx, c, local, remote, true, func(n, total int64) {
					if n > total || n < last {
						t.Fatal("进度倒退或超过总量")
					}
					last = n
				}))
				if last != int64(len(data)) || used <= 0 || used >= last {
					t.Fatalf("未正常恢复断点进度 %d/%d", used, last)
				}
				checkContents(t, c, src, dst, data)
				items, err = os.ReadDir(index)
				must(t, err)
				if len(items) != 0 {
					t.Fatal("成功后未移除索引")
				}
				items, err = os.ReadDir(filepath.Dir(src))
				must(t, err)
				if len(items) != 1 {
					t.Fatal("成功后未移除本地临时文件")
				}
				files, err := c.ReadDir("/项目")
				must(t, err)
				if len(files) != 1 {
					t.Fatal("成功后未移除远程临时文件")
				}
			})
		}
	}
}

func TestResumeRejectsMismatchedPrefix(t *testing.T) {
	for _, upload := range []bool{false, true} {
		c := testClient(t)
		dir := t.TempDir()
		local := filepath.Join(dir, "文件")
		remote := "/目标"
		data := bytes.Repeat([]byte("fixture"), 100000)
		op := Download
		if upload {
			op = Upload
			must(t, os.WriteFile(local, data, 0600))
		} else {
			putRemote(t, c, remote, data)
		}
		ctx := WithResume(t.Context(), t.TempDir(), "host-1", nil, func(int64) { t.Fatal("不应复用已被改写的数据") })
		start, cancel := context.WithCancel(ctx)
		err := op(start, c, local, remote, false, func(done, total int64) {
			if done > 0 {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		data[0] = '*'
		if upload {
			must(t, os.WriteFile(local, data, 0600))
		} else {
			putRemote(t, c, remote, data)
		}
		must(t, op(ctx, c, local, remote, false, nil))
		checkContents(t, c, local, remote, data)
	}
}
func TestResumeEndpointAndDigest(t *testing.T) {
	c := testClient(t)
	dir := t.TempDir()
	index := t.TempDir()
	data := bytes.Repeat([]byte("data"), 100000)
	putRemote(t, c, "/data", data)
	local := filepath.Join(dir, "out")
	for _, host := range []string{"a", "b"} {
		start, cancel := context.WithCancel(WithResume(t.Context(), index, host, nil, func(int64) { t.Fatal("跨服务器使用了断点") }))
		err := Download(start, c, local, "/data", false, func(done, total int64) {
			if done == total {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	var digestBytes, reused int64
	ctx := WithResume(t.Context(), index, "a", func(ctx context.Context, name string, n int64) ([32]byte, bool) {
		if name != "/data" {
			t.Fatalf("核验错误目标 %q", name)
		}
		digestBytes = n
		return sha256.Sum256(data[:n]), true
	}, func(n int64) { reused = n })
	must(t, Download(ctx, c, local, "/data", false, nil))
	if reused <= 0 || reused != digestBytes {
		t.Fatal("未正确复用散列匹配的数据")
	}
	checkContents(t, c, local, "/data", data)
}
func TestResumeTreeKeepsMatchingFiles(t *testing.T) {
	c := testClient(t)
	root := t.TempDir()
	must(t, c.Mkdir("/project"))
	data := []byte("identical")
	local := filepath.Join(root, "file.dat")
	must(t, os.WriteFile(local, data, 0600))
	putRemote(t, c, "/project/file.dat", data)
	for _, op := range []func(context.Context, *sftp.Client, string, string, bool, func(int64, int64)) error{UploadTree, DownloadTree} {
		var used int64
		ctx := WithResume(t.Context(), t.TempDir(), "endpoint", nil, func(n int64) { used += n })
		must(t, op(ctx, c, root, "/project", true, nil))
		if used != int64(len(data)) {
			t.Fatal("未跳过已完成的文件")
		}
		checkContents(t, c, local, "/project/file.dat", data)
	}
}
