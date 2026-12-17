package main

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"github.com/FistBaoZi/yansdssh/internal/testserver"
)

func TestReconnectUsesOnlySavedProfile(t *testing.T) {
	c := setupController(t)
	p := c.profile
	if err := c.store.trust(HostKey{p.address(), ssh.KeyAlgoED25519, c.server.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	ch := make(chan bool, 4)
	previous := c.emit
	c.emit = func(name string, args ...any) {
		if strings.HasPrefix(name, "closed:") {
			ch <- args[1].(bool)
		}
		previous(name, args...)
	}
	result := c.ConnectTerminal("initial", p, ConnectionAuth{Remember: true, Secret: testserver.Password}, 90, 30)
	if result.ProfileID == "" || result.Message != "" {
		t.Fatalf("未能确认自动保存的会话 %+v", result)
	}
	if err := c.Input("initial", "exit\r"); err != nil {
		t.Fatal(err)
	}
	if receive(t, ch) {
		t.Fatal("主动退出 shell 时不应该自动重连")
	}
	p.ID = result.ProfileID
	r := c.ConnectTerminal("second", p, ConnectionAuth{UseSaved: true}, 90, 30)
	if r.Message != "" || r.ProfileID != p.ID {
		t.Fatalf("保存的会话未能重连 %+v", r)
	}
	c.Disconnect("second")
	temp := c.ConnectTerminal("temp", p, ConnectionAuth{Secret: testserver.Password}, 90, 30)
	if temp.ProfileID != "" || temp.Message != "" {
		t.Fatal("仅本次输入密码不应重用旧凭据")
	}
	c.Disconnect("temp")
	denied := c.ConnectTerminal("bad", p, ConnectionAuth{Secret: "invalid-test-value"}, 90, 30)
	if denied.Message == "" || denied.Retryable {
		t.Fatal("认证失败不可重试")
	}
	if err := c.ForgetCredential(p.ID); err != nil {
		t.Fatal(err)
	}
	removed := c.ConnectTerminal("removed", p, ConnectionAuth{UseSaved: true}, 90, 30)
	if removed.Message == "" || removed.Retryable {
		t.Fatal("凭据失效仍允许重连")
	}
}
func TestUnexpectedNetworkDrop(t *testing.T) {
	c := setupController(t)
	ch := make(chan bool, 1)
	previous := c.emit
	c.emit = func(name string, args ...any) {
		if name == "closed:"+sessionID {
			ch <- args[1].(bool)
		}
		previous(name, args...)
	}
	c.connect(t)
	c.server.Close()
	if !receive(t, ch) {
		t.Fatal("意外掉线应允许重连")
	}
	r := c.ConnectTerminal("offline", c.profile, ConnectionAuth{Secret: testserver.Password}, 90, 30)
	if !r.Retryable || r.Message == "" {
		t.Fatal("服务不可达应允许按次数重试")
	}
}
