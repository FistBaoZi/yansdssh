package remote_test

import "testing"

func TestPrefixUnavailableLeavesConnectionUsable(t *testing.T) {
	s, cfg := startServer(t, nil)
	client := connect(t, s, cfg)
	if _, ok := client.PrefixSHA256(t.Context(), "/使用说明.txt", 5); ok {
		t.Fatal("测试服务器不支持校验命令")
	}
	fs, err := client.SFTP()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat("/使用说明.txt"); err != nil {
		t.Fatal("额外通道被拒绝后 SFTP 不可用", err)
	}
}
