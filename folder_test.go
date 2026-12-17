package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFolderDropAndEditAndDownload(t *testing.T) {
	c := setupController(t)
	s := c.connect(t)
	base := t.TempDir()
	local := filepath.Join(base, "资料")
	if err := os.MkdirAll(filepath.Join(local, "空文件夹"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "备注.txt"), []byte("旧内容\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	waitJob := func(upload bool, want string) {
		t.Helper()
		for {
			event := receive(t, c.updates)
			if !event.Folder || event.Upload != upload || event.Remote != "/资料" {
				t.Fatalf("错误的传输事件 %+v", event)
			}
			if event.State == "waiting" || event.State == "running" {
				continue
			}
			if event.State != want || want == "success" && event.Done != event.Total {
				t.Fatalf("意外传输结果 %+v", event)
			}
			return
		}
	}
	upload := func() {
		t.Helper()
		if err := c.UploadDrop(sessionID, "/", []string{local}); err != nil {
			t.Fatal(err)
		}
	}
	upload()
	waitJob(true, "success")
	doc, err := c.ReadText(sessionID, "/资料", "备注.txt")
	if err != nil || doc.Content != "旧内容\n" {
		t.Fatalf("无法读取上传的文本 %v", err)
	}
	if _, err = c.SaveText(sessionID, "/资料", "备注.txt", "新内容\n", doc.Revision); err != nil {
		t.Fatal(err)
	}
	upload()
	q := receive(t, c.asks)
	if q["kind"] != "overwrite" {
		t.Fatal("合并同名目录时应提示覆盖")
	}
	c.Decide(q["id"], false)
	waitJob(true, "cancelled")
	dest := filepath.Join(base, "下载副本")
	c.enqueue(s, Transfer{Session: sessionID, Remote: "/资料", Local: dest, Folder: true})
	waitJob(false, "success")
	if data, err := os.ReadFile(filepath.Join(dest, "备注.txt")); err != nil || string(data) != "新内容\r\n" {
		t.Fatalf("下载内容不符 %v %q", err, data)
	}
	if info, err := os.Stat(filepath.Join(dest, "空文件夹")); err != nil || !info.IsDir() {
		t.Fatal("空目录丢失")
	}
}
