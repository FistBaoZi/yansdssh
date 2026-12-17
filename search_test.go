package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRemoteFileSearch(t *testing.T) {
	c := setupController(t)
	if _, err := c.SearchFiles(sessionID, "before", "/", "txt"); !errors.Is(err, errOffline) {
		t.Fatal("不应搜索断开的连接")
	}
	s := c.connect(t)
	if _, err := c.SearchFiles(sessionID, "", "/", "txt"); err == nil {
		t.Fatal("未拒绝空请求标识")
	}
	result, err := c.SearchFiles(sessionID, "query", "/", "使用 TXT")
	if err != nil || result.Limited || result.Skipped != 0 || len(result.Entries) != 1 {
		t.Fatalf("搜索结果错误 %+v %v", result, err)
	}
	raw, err := json.Marshal(result.Entries[0])
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(raw, &entry); err != nil || entry["dir"] != "/" || entry["name"] != "使用说明.txt" || entry["isDir"] != false || entry["isLink"] != false {
		t.Fatalf("搜索结果格式错误 %s %v", raw, err)
	}
	// Keep the same request ID on the wrong tab, and vice versa. Neither
	// must be able to cancel or replace an unrelated running search.
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	c.mu.Lock()
	s.search = &fileSearch{id: "in-progress", cancel: cancel}
	c.mu.Unlock()
	c.CancelFileSearch(sessionID, "old")
	c.CancelFileSearch("other", "in-progress")
	if ctx.Err() != nil {
		t.Fatal("取消了其他搜索")
	}
	if _, err := c.SearchFiles(sessionID, "second", "/", "txt"); err == nil {
		t.Fatal("同一标签页同时运行多个搜索")
	}
	c.CancelFileSearch(sessionID, "in-progress")
	if ctx.Err() != context.Canceled {
		t.Fatal("未取消指定搜索")
	}
	c.Disconnect(sessionID)
	if _, err := c.SearchFiles(sessionID, "closed", "/", "txt"); !errors.Is(err, errOffline) {
		t.Fatal("断线后允许搜索")
	}
}
