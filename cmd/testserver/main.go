// Test fixture for manual desktop checks. Never included in the end-user app.
package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/FistBaoZi/yansdssh/internal/testserver"
)

func main() {
	server, err := testserver.Start(nil)
	if err != nil {
		log.Fatal(err)
	}
	defer server.Close()
	fmt.Printf("本地测试服务 127.0.0.1:%d\n用户名 %s\n密码 %s\n主机指纹 %s\n",
		server.Port, testserver.User, testserver.Password, server.Fingerprint)
	fmt.Println("仅回显输入，文件保存在内存。按 Ctrl+C 关闭，或等待 15 分钟自动关闭。")
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	select {
	case <-stop:
	case <-time.After(15 * time.Minute):
	}
}
