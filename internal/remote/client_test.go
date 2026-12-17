package remote_test

import (
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestConcurrentSFTPAndClose(t *testing.T) {
	server, cfg := startServer(t, nil)
	client := connect(t, server, cfg)
	exit := make(chan error, 1)
	if err := client.Start(nil, func(err error) { exit <- err }); err != nil {
		t.Fatal(err)
	}

	const users = 8
	var wg sync.WaitGroup
	var sessions [users]*sftp.Client
	for i := range users {
		wg.Go(func() {
			session, err := client.SFTP()
			if err != nil {
				t.Error(err)
				return
			}
			sessions[i] = session
		})
	}
	wg.Wait()
	for _, session := range sessions {
		if session == nil || sessions[0] != session {
			t.Fatal("同一连接上的文件操作应复用 SFTP 通道")
		}
	}

	for range users {
		wg.Go(client.Close)
	}
	wg.Wait()
	select {
	case err := <-exit:
		if err != nil {
			t.Fatalf("主动关闭产生了异常退出通知 %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("关闭后未收到退出通知")
	}
	if client.Write([]byte("a")) == nil || client.Resize(80, 24) == nil {
		t.Fatal("关闭后的终端仍接受输入或尺寸变更")
	}
	if _, err := client.SFTP(); err == nil {
		t.Fatal("关闭后仍能申请文件通道")
	}
}
