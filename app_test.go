package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FistBaoZi/yansdssh/internal/testserver"
)

const sessionID = "test-tab"

// 使用真实 SSH、PTY 和 SFTP，仅用内存通道替代 Wails 的界面事件。
type controllerTest struct {
	*App
	server    *testserver.Server
	profile   Profile
	asks      chan map[string]string
	dismissed chan string
	output    chan []byte
	closed    chan string
	updates   chan Transfer
}

func setupController(t *testing.T) *controllerTest {
	t.Helper()
	server, err := testserver.Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	c := &controllerTest{
		App:       unlockedTestApp(t, t.TempDir()),
		server:    server,
		profile:   Profile{Host: "127.0.0.1", Port: server.Port, Username: testserver.User},
		asks:      make(chan map[string]string, 4),
		dismissed: make(chan string, 4),
		output:    make(chan []byte, 64),
		closed:    make(chan string, 4),
		updates:   make(chan Transfer, 64),
	}
	c.ctx = context.Background()
	c.emit = func(name string, args ...any) {
		switch name {
		case "ask":
			c.asks <- args[0].(map[string]string)
		case "dismiss":
			c.dismissed <- args[0].(string)
		case "terminal:" + sessionID:
			c.output <- args[0].([]byte)
		case "closed:" + sessionID:
			c.closed <- args[0].(string)
		case "transfer":
			c.updates <- args[0].(Transfer)
		}
	}
	t.Cleanup(func() { c.shutdown(c.ctx) })
	return c
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(4 * time.Second):
		t.Fatal("等待事件超时")
		var zero T
		return zero
	}
}

func (c *controllerTest) begin(password string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- c.Connect(sessionID, c.profile, ConnectionAuth{Secret: password}, 96, 25) }()
	return done
}

func (c *controllerTest) connect(t *testing.T) *session {
	t.Helper()
	done := c.begin(testserver.Password)
	q := receive(t, c.asks)
	if q["kind"] != "trust" || q["code"] != c.server.Fingerprint ||
		!strings.Contains(q["detail"], c.profile.address()) || q["id"] == "" {
		t.Fatalf("主机指纹提示错误 %+v", q)
	}
	c.Decide(q["id"], true)
	if receive(t, c.dismissed) != q["id"] {
		t.Fatal("确认后未关闭主机指纹提示")
	}
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	s, err := c.active(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAppTerminalSession(t *testing.T) {
	c := setupController(t)
	s := c.connect(t)
	if err := c.Connect(sessionID, c.profile, ConnectionAuth{Secret: testserver.Password}, 80, 24); err == nil {
		t.Fatal("同一标签页不应重复创建连接")
	}
	if size := receive(t, c.server.Sizes); size.Cols != 96 || size.Rows != 25 {
		t.Fatalf("初始终端大小错误 %+v", size)
	}
	if err := c.Resize(sessionID, 112, 35); err != nil {
		t.Fatal(err)
	}
	if size := receive(t, c.server.Sizes); size.Cols != 112 || size.Rows != 35 {
		t.Fatalf("调整后终端大小错误 %+v", size)
	}
	readUntil := func(text string) {
		t.Helper()
		var out bytes.Buffer
		for !strings.Contains(out.String(), text) {
			out.Write(receive(t, c.output))
			c.Ack(sessionID, 1)
		}
	}
	readUntil(":~$ ")
	if len(s.credits) != 0 {
		t.Fatal("确认输出后仍占用终端发送额度")
	}
	if err := c.Input(sessionID, "中文交互\r"); err != nil {
		t.Fatal(err)
	}
	readUntil("中文交互\r\n")
	if err := c.Input(sessionID, "exit\r"); err != nil {
		t.Fatal(err)
	}
	if receive(t, c.closed) == "" || !errors.Is(c.Input(sessionID, "x"), errOffline) {
		t.Fatal("终端退出后未正确清理连接")
	}
	// 重新连接使用已信任的指纹，失败的登录不会新增历史记录。
	c.profile.Username = "不存在的用户"
	if err := receive(t, c.begin("无效密码")); err == nil || len(c.asks) != 0 {
		t.Fatalf("重连认证结果异常 %v", err)
	}
	lib := readLibrary(t, c.App)
	if len(lib.Recent) != 1 || len(lib.Trusted) != 1 || lib.Trusted[0].Fingerprint != c.server.Fingerprint {
		t.Fatalf("未记录最近连接或主机指纹 %+v", lib)
	}
	data, err := os.ReadFile(c.store.file)
	if err != nil || bytes.Contains(data, []byte(testserver.Password)) || bytes.Contains(data, []byte("无效密码")) {
		t.Fatalf("无法读取配置或登录密码被持久化 %v", err)
	}
}

func TestOldSessionCannotDisconnectNewSession(t *testing.T) {
	c := setupController(t)
	old := c.connect(t)
	c.Disconnect(sessionID)
	if err := receive(t, c.begin(testserver.Password)); err != nil {
		t.Fatal(err)
	}
	// 模拟旧终端的退出回调晚于新连接建立。
	if c.disconnectSession(sessionID, old) {
		t.Fatal("旧会话退出回调不应移除同一标签页上的新连接")
	}
	if current, err := c.active(sessionID); err != nil || current == old {
		t.Fatalf("重连后会话状态异常 %v", err)
	}
}

func TestAppRejectAndCancelHostVerification(t *testing.T) {
	c := setupController(t)
	for _, cancel := range []bool{false, true} {
		done := c.begin(testserver.Password)
		q := receive(t, c.asks)
		if cancel {
			c.Disconnect(sessionID)
		} else {
			c.Decide(q["id"], false)
		}
		if err := receive(t, done); err == nil || receive(t, c.dismissed) != q["id"] {
			t.Fatal("拒绝或取消时应终止连接并关闭提示")
		}
		if lib := readLibrary(t, c.App); len(lib.Recent)+len(lib.Trusted) != 0 {
			t.Fatal("拒绝或取消后不应记录历史或信任指纹")
		}
	}
	old := HostKey{Address: c.profile.address(), Algorithm: "ssh-ed25519", Fingerprint: "SHA256:old"}
	if err := c.store.trust(old); err != nil {
		t.Fatal(err)
	}
	err := receive(t, c.begin(testserver.Password))
	if err == nil || !strings.Contains(err.Error(), "指纹") || len(c.asks) != 0 {
		t.Fatalf("主机密钥变化时应直接阻止连接 %v", err)
	}
}

func TestAppTransferEvents(t *testing.T) {
	c := setupController(t)
	s := c.connect(t)
	if err := c.Mkdir(sessionID, "/", "传输测试"); err != nil {
		t.Fatal(err)
	}
	const folder, target = "/传输测试", "/传输测试/数据.bin"
	dir := t.TempDir()
	source, dest := filepath.Join(dir, "源文件"), filepath.Join(dir, "下载文件")
	data := bytes.Repeat([]byte{0, 1, 127, 128, 255}, 18000)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	start := func(local string, upload bool) string {
		t.Helper()
		c.startTransfer(sessionID, s, local, target, upload)
		e := receive(t, c.updates)
		if e.State != "waiting" || e.ID == "" || e.Session != sessionID ||
			e.Upload != upload || e.Local != local || e.Remote != target {
			t.Fatalf("任务入队事件异常 %+v", e)
		}
		return e.ID
	}
	complete := func(id string) {
		t.Helper()
		var last int64 = -1
		for {
			e := receive(t, c.updates)
			if e.ID != id || e.Total != int64(len(data)) || e.Done < last || e.Done > e.Total {
				t.Fatalf("任务进度异常 %+v", e)
			}
			if e.State == "success" && last >= 0 && e.Done == e.Total {
				return
			}
			if e.State != "running" {
				t.Fatalf("任务状态异常 %+v", e)
			}
			last = e.Done
		}
	}
	missing := start(filepath.Join(dir, "文件不存在"), true)
	if e := receive(t, c.updates); e.ID != missing || e.State != "failed" || e.Message == "" {
		t.Fatalf("上传失败后未收到错误提示 %+v", e)
	}
	complete(start(source, true))
	list, err := c.List(sessionID, folder)
	if err != nil || len(list.Entries) != 1 || list.Entries[0].Name != "数据.bin" {
		t.Fatalf("上传后文件列表异常 %+v %v", list, err)
	}
	// 目标已存在时，取消任务必须关闭覆盖询问并保留原文件。
	if err := os.WriteFile(dest, []byte("原文件"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, accept := range []bool{false, true} {
		id := start(dest, false)
		q := receive(t, c.asks)
		if q["kind"] != "overwrite" || q["code"] != dest {
			t.Fatalf("覆盖文件提示异常 %+v", q)
		}
		if accept {
			c.Decide(q["id"], true)
		} else {
			c.CancelTransfer(id)
		}
		if receive(t, c.dismissed) != q["id"] {
			t.Fatal("文件覆盖提示未关闭")
		}
		if accept {
			complete(id)
		} else if e := receive(t, c.updates); e.State != "cancelled" || e.ID != id {
			t.Fatalf("任务取消事件异常 %+v", e)
		}
		b, err := os.ReadFile(dest)
		if err != nil || (accept && !bytes.Equal(b, data)) || (!accept && string(b) != "原文件") {
			t.Fatalf("取消或确认覆盖后文件内容不符 %v", err)
		}
	}
}

func TestSafeDownloadName(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../x", "a\\b", "a:b", "a. ", "a\r\n", "a\u202eb"} {
		if safeName(name) != "下载文件" {
			t.Errorf("文件名 %q 不应直接作为另存为的默认名称", name)
		}
	}
	if safeName("中文 文件.csv") != "中文 文件.csv" {
		t.Fatal("合法文件名应保持原样")
	}
}
