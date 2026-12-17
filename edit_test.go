package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

func editFixture(t *testing.T) (*controllerTest, *sftp.Client) {
	t.Helper()
	ctrl := setupController(t)
	client, err := ctrl.connect(t).client.SFTP()
	if err != nil {
		t.Fatal(err)
	}
	return ctrl, client
}

func editPut(t *testing.T, c *sftp.Client, name, data string) {
	t.Helper()
	f, err := c.Create("/文档/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func editBytes(t *testing.T, c *sftp.Client, name string) string {
	t.Helper()
	f, err := c.Open("/文档/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRemoteTextRoundTrip(t *testing.T) {
	a, c := editFixture(t)
	cases := []struct{ name, before, encoding, eol, after string }{
		{"文档.txt", "第一行\n原文\n", "UTF-8", "LF", "第一行\n更新 👋\n"},
		{"脚本.sh", "\ufeff第一行\n原文\n", "UTF-8 BOM", "LF", "\ufeff第一行\n更新 👋\n"},
		{"记录.txt", "第一行\r\n原文\r\n", "UTF-8", "CRLF", "第一行\r\n更新 👋\r\n"},
		{"设置.ini", "\ufeff第一行\r\n原文\r\n", "UTF-8 BOM", "CRLF", "\ufeff第一行\r\n更新 👋\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			editPut(t, c, tc.name, tc.before)
			before, err := c.Lstat("/文档/" + tc.name)
			if err != nil {
				t.Fatal(err)
			}
			old, err := a.ReadText(sessionID, "/文档", tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if old.Content != "第一行\n原文\n" || old.Encoding != tc.encoding || old.EOL != tc.eol || old.Revision == "" {
				t.Fatalf("格式错误 %+v", old)
			}
			next, err := a.SaveText(sessionID, "/文档", tc.name, "第一行\n更新 👋\n", old.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if raw := editBytes(t, c, tc.name); raw != tc.after {
				t.Fatalf("保存后内容错误 %q", raw)
			}
			after, err := c.Lstat("/文档/" + tc.name)
			if err != nil || before.Mode() != after.Mode() {
				t.Fatalf("权限发生变化 %v", err)
			}
			reloaded, err := a.ReadText(sessionID, "/文档", tc.name)
			if err != nil || next != reloaded || next.Revision == old.Revision {
				t.Fatalf("保存后版本错误 %+v %v", reloaded, err)
			}
			if _, err := a.SaveText(sessionID, "/文档", tc.name, "", next.Revision); err != nil {
				t.Fatal(err)
			}
			expected := ""
			if tc.encoding == "UTF-8 BOM" {
				expected = utf8Mark
			}
			if raw := editBytes(t, c, tc.name); raw != expected {
				t.Fatalf("清空后内容错误 %q", raw)
			}
		})
	}
}

func TestRemoteTextRefusesUnsafeInput(t *testing.T) {
	a, c := editFixture(t)
	editPut(t, c, "原文件", "hello")
	editPut(t, c, "空文件", "")
	editPut(t, c, "二进制", "a\x00b")
	editPut(t, c, "编码", "\x81\xf9")
	editPut(t, c, "混合", "a\nb\r\n")
	if err := c.Symlink("/文档/原文件", "/文档/链接"); err != nil {
		t.Fatal(err)
	}
	f, err := c.Create("/文档/超大")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(textLimit + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "..", "../使用说明.txt", "二进制", "编码", "链接", "混合", "超大"} {
		if _, err := a.ReadText(sessionID, "/文档", bad); err == nil {
			t.Errorf("错误接受 %q", bad)
		}
	}
	empty, err := a.ReadText(sessionID, "/文档", "空文件")
	if err != nil || empty.Content != "" || empty.Revision == "" {
		t.Fatalf("空文件读取错误 %+v %v", empty, err)
	}
	doc, err := a.ReadText(sessionID, "/文档", "原文件")
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"\x00", strings.Repeat("x", textLimit+1)} {
		if _, err := a.SaveText(sessionID, "/文档", "原文件", data, doc.Revision); err == nil {
			t.Fatal("错误接受无效文本")
		}
	}
	if raw := editBytes(t, c, "原文件"); raw != "hello" {
		t.Fatal("原始文件被修改")
	}
}

func TestRemoteTextConflicts(t *testing.T) {
	a, c := editFixture(t)
	editPut(t, c, "冲突", "old")
	doc, err := a.ReadText(sessionID, "/文档", "冲突")
	if err != nil {
		t.Fatal(err)
	}
	editPut(t, c, "冲突", "new")
	if _, err := a.SaveText(sessionID, "/文档", "冲突", "覆盖", doc.Revision); !errors.Is(err, errChangedText) {
		t.Fatalf("没有检测到同大小内容变化 %v", err)
	}
	if raw := editBytes(t, c, "冲突"); raw != "new" {
		t.Fatal("外部修改被覆盖")
	}
	doc, err = a.ReadText(sessionID, "/文档", "冲突")
	if err != nil {
		t.Fatal(err)
	}
	responses := make(chan error, 2)
	for _, input := range []string{"版本一", "版本二"} {
		go func() {
			_, err := a.SaveText(sessionID, "/文档", "冲突", input, doc.Revision)
			responses <- err
		}()
	}
	first, second := receive(t, responses), receive(t, responses)
	if (first != nil || !errors.Is(second, errChangedText)) && (second != nil || !errors.Is(first, errChangedText)) {
		t.Fatalf("并发版本冲突检测失败 %v %v", first, second)
	}
	entries, err := c.ReadDir("/文档")
	if err != nil || len(entries) != 1 || entries[0].Name() != "冲突" {
		t.Fatalf("保存后残留临时文件 %v %v", entries, err)
	}
}
