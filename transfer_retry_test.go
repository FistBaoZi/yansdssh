package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRetryTransferBoundToVerifiedHost(t *testing.T) {
	c := setupController(t)
	s := c.connect(t)
	target := filepath.Join(t.TempDir(), "test.txt")
	task := Transfer{ID: "test-retry", State: "cancelled", Host: s.label, Session: sessionID, Remote: "/使用说明.txt", Local: target}
	c.rememberInterrupted(&session{fingerprint: "wrong-host"}, task)
	if c.RetryTransfer(task.ID) == nil {
		t.Fatal("允许其他主机接管任务")
	}
	c.rememberInterrupted(s, task)
	if err := c.RetryTransfer(task.ID); err != nil {
		t.Fatal(err)
	}
	if c.RetryTransfer(task.ID) == nil {
		t.Fatal("重复传输了同一任务")
	}
	for {
		update := receive(t, c.updates)
		if update.State == "success" {
			break
		}
		if update.State != "waiting" && update.State != "running" {
			t.Fatalf("重试失败 %+v", update)
		}
	}
	if info, err := os.Stat(target); err != nil || info.Size() == 0 {
		t.Fatal("未恢复下载")
	}
	c.rememberInterrupted(s, task)
	c.ClearRetryJobs([]string{task.ID})
	if c.RetryTransfer(task.ID) == nil {
		t.Fatal("未清除历史任务")
	}
	c.rememberInterrupted(s, task)
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	c.rememberInterrupted(s, task)
	if err := c.RetryTransfer(task.ID); !errors.Is(err, errLocked) {
		t.Fatal("锁定状态允许重试")
	}
	if err := c.Unlock(testMaster); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.retryJobs) > 0 {
		t.Fatal("重新解锁后仍保留上次任务")
	}
}
