package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
)

// Exercise real SFTP packets, independent of the host OS or an SSH daemon.
func testClient(t *testing.T) *sftp.Client {
	t.Helper()
	client, server := net.Pipe()
	srv := sftp.NewRequestServer(server, sftp.InMemHandler())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve()
	}()
	t.Cleanup(func() {
		_ = client.Close()
		_ = srv.Close()
		<-done
	})
	c, err := sftp.NewClientPipe(client, client)
	must(t, err)
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func putRemote(t *testing.T, c *sftp.Client, name string, data []byte) {
	t.Helper()
	f, err := c.Create(name)
	must(t, err)
	_, err = f.Write(data)
	must(t, err)
	must(t, f.Close())
}

func checkContents(t *testing.T, c *sftp.Client, local, remote string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(local)
	must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("local contents changed")
	}
	f, err := c.Open(remote)
	must(t, err)
	defer f.Close()
	got, err = io.ReadAll(f)
	must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("remote contents changed")
	}
}

func TestListAndMkdir(t *testing.T) {
	c := testClient(t)
	root, err := List(c, "")
	must(t, err)
	if root.Path != "/" || root.Entries == nil || len(root.Entries) != 0 {
		t.Fatalf("unexpected root %#v", root)
	}
	must(t, Mkdir(c, "/", "文档"))
	for _, invalid := range []string{"", " ", ".", "..", "../a", "a/b", "a\\b", "\x00"} {
		if err := Mkdir(c, "/文档", invalid); err == nil {
			t.Errorf("created invalid directory %q", invalid)
		}
	}
	if err := Mkdir(c, "/", "文档"); err == nil {
		t.Error("duplicate directory accepted")
	}
	putRemote(t, c, "/a 记录.txt", []byte("hello"))
	must(t, c.Symlink("/文档", "/入口"))
	got, err := List(c, "/文档/..")
	must(t, err)
	if got.Path != "/" || len(got.Entries) != 3 {
		t.Fatalf("unexpected list %#v", got)
	}
	link, dir, file := got.Entries[0], got.Entries[1], got.Entries[2]
	if !link.IsDir || !link.IsLink || !dir.IsDir || dir.IsLink || file.IsDir || file.Size != 5 || file.Name != "a 记录.txt" {
		t.Fatalf("unexpected entries %#v", got.Entries)
	}
}

func TestTransfer(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"small", []byte("第一行\n第二行\n")},
		{"large", bytes.Repeat([]byte{0, 255, 17, 3, 27, 10}, 200001)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			ctx := t.Context()
			dir := t.TempDir()
			local := filepath.Join(dir, "原始 数据")
			out := filepath.Join(dir, "下载 数据")
			const remote = "/文件.bin"
			must(t, os.WriteFile(local, tc.data, 0600))
			last := int64(-1)
			report := func(done, total int64) {
				if total != int64(len(tc.data)) || done < last || done > total {
					t.Errorf("invalid progress %d/%d after %d", done, total, last)
				}
				last = done
			}
			must(t, Upload(ctx, c, local, remote, false, report))
			if last != int64(len(tc.data)) {
				t.Fatalf("incomplete upload progress %d", last)
			}
			last = -1
			must(t, Download(ctx, c, out, remote, false, report))
			if last != int64(len(tc.data)) {
				t.Fatalf("incomplete download progress %d", last)
			}
			checkContents(t, c, out, remote, tc.data)

			updated := []byte("替换内容")
			must(t, os.WriteFile(local, updated, 0600))
			if err := Upload(ctx, c, local, remote, false, nil); !errors.Is(err, ErrExists) {
				t.Fatalf("expected upload conflict, got %v", err)
			}
			checkContents(t, c, out, remote, tc.data)
			must(t, Upload(ctx, c, local, remote, true, nil))
			if err := Download(ctx, c, out, remote, false, nil); !errors.Is(err, ErrExists) {
				t.Fatalf("expected download conflict, got %v", err)
			}
			must(t, Download(ctx, c, out, remote, true, nil))
			checkContents(t, c, out, remote, updated)
		})
	}
}

func TestCancelPreservesOriginal(t *testing.T) {
	c := testClient(t)
	dir := t.TempDir()
	local := filepath.Join(dir, "文档")
	original := []byte("原件")
	large := bytes.Repeat([]byte("新内容"), 10000)
	must(t, os.WriteFile(local, original, 0600))
	putRemote(t, c, "/原件", original)
	source := filepath.Join(dir, "新文件")
	must(t, os.WriteFile(source, large, 0600))
	putRemote(t, c, "/新文件", large)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stop := func(done, total int64) {
		if done > 0 {
			cancel()
		}
	}
	if err := Upload(ctx, c, source, "/原件", true, stop); !errors.Is(err, context.Canceled) {
		t.Fatalf("upload returned %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	if err := Download(ctx, c, local, "/新文件", true, stop); !errors.Is(err, context.Canceled) {
		t.Fatalf("download returned %v", err)
	}
	checkContents(t, c, local, "/原件", original)
	remoteList, err := List(c, "")
	must(t, err)
	localList, err := os.ReadDir(dir)
	must(t, err)
	if len(localList) != 2 || len(remoteList.Entries) != 2 {
		t.Fatalf("leftover temp files: %v %v", localList, remoteList)
	}
}

func TestConcurrentDestinationCreation(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
	data, other := []byte("payload"), []byte("another writer")
	must(t, os.WriteFile(in, data, 0600))
	putRemote(t, c, "/in", data)
	err := Upload(ctx, c, in, "/out", false, func(done, total int64) {
		if done == 0 {
			putRemote(t, c, "/out", other)
		}
	})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("upload returned %v", err)
	}
	err = Download(ctx, c, out, "/in", false, func(done, total int64) {
		if done == 0 {
			must(t, os.WriteFile(out, other, 0600))
		}
	})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("download returned %v", err)
	}
	checkContents(t, c, out, "/out", other)
}

func TestFilesChangedDuringTransfer(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
	data, old, newer := []byte("original source"), []byte("previous"), []byte("newer contents")
	must(t, os.WriteFile(in, data, 0600))
	must(t, os.WriteFile(out, old, 0600))
	putRemote(t, c, "/in", data)
	putRemote(t, c, "/out", old)

	err := Upload(ctx, c, in, "/out", true, func(done, total int64) {
		if done == 0 {
			must(t, os.Truncate(in, 0))
		}
	})
	if !errors.Is(err, errChanged) {
		t.Fatalf("upload returned %v", err)
	}
	err = Download(ctx, c, out, "/in", true, func(done, total int64) {
		if done == 0 {
			putRemote(t, c, "/in", newer)
		}
	})
	if !errors.Is(err, errChanged) {
		t.Fatalf("download returned %v", err)
	}
	checkContents(t, c, out, "/out", old)

	err = Upload(ctx, c, in, "/out", true, func(done, total int64) {
		if done == 0 {
			putRemote(t, c, "/out", newer)
		}
	})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("upload returned %v", err)
	}
	err = Download(ctx, c, out, "/in", true, func(done, total int64) {
		if done == 0 {
			must(t, os.WriteFile(out, newer, 0600))
		}
	})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("download returned %v", err)
	}
	checkContents(t, c, out, "/out", newer)
}
