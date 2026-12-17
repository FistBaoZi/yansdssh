package remote

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type networkError struct{ error }

func IsNetworkError(err error) bool {
	var transient networkError
	return errors.As(err, &transient)
}

var errClosed = networkError{errors.New("SSH 连接已断开")}

type Client struct {
	conn   *ssh.Client
	done   chan struct{}
	once   sync.Once
	reason error

	terminalMu sync.Mutex
	session    *ssh.Session
	input      io.Writer
	cols, rows int

	filesMu sync.Mutex
	files   *fileSession
}

// Close 可以与正在进行的登录后操作并发调用。关闭传输层会一并释放 SSH
// 和 SFTP 的所有通道，并让尚未收到服务端回复的读写操作返回。
func (c *Client) Close() { c.stop(nil) }

func (c *Client) stop(reason error) {
	c.once.Do(func() {
		c.reason = reason
		close(c.done)
		c.conn.Close()
	})
}

func (c *Client) closed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *Client) keepAlive() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			timeout := time.AfterFunc(30*time.Second, func() {
				c.stop(networkError{errors.New("服务器长时间未响应，连接已断开")})
			})
			// 收到拒绝回复同样表示对端仍在线。
			_, _, err := c.conn.SendRequest("keepalive@openssh.com", true, nil)
			timeout.Stop()
			if err != nil {
				c.stop(errClosed)
				return
			}
		}
	}
}

// Start 为当前连接创建一个交互式终端。成功后即使主动 Close 也会执行
// 一次 onExit。标准输出和错误输出按原始字节串行传递给 onData。
func (c *Client) Start(onData func([]byte), onExit func(error)) error {
	c.terminalMu.Lock()
	defer c.terminalMu.Unlock()
	if c.closed() {
		return errClosed
	}
	if c.session != nil {
		return errors.New("终端已经启动")
	}
	timeoutErr := errors.New("启动终端超时，请检查服务器状态")
	timer := time.AfterFunc(networkTimeout, func() { c.stop(timeoutErr) })
	defer timer.Stop()
	session, err := c.conn.NewSession()
	if err != nil {
		return c.startFailure("无法创建终端，请检查登录权限和服务器会话数量限制")
	}
	c.session = session
	output := &terminalOutput{send: onData}
	session.Stdout, session.Stderr = output, output
	c.input, err = session.StdinPipe()
	if err != nil {
		return c.startFailure("无法打开终端输入")
	}
	if !validSize(c.cols, c.rows) {
		c.cols, c.rows = 100, 30
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.IUTF8:         1,
		ssh.TTY_OP_ISPEED: 38400,
		ssh.TTY_OP_OSPEED: 38400,
	}
	if err := session.RequestPty("xterm-256color", c.rows, c.cols, modes); err != nil {
		return c.startFailure("服务器拒绝分配终端，请检查伪终端权限")
	}
	if err := session.Shell(); err != nil {
		return c.startFailure("服务器无法启动交互式终端，请检查账户的登录权限")
	}
	if !timer.Stop() {
		c.stop(timeoutErr)
		return timeoutErr
	}
	go func() {
		err := session.Wait()
		var exit *ssh.ExitError
		switch {
		case err == nil:
			c.stop(nil)
		case errors.As(err, &exit):
			c.stop(fmt.Errorf("远程终端已退出，退出码为 %d", exit.ExitStatus()))
		default:
			c.stop(errClosed)
		}
		if onExit != nil {
			onExit(c.reason)
		}
	}()
	return nil
}

func (c *Client) startFailure(message string) error {
	c.stop(errors.New(message))
	if c.reason != nil {
		return c.reason
	}
	return errClosed
}

type terminalOutput struct {
	mu   sync.Mutex
	send func([]byte)
}

func (o *terminalOutput) Write(data []byte) (int, error) {
	if o.send != nil {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.send(bytes.Clone(data))
	}
	return len(data), nil
}

func (c *Client) Write(data []byte) error {
	c.terminalMu.Lock()
	defer c.terminalMu.Unlock()
	if c.closed() {
		return errClosed
	}
	if c.input == nil {
		return errors.New("终端尚未启动")
	}
	if n, err := c.input.Write(data); err != nil || n != len(data) {
		return errors.New("终端输入失败，请检查连接")
	}
	return nil
}

func validSize(cols, rows int) bool {
	return cols > 0 && rows > 0 && cols <= 65535 && rows <= 65535
}

func (c *Client) Resize(cols, rows int) error {
	c.terminalMu.Lock()
	defer c.terminalMu.Unlock()
	if c.closed() {
		return errClosed
	}
	if !validSize(cols, rows) {
		return errors.New("终端尺寸无效")
	}
	if c.session != nil {
		if err := c.session.WindowChange(rows, cols); err != nil {
			return errors.New("无法调整终端尺寸，请检查连接")
		}
	}
	c.cols, c.rows = cols, rows
	return nil
}

type fileSession struct {
	ready  chan struct{}
	client *sftp.Client
	err    error
}

// SFTP 延迟创建并复用文件通道。子系统不可用时终端仍可继续使用。
func (c *Client) SFTP() (*sftp.Client, error) {
	c.filesMu.Lock()
	if c.closed() {
		c.filesMu.Unlock()
		return nil, errClosed
	}
	if c.files == nil {
		c.files = &fileSession{ready: make(chan struct{})}
		go c.openFiles(c.files)
	}
	files := c.files
	c.filesMu.Unlock()
	select {
	case <-c.done:
		return nil, errClosed
	case <-time.After(networkTimeout):
		return nil, errors.New("启动 SFTP 超时，请检查服务器的文件传输服务")
	case <-files.ready:
		return files.client, files.err
	}
}

func (c *Client) openFiles(files *fileSession) {
	client, err := sftp.NewClient(c.conn)
	if err != nil {
		files.err = errors.New("无法启动 SFTP，请检查服务器是否启用了 SFTP 及当前账户的访问权限")
	} else {
		files.client = client
	}
	close(files.ready)
	if err == nil {
		client.Wait()
	}
	// SFTP 可独立于终端断开。下次访问时重新申请子系统。
	c.filesMu.Lock()
	c.files = nil
	c.filesMu.Unlock()
}
