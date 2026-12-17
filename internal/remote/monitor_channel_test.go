package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Serve canned counters over real SSH channels without running shell commands.
func TestMonitorExecChannel(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(key)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	server := make(chan error, 1)
	defer func() {
		select {
		case err := <-server:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("监控服务未释放")
		}
	}()
	started := make(chan struct{})
	go func() {
		server <- func() error {
			socket, err := ln.Accept()
			if err != nil {
				return err
			}
			defer socket.Close()
			socket.SetDeadline(time.Now().Add(5 * time.Second))
			conn, channels, requests, err := ssh.NewServerConn(socket, config)
			if err != nil {
				return err
			}
			defer conn.Close()
			go ssh.DiscardRequests(requests)
			for _, step := range []struct{ command, output string }{
				{monitorCommand, sampleOutput},
				{bootHistoryCommand, bootOutput},
				{loginHistoryCommand, loginOutput},
				{ufwRead, statusFixture},
				{ufwWrite, "YQ-END\n"},
				{ufwRead, strings.Replace(statusFixture, "status To", "status Anywhere DENY 192.0.2.1 # yansdssh-block\nstatus To", 1)},
				{monitorCommand, ""},
			} {
				next := <-channels
				if next == nil || next.ChannelType() != "session" {
					return errors.New("没有独立的监控通道")
				}
				channel, reqs, err := next.Accept()
				if err != nil {
					return err
				}
				req := <-reqs
				var payload struct{ Command string }
				if req == nil || req.Type != "exec" || ssh.Unmarshal(req.Payload, &payload) != nil || payload.Command != step.command {
					return errors.New("采样命令与预期不同")
				}
				if err := req.Reply(true, nil); err != nil {
					return err
				}
				if step.command == ufwWrite {
					input, err := io.ReadAll(channel)
					if err != nil || string(input) != "block\n192.0.2.1\n" {
						return errors.New("UFW 写入地址应只通过标准输入传递，且跳过受保护的 IP")
					}
				}
				if step.output != "" {
					if _, err := io.WriteString(channel, step.output); err != nil {
						return err
					}
					if _, err := channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0})); err != nil {
						return err
					}
				} else {
					close(started)
					for range reqs {
					}
				}
				channel.Close()
			}
			return nil
		}()
	}()
	client, err := Dial(t.Context(), Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Username: "fixture"}, func(_, fingerprint string) error {
		if fingerprint != ssh.FingerprintSHA256(key.PublicKey()) {
			return errors.New("合成主机标识不同")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	m, err := client.Monitor(t.Context())
	if err != nil || m.CPU != 25 || len(m.Disks) != 2 {
		t.Fatalf("采样失败 %+v %v", m, err)
	}
	if boot, err := client.BootHistory(t.Context()); err != nil || boot.Timezone != "Asia/Shanghai" {
		t.Fatalf("读取启动记录失败 %+v %v", boot, err)
	}
	if login, err := client.LoginHistory(t.Context()); err != nil || len(login.Attempts) != 2 {
		t.Fatalf("读取登录记录失败 %+v %v", login, err)
	}
	if state, _, err := client.ChangeFirewall(t.Context(), []string{"192.0.2.1", "192.0.2.10"}, true); err != nil || !state.bySource()["192.0.2.1"].Managed {
		t.Fatalf("UFW 写入后未核实规则 %+v %v", state, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reply := make(chan error, 1)
	go func() { _, err := client.Monitor(ctx); reply <- err }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("未开始第二次监控采样")
	}
	if _, err := client.Monitor(ctx); err == nil {
		t.Fatal("不应允许重叠采样")
	}
	cancel()
	select {
	case err := <-reply:
		if !errors.Is(err, errClosed) {
			t.Fatalf("断开采样时返回 %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("未及时取消采样")
	}
}
