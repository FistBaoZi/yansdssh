package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestDialRequiresVerification(t *testing.T) {
	_, err := Dial(t.Context(), Config{Host: "127.0.0.1", Port: 22, Username: "test"}, nil)
	if err == nil || !strings.Contains(err.Error(), "主机指纹") {
		t.Fatalf("未设置指纹校验时应在连接前返回错误，实际为 %v", err)
	}
}

func TestCancelSSHHandshake(t *testing.T) {
	// TCP 已建立，但服务端迟迟没有发送 SSH 版本信息。
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "test"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := Dial(ctx, cfg, func(_, _ string) error { return errors.New("意外的主机指纹请求") })
		result <- err
	}()
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	socket.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := socket.Read(make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "取消") {
			t.Fatalf("取消连接得到意外结果 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消未打断 SSH 握手")
	}
}

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestHostKeyDuringRekey(t *testing.T) {
	socket, peer := net.Pipe()
	defer socket.Close()
	defer peer.Close()
	key := testHostKey(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	check := hostCheck(ctx, socket, func(_, fingerprint string) error {
		checks++
		if fingerprint != ssh.FingerprintSHA256(key) {
			return errors.New("意外的主机指纹")
		}
		return nil
	})
	if err := check("", nil, key); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := check("", nil, key); err != nil {
		t.Fatalf("重协商不应受连接阶段上下文影响 %v", err)
	}
	if err := check("", nil, testHostKey(t)); err == nil {
		t.Fatal("重协商时应拒绝与首次验证不一致的主机密钥")
	}
	if checks != 1 {
		t.Fatalf("仅首次握手需要确认指纹，实际确认了 %d 次", checks)
	}
}

func TestCancelWhileVerifying(t *testing.T) {
	socket, peer := net.Pipe()
	defer socket.Close()
	defer peer.Close()
	key := testHostKey(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	check := hostCheck(ctx, socket, func(_, _ string) error {
		cancel()
		<-release
		return nil
	})
	result := make(chan error, 1)
	go func() { result <- check("", nil, key) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("确认中取消应中断指纹验证，实际为 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后仍在等待主机指纹验证")
	}
}
