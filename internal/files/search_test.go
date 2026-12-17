package files

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSearchSFTP(t *testing.T) {
	c := testClient(t)
	for _, dir := range []string{"/公开", "/公开/Log 文件夹", "/公开/其他", "/别处"} {
		must(t, c.Mkdir(dir))
	}
	for _, name := range []string{"/公开/日记.LOG", "/公开/Log 文件夹/日记.LOG", "/公开/其他/日记.log.txt", "/公开/其他/日记.txt", "/别处/日记.LOG"} {
		putRemote(t, c, name, []byte("日记.LOG"))
	}
	must(t, c.Symlink("/别处", "/公开/目录入口"))
	must(t, c.Symlink("/别处/日记.LOG", "/公开/日记-外部.log"))
	must(t, c.Symlink("/公开", "/公开/循环"))
	var result SearchResult
	save := func(r SearchResult) { result = r }
	must(t, Search(t.Context(), c, "/公开", " log  日记 ", save))
	if result.Limited || result.Skipped != 0 || len(result.Entries) != 3 {
		t.Fatalf("匹配结果错误 %+v", result)
	}
	for i, dir := range []string{"/公开", "/公开/Log 文件夹", "/公开/其他"} {
		item := result.Entries[i]
		if item.Dir != dir || item.IsDir || item.IsLink || item.Size != int64(len("日记.LOG")) {
			t.Errorf("文件类型或父目录不符 %+v", item)
		}
	}
	must(t, Search(t.Context(), c, "/公开", "文件夹", save))
	if len(result.Entries) != 1 || !result.Entries[0].IsDir || result.Entries[0].Name != "Log 文件夹" {
		t.Fatalf("未返回匹配文件夹 %+v", result)
	}
	must(t, Search(t.Context(), c, "/公开", "不存在的关键词", save))
	if result.Entries == nil || len(result.Entries) != 0 || result.Limited {
		t.Fatal("无结果应返回空列表")
	}
	for _, root := range []string{"", "相对目录", "/公开/../别处", "/缺失", "/公开/目录入口", "/公开/循环/其他", "/公开/日记.LOG"} {
		if err := Search(t.Context(), c, root, "log", save); err == nil {
			t.Errorf("错误接受根目录 %q", root)
		}
	}
	for _, query := range []string{"", "  ", strings.Repeat("z", 1025)} {
		if err := Search(t.Context(), c, "/", query, save); err == nil {
			t.Error("接受无效关键词")
		}
	}
	for _, bad := range []string{"", ".", "..", "../file", "a/b", "a\\b", "abc\x00", "abc\n", "\xff"} {
		if searchNameValid(bad) {
			t.Errorf("未拒绝非法名称 %q", bad)
		}
	}
}

func TestSearchBoundsAndCancellation(t *testing.T) {
	c := testClient(t)
	must(t, c.Mkdir("/files"))
	must(t, c.Mkdir("/dirs"))
	for i := 0; i <= searchResultLimit; i++ {
		putRemote(t, c, fmt.Sprintf("/files/test%03d", i), nil)
	}
	for i := 0; i < searchDirLimit; i++ {
		must(t, c.Mkdir(fmt.Sprintf("/dirs/sub%03d", i)))
	}
	var result SearchResult
	save := func(r SearchResult) { result = r }
	must(t, Search(t.Context(), c, "/files", "test", save))
	if !result.Limited || len(result.Entries) != searchResultLimit {
		t.Fatalf("未限制结果数 %v", len(result.Entries))
	}
	must(t, Search(t.Context(), c, "/dirs", "none", save))
	if !result.Limited || len(result.Entries) != 0 || result.Skipped != 0 {
		t.Fatalf("未限制目录数 %+v", result)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	err := Search(ctx, c, "/dirs", "sub", func(r SearchResult) { stop() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("未响应搜索取消 %v", err)
	}
	must(t, Search(t.Context(), c, "/files", "test123", save))
	if result.Limited || len(result.Entries) != 1 {
		t.Fatal("搜索取消后不能重新使用 SFTP 连接")
	}
}

func TestSearchUnavailableChild(t *testing.T) {
	c := testClient(t)
	must(t, c.Mkdir("/临时目录"))
	must(t, c.Mkdir("/文档"))
	putRemote(t, c, "/文档/readme", nil)
	var result SearchResult
	must(t, Search(t.Context(), c, "/", "readme", func(r SearchResult) {
		result = r
		if r.Skipped == 0 && len(r.Entries) == 0 {
			must(t, c.RemoveDirectory("/临时目录"))
		}
	}))
	if result.Skipped != 1 || len(result.Entries) != 1 || result.Entries[0].Name != "readme" {
		t.Fatalf("目录不可读时未跳过 %+v", result)
	}
}
