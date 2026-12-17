package main

import (
	"errors"
	"strings"
	"testing"
)

func TestMonitorUnavailableKeepsTransferAndTerminalAlive(t *testing.T) {
	c := setupController(t)
	if _, err := c.BootHistory(sessionID); !errors.Is(err, errOffline) {
		t.Fatalf("不应在未连接时查询启动日志，得到 %v", err)
	}
	if _, err := c.ServerMetrics(sessionID); !errors.Is(err, errOffline) {
		t.Fatalf("不应在未连接时采样，得到 %v", err)
	}
	c.connect(t)
	// This loopback server rejects SSH exec requests. The rejection must not
	// close the independent terminal or SFTP channel.
	for range 2 {
		if _, err := c.ServerMetrics(sessionID); err == nil || !strings.Contains(err.Error(), "Linux") {
			t.Fatalf("缺少采样错误提示 %v", err)
		}
	}
	if _, err := c.BootHistory(sessionID); err == nil || !strings.Contains(err.Error(), "日志") {
		t.Fatalf("缺少读取启动日志的错误提示 %v", err)
	}
	if _, err := c.LoginHistory(sessionID); err == nil || !strings.Contains(err.Error(), "日志") {
		t.Fatalf("缺少读取登录日志的错误提示 %v", err)
	}
	if _, err := c.List(sessionID, "/"); err != nil {
		t.Fatal(err)
	}
	if err := c.Input(sessionID, "monitor-test\r"); err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for !strings.Contains(text.String(), "monitor-test") {
		text.Write(receive(t, c.output))
		c.Ack(sessionID, 1)
	}
	c.Disconnect(sessionID)
	if _, err := c.LoginHistory(sessionID); !errors.Is(err, errOffline) {
		t.Fatalf("断开后还可查询登录记录，得到 %v", err)
	}
	if _, err := c.ServerMetrics(sessionID); !errors.Is(err, errOffline) {
		t.Fatalf("断开后还可采样，得到 %v", err)
	}
}
