package remote_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/FistBaoZi/yansdssh/internal/files"
	"github.com/FistBaoZi/yansdssh/internal/remote"
	"github.com/FistBaoZi/yansdssh/internal/testserver"
)

func startServer(t *testing.T, key ssh.PublicKey) (*testserver.Server, remote.Config) {
	t.Helper()
	s, err := testserver.Start(key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, remote.Config{
		Host: "127.0.0.1", Port: s.Port,
		Username: testserver.User, Password: testserver.Password,
		Cols: 101, Rows: 29,
	}
}

func connect(t *testing.T, s *testserver.Server, cfg remote.Config) *remote.Client {
	t.Helper()
	c, err := remote.Dial(t.Context(), cfg, func(algorithm, fingerprint string) error {
		if algorithm != ssh.KeyAlgoED25519 || fingerprint != s.Fingerprint {
			return errors.New("主机指纹或算法不匹配")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestRejectHostAndBadPassword(t *testing.T) {
	s, cfg := startServer(t, nil)
	rejected := errors.New("已拒绝信任")
	c, err := remote.Dial(t.Context(), cfg, func(_, _ string) error { return rejected })
	if c != nil || !errors.Is(err, rejected) {
		t.Fatalf("应保留指纹拒绝原因，实际为 %v", err)
	}
	cfg.Password = "无效密码"
	c, err = remote.Dial(t.Context(), cfg, func(_, fp string) error {
		if fp != s.Fingerprint {
			return rejected
		}
		return nil
	})
	if c != nil || err == nil || errors.Is(err, rejected) || strings.Contains(err.Error(), cfg.Password) {
		t.Fatalf("密码验证或错误脱敏异常，实际为 %v", err)
	}
}

func TestEncryptedPrivateKey(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	s, cfg := startServer(t, authorized)
	cfg.Password = ""
	cfg.KeyPath = filepath.Join(t.TempDir(), "测试私钥")
	cfg.Passphrase = "临时测试口令"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "test", []byte(cfg.Passphrase))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.KeyPath, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	connect(t, s, cfg)
	data, err := remote.ReadKey(cfg.KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	if !bytes.Equal(data, pem.EncodeToMemory(block)) {
		t.Fatal("私钥原始内容未完整保留")
	}
	cfg.KeyData = data
	cfg.KeyPath = filepath.Join(t.TempDir(), "已移动的原始文件")
	connect(t, s, cfg)
	cfg.KeyPath = ""
	connect(t, s, cfg)
	cfg.Passphrase = "无效测试口令"
	_, err = remote.Dial(t.Context(), cfg, func(_, _ string) error {
		return errors.New("私钥口令错误时不应建立网络连接")
	})
	if err == nil || !strings.Contains(err.Error(), "解密") || strings.Contains(err.Error(), cfg.Passphrase) {
		t.Fatalf("私钥解密错误提示异常 %v", err)
	}
	if !bytes.Equal(data, pem.EncodeToMemory(block)) {
		t.Fatal("连接过程不应修改调用方的私钥")
	}
}

func TestPrivateKeySizeAndNoPasswordFallback(t *testing.T) {
	dir := t.TempDir()
	if _, err := remote.ReadKey(dir); err == nil {
		t.Fatal("不能将目录作为私钥读取")
	}
	_, cfg := startServer(t, nil)
	for _, data := range [][]byte{{}, make([]byte, (1<<20)+1)} {
		file := filepath.Join(dir, "测试数据")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := remote.ReadKey(file); err == nil {
			t.Fatal("空文件或超限文件应被拒绝")
		}
		cfg.KeyData = data
		_, err := remote.Dial(t.Context(), cfg, func(_, _ string) error {
			return errors.New("无效私钥不应回退到密码登录")
		})
		if err == nil || !strings.Contains(err.Error(), "1 MB") {
			t.Fatalf("内存私钥大小检查失败 %v", err)
		}
	}
}

func TestServerDisconnect(t *testing.T) {
	s, cfg := startServer(t, nil)
	c := connect(t, s, cfg)
	exit := make(chan error, 1)
	if err := c.Start(nil, func(err error) { exit <- err }); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SFTP(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	select {
	case err := <-exit:
		if err == nil {
			t.Fatal("服务器中断连接后应收到异常退出通知")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("服务器中断连接后没有收到退出通知")
	}
	if _, err := c.SFTP(); err == nil {
		t.Fatal("连接已断开，不能返回之前的 SFTP 客户端")
	}
}

func TestTerminalAndSFTP(t *testing.T) {
	s, cfg := startServer(t, nil)
	c := connect(t, s, cfg)
	output := make(chan string, 32)
	exit := make(chan error, 1)
	if err := c.Start(func(b []byte) { output <- string(b) }, func(err error) { exit <- err }); err != nil {
		t.Fatal(err)
	}
	checkSize := func(cols, rows int) {
		t.Helper()
		select {
		case size := <-s.Sizes:
			if int(size.Cols) != cols || int(size.Rows) != rows {
				t.Fatalf("期望终端大小 %d×%d，实际为 %+v", cols, rows, size)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("未收到终端大小")
		}
	}
	checkSize(cfg.Cols, cfg.Rows)
	if err := c.Resize(120, 37); err != nil {
		t.Fatal(err)
	}
	checkSize(120, 37)

	// 在同一条 SSH 连接上打开 SFTP 通道，保持交互式终端可用。
	testTransfer(t, c)
	const msg = "终端回显测试"
	if err := c.Write([]byte(msg + "\r")); err != nil {
		t.Fatal(err)
	}
	var echoed strings.Builder
	timeout := time.After(3 * time.Second)
	for !strings.Contains(echoed.String(), msg) {
		select {
		case chunk := <-output:
			echoed.WriteString(chunk)
		case <-timeout:
			t.Fatalf("没有收到完整的终端回显 %q", echoed.String())
		}
	}
	if err := c.Write([]byte("exit\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exit:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("没有收到退出通知")
	}
}

func testTransfer(t *testing.T, c *remote.Client) {
	t.Helper()
	fs, err := c.SFTP()
	if err != nil {
		t.Fatal(err)
	}
	home, err := files.List(fs, "")
	if err != nil || home.Path != "/" {
		t.Fatalf("起始路径为 %q，错误 %v", home.Path, err)
	}
	if err := files.Mkdir(fs, home.Path, "传输"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "原始文件"), filepath.Join(dir, "下载文件")
	const target = "/传输/数据 文件.bin"
	data := bytes.Repeat([]byte{0, 1, 13, 10, 254, 255}, 13000)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := files.Upload(t.Context(), fs, src, target, false, nil); err != nil {
		t.Fatal(err)
	}
	list, err := files.List(fs, "/传输")
	if err != nil || len(list.Entries) != 1 || list.Entries[0].Name != "数据 文件.bin" ||
		list.Entries[0].Size != int64(len(data)) {
		t.Fatalf("上传后的文件列表错误 %+v，错误 %v", list, err)
	}
	if err := files.Download(t.Context(), fs, dst, target, false, nil); err != nil {
		t.Fatal(err)
	}
	downloaded, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(downloaded, data) {
		t.Fatalf("下载内容与原始文件不一致，错误 %v", err)
	}
}
