// Package remote 为终端和文件传输管理同一条 SSH 连接。
package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const networkTimeout = 20 * time.Second
const maxKeySize = 1 << 20

// Config 只用于本次连接。KeyData 非 nil 时优先使用该私钥，不回退到文件或密码。
// 调用方保留 KeyData 的所有权，可在 Dial 返回后清除其内容。
type Config struct {
	Host       string
	Port       int
	Username   string
	Password   string
	KeyPath    string
	KeyData    []byte
	Passphrase string
	Cols, Rows int
}

// Dial 在提交登录凭据前验证主机指纹。ctx 只控制连接建立阶段。
func Dial(ctx context.Context, cfg Config, verify func(algorithm, fingerprint string) error) (*Client, error) {
	if ctx.Err() != nil {
		return nil, connectionError(ctx.Err())
	}
	if verify == nil {
		return nil, errors.New("缺少主机指纹校验，请重新连接")
	}
	host := strings.TrimSpace(cfg.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" || strings.ContainsAny(host, " \r\n\t\x00/@[]\\") ||
		(strings.Contains(host, ":") && net.ParseIP(strings.SplitN(host, "%", 2)[0]) == nil) {
		return nil, errors.New("请填写主机名或 IP 地址，端口请单独填写")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("端口必须在 1 到 65535 之间")
	}
	user := strings.TrimSpace(cfg.Username)
	if user == "" || strings.ContainsAny(user, "\r\n\x00") {
		return nil, errors.New("请填写有效的用户名")
	}
	// 认证完成后释放密码或签名器引用，避免长期保留在 SSH 配置中。
	var auth ssh.AuthMethod
	if cfg.KeyData != nil || cfg.KeyPath != "" {
		key, err := privateKeySigner(cfg)
		if err != nil {
			return nil, err
		}
		auth = ssh.PublicKeysCallback(func() ([]ssh.Signer, error) { return []ssh.Signer{key}, nil })
		defer func() { key = nil }()
	} else {
		password := cfg.Password
		auth = ssh.PasswordCallback(func() (string, error) { return password, nil })
		defer func() { password = "" }()
	}

	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	dialer := net.Dialer{Timeout: networkTimeout}
	socket, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, connectionError(err)
	}
	// NewClientConn 本身没有上下文参数，取消时关闭底层连接以解除阻塞。
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	socket.SetDeadline(time.Now().Add(networkTimeout))
	algorithms := ssh.SupportedAlgorithms()
	conn, channels, requests, err := ssh.NewClientConn(socket, addr, &ssh.ClientConfig{
		Config: ssh.Config{
			KeyExchanges: algorithms.KeyExchanges,
			Ciphers:      algorithms.Ciphers,
			MACs:         algorithms.MACs,
		},
		HostKeyAlgorithms: algorithms.HostKeys,
		HostKeyCallback:   hostCheck(ctx, socket, verify),
		User:              user,
		Auth:              []ssh.AuthMethod{auth},
	})
	if !stop() || ctx.Err() != nil {
		socket.Close()
		return nil, connectionError(ctx.Err())
	}
	if err != nil {
		return nil, connectionError(err)
	}
	socket.SetDeadline(time.Time{})
	client := &Client{
		conn: ssh.NewClient(conn, channels, requests),
		cols: cfg.Cols,
		rows: cfg.Rows,
		done: make(chan struct{}),
	}
	go client.keepAlive()
	return client, nil
}

// ReadKey 读取用户选择的单个私钥文件。调用方使用完毕后应清除返回的缓冲区。
func ReadKey(filename string) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, errors.New("无法打开私钥，请检查文件路径和读取权限")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxKeySize {
		return nil, errors.New("请选择非空且不超过 1 MB 的私钥文件")
	}
	// 一次分配，额外读取一个字节检测文件是否在读取期间增大。
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(file, data)
	if err != io.ErrUnexpectedEOF || int64(n) != info.Size() {
		clear(data)
		return nil, errors.New("读取私钥文件失败")
	}
	return data[:n], nil
}

func privateKeySigner(cfg Config) (ssh.Signer, error) {
	data := cfg.KeyData
	if data == nil {
		var err error
		data, err = ReadKey(cfg.KeyPath)
		if err != nil {
			return nil, err
		}
		defer clear(data)
	}
	if len(data) == 0 || len(data) > maxKeySize {
		return nil, errors.New("私钥内容为空或超过 1 MB，请重新选择私钥")
	}
	key, err := ssh.ParsePrivateKey(data)
	var encrypted *ssh.PassphraseMissingError
	if errors.As(err, &encrypted) {
		if cfg.Passphrase == "" {
			return nil, errors.New("私钥已加密，请输入私钥口令")
		}
		passphrase := []byte(cfg.Passphrase)
		key, err = ssh.ParsePrivateKeyWithPassphrase(data, passphrase)
		clear(passphrase)
		if err != nil {
			return nil, errors.New("无法解密私钥，请检查私钥口令")
		}
	} else if err != nil {
		return nil, errors.New("无法识别私钥，请选择 OpenSSH 或 PEM 格式的私钥文件")
	}
	return key, nil
}

// 保留调用方的中文校验错误，避免向界面传递 SSH 库包装的英文消息。
type verificationError struct{ error }

func hostCheck(ctx context.Context, socket net.Conn, verify func(string, string) error) ssh.HostKeyCallback {
	var accepted string
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		// 长连接会多次协商密钥，后续协商沿用首次验证的指纹。
		if accepted != "" {
			if accepted != fingerprint {
				return errors.New("连接期间主机指纹发生变化")
			}
			return nil
		}
		// 等待用户确认的时间独立于网络读写超时。
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := socket.SetDeadline(time.Time{}); err != nil {
			return err
		}
		result := make(chan error, 1)
		go func() { result <- verify(key.Type(), fingerprint) }()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Minute):
			return verificationError{errors.New("确认主机指纹超时，请重新连接")}
		case err := <-result:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return verificationError{err}
			}
		}
		accepted = fingerprint
		// 传输层会保留此回调，避免长期引用验证对话框及其上下文。
		verify, ctx = nil, nil
		return socket.SetDeadline(time.Now().Add(networkTimeout))
	}
}

func connectionError(err error) error {
	var rejection verificationError
	var dns *net.DNSError
	var network net.Error
	var negotiation *ssh.AlgorithmNegotiationError
	switch {
	case errors.As(err, &rejection):
		return rejection.error
	case errors.Is(err, context.Canceled):
		return errors.New("已取消连接")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return networkError{errors.New("连接超时，请检查网络和服务器状态")}
	case errors.As(err, &dns):
		return networkError{errors.New("无法解析主机名，请检查地址和 DNS 设置")}
	case errors.As(err, &negotiation):
		return errors.New("服务器与客户端没有共同支持的安全算法，请检查 SSH 服务配置")
	case strings.Contains(err.Error(), "unable to authenticate"):
		return errors.New("认证失败，请检查用户名、密码或私钥，以及服务器允许的登录方式")
	case errors.Is(err, io.EOF):
		return networkError{errors.New("服务器在登录前关闭了连接，请确认 SSH 端口和服务状态")}
	case errors.As(err, &network):
		return networkError{errors.New("无法连接服务器，请检查主机、端口和网络设置")}
	default:
		return errors.New("SSH 握手失败，请检查服务器配置和端口")
	}
}
