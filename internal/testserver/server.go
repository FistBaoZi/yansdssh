// Package testserver provides a disposable, loopback-only SSH server for tests.
// It only echoes text. No commands are executed and all SFTP files live in memory.
package testserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	User     = "tester"
	Password = "demo1234"
)

type Size struct {
	Cols, Rows, Width, Height uint32
}

type Server struct {
	Port        int
	Fingerprint string
	Sizes       chan Size

	cancel context.CancelFunc
	wg     sync.WaitGroup
	fs     sftp.Handlers
}

func Start(authorized ssh.PublicKey) (*Server, error) {
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if c.User() == User && string(password) == Password {
				return nil, nil
			}
			return nil, errors.New("用户名或密码错误")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == User && authorized != nil && bytes.Equal(key.Marshal(), authorized.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("未授权的公钥")
		},
	}
	cfg.AddHostKey(signer)

	fs := sftp.InMemHandler()
	// Hide the example handler's optional StatVFS, which queries the host disk.
	fs.FileCmd = struct{ sftp.PosixRenameFileCmder }{fs.FileCmd.(sftp.PosixRenameFileCmder)}
	if err := fs.FileCmd.Filecmd(sftp.NewRequest("Mkdir", "/文档")); err != nil {
		return nil, err
	}
	req := sftp.NewRequest("Put", "/使用说明.txt")
	req.Flags = 0x02 | 0x08 // SSH_FXF_WRITE | SSH_FXF_CREAT
	out, err := fs.FilePut.Filewrite(req)
	if err != nil {
		return nil, err
	}
	if _, err := out.WriteAt([]byte("这是临时测试服务器，关闭服务后所有文件都会清空。\r\n"), 0); err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		Port:        listener.Addr().(*net.TCPAddr).Port,
		Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		Sizes:       make(chan Size, 16),
		cancel:      cancel,
		fs:          fs,
	}
	context.AfterFunc(ctx, func() { listener.Close() })
	s.wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.wg.Go(func() { s.serve(ctx, conn, cfg) })
		}
	})
	return s, nil
}

func (s *Server) serve(ctx context.Context, conn net.Conn, cfg *ssh.ServerConfig) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	sshConn, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer sshConn.Close()
	s.wg.Go(func() { ssh.DiscardRequests(requests) })
	for channel := range channels {
		if channel.ChannelType() != "session" {
			channel.Reject(ssh.UnknownChannelType, "仅支持会话")
			continue
		}
		s.wg.Go(func() { s.session(channel) })
	}
}

func (s *Server) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *Server) recordSize(size Size) {
	select {
	case s.Sizes <- size:
	default:
	}
}

func (s *Server) session(channel ssh.NewChannel) {
	ch, requests, err := channel.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	pty := false
	for req := range requests {
		switch req.Type {
		case "pty-req":
			var args struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			pty = ssh.Unmarshal(req.Payload, &args) == nil && args.Term != ""
			req.Reply(pty, nil)
			if pty {
				s.recordSize(Size{args.Cols, args.Rows, args.Width, args.Height})
			}
		case "shell":
			req.Reply(pty, nil)
			if !pty {
				return
			}
			s.wg.Go(func() {
				for r := range requests {
					var size Size
					valid := r.Type == "window-change" && ssh.Unmarshal(r.Payload, &size) == nil
					if valid {
						s.recordSize(size)
					}
					r.Reply(valid, nil)
				}
			})
			echo(ch)
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			return
		case "subsystem":
			var args struct{ Name string }
			valid := ssh.Unmarshal(req.Payload, &args) == nil && args.Name == "sftp"
			req.Reply(valid, nil)
			if valid {
				s.wg.Go(func() { ssh.DiscardRequests(requests) })
				sftp.NewRequestServer(ch, s.fs).Serve()
			}
			return
		default:
			req.Reply(false, nil)
		}
	}
}

func echo(ch ssh.Channel) {
	const prompt = "\x1b[32mtester@localhost\x1b[0m:~$ "
	io.WriteString(ch, "本地测试终端，仅回显输入。输入 exit 退出。\r\n"+prompt)
	reader := bufio.NewReader(ch)
	var line []rune
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			return
		}
		switch r {
		case '\r', '\n':
			if string(line) == "exit" {
				return
			}
			io.WriteString(ch, "\r\n"+prompt)
			line = line[:0]
		case '\b', '\x7f':
			if len(line) > 0 {
				line = line[:len(line)-1]
				io.WriteString(ch, "\b \b")
			}
		case '\x04':
			return
		default:
			if len(line) < 4096 {
				line = append(line, r)
				io.WriteString(ch, string(r))
			}
		}
	}
}
