package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/FistBaoZi/yansdssh/internal/remote"
)

type App struct {
	ctx        context.Context
	store      *store
	emit       func(string, ...any)
	mu         sync.Mutex
	sessions   map[string]*session
	prompts    map[string]chan bool
	jobs       map[string]context.CancelFunc
	slots      chan struct{}
	quitting   bool
	updating   bool
	editorOpen bool
	dragging   bool
	transfers  sync.WaitGroup
	retryJobs  map[string]interruptedJob
	loginEpoch uint64
	firewallMu sync.Mutex
}

type session struct {
	ctx         context.Context
	cancel      context.CancelFunc
	client      *remote.Client
	credits     chan struct{}
	label       string
	fingerprint string
	loginEpoch  uint64
	search      *fileSearch // guarded by App.mu
}

func newApp(dir string) *App {
	return &App{
		store:     openStore(dir),
		sessions:  make(map[string]*session),
		prompts:   make(map[string]chan bool),
		jobs:      make(map[string]context.CancelFunc),
		retryJobs: make(map[string]interruptedJob),
		slots:     make(chan struct{}, 3),
	}
}

func (a *App) shutdown(context.Context) {
	a.mu.Lock()
	a.quitting = true
	var clients []*remote.Client
	for _, s := range a.sessions {
		s.cancel()
		if s.client != nil {
			clients = append(clients, s.client)
		}
	}
	a.mu.Unlock()
	// Allow an interrupted transfer a short opportunity to remove temporary files.
	done := make(chan struct{})
	go func() { a.transfers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	for _, c := range clients {
		c.Close()
	}
	a.store.lock()
}

func (a *App) Logout() error {
	a.mu.Lock()
	if a.updating {
		a.mu.Unlock()
		return errors.New("请等待更新完成")
	}
	if a.editorOpen || a.dragging {
		a.mu.Unlock()
		return errors.New("请先结束拖拽或关闭远程编辑器")
	}
	var clients []*remote.Client
	for id, s := range a.sessions {
		delete(a.sessions, id)
		s.cancel()
		if s.client != nil {
			clients = append(clients, s.client)
		}
	}
	for _, cancel := range a.jobs {
		cancel()
	}
	a.loginEpoch++
	clear(a.retryJobs)
	a.store.lock()
	a.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
	return nil
}

func (a *App) ask(ctx context.Context, kind, title, detail, code string) bool {
	id := uuid.NewString()
	answer := make(chan bool, 1)
	a.mu.Lock()
	a.prompts[id] = answer
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.prompts, id)
		a.mu.Unlock()
		a.emit("dismiss", id)
	}()
	a.emit("ask", map[string]string{"id": id, "kind": kind, "title": title, "detail": detail, "code": code})
	select {
	case ok := <-answer:
		return ok && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (a *App) Decide(id string, accept bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ch := a.prompts[id]; ch != nil {
		select {
		case ch <- accept:
		default:
		}
	}
}

func (a *App) verify(ctx context.Context, key HostKey) error {
	l, err := a.store.view()
	if err != nil {
		return err
	}
	if found, err := l.check(key); found || err != nil {
		return err
	}
	if !a.ask(ctx, "trust", "首次连接此主机", key.Address+" · "+key.Algorithm, key.Fingerprint) {
		return errors.New("未信任主机指纹，已取消连接")
	}
	return a.store.trustWhile(ctx, key)
}

var errOffline = errors.New("当前连接已断开")

type ConnectionAuth struct {
	Secret   string `json:"secret"`
	Remember bool   `json:"remember"`
	UseSaved bool   `json:"useSaved"`
}

type ConnectionResult struct {
	ProfileID string `json:"profileId"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// ConnectTerminal gives the terminal a safe reference for reconnecting, never the secret.
func (a *App) ConnectTerminal(id string, p Profile, auth ConnectionAuth, cols, rows int) ConnectionResult {
	var result ConnectionResult
	if err := a.connect(id, p, auth, cols, rows, &result); err != nil {
		result.Message = err.Error()
		result.Retryable = remote.IsNetworkError(err)
	}
	return result
}

func (a *App) Connect(id string, p Profile, auth ConnectionAuth, cols, rows int) error {
	return a.connect(id, p, auth, cols, rows, nil)
}

func (a *App) connect(id string, p Profile, auth ConnectionAuth, cols, rows int, result *ConnectionResult) (err error) {
	if err := a.store.unlocked(); err != nil {
		return err
	}
	if err := p.normalize(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(a.ctx)
	s := &session{ctx: ctx, cancel: cancel, credits: make(chan struct{}, 32), label: p.Username + "@" + p.address()}
	a.mu.Lock()
	if err := a.store.unlocked(); err != nil {
		a.mu.Unlock()
		cancel()
		return err
	}
	if id == "" || a.sessions[id] != nil || a.quitting {
		a.mu.Unlock()
		cancel()
		return errors.New("无法创建重复连接")
	}
	s.loginEpoch = a.loginEpoch
	a.sessions[id] = s
	a.mu.Unlock()
	defer func() {
		if err != nil {
			a.disconnectSession(id, s)
		}
	}()

	cfg := remote.Config{Host: p.Host, Port: p.Port, Username: p.Username, KeyPath: p.KeyPath, Cols: cols, Rows: rows}
	var creds credential
	if auth.UseSaved {
		creds, err = a.store.retrieve(p)
		if err != nil {
			return err
		}
	} else {
		if p.KeyPath == importedKey {
			return errors.New("请在本机重新选择私钥文件，或使用已保存的私钥")
		}
		if p.KeyPath != "" {
			creds.Key, err = remote.ReadKey(p.KeyPath)
			if err != nil {
				return err
			}
		}
		creds.Secret = []byte(auth.Secret)
	}
	defer clear(creds.Secret)
	defer clear(creds.Key)
	if cfg.KeyPath == "" {
		cfg.Password = string(creds.Secret)
	} else {
		cfg.Passphrase = string(creds.Secret)
		cfg.KeyData = creds.Key
	}
	var verified string
	c, err := remote.Dial(ctx, cfg, func(alg, fp string) error {
		if auth.UseSaved && fp != creds.Fingerprint {
			return errors.New("主机指纹已变化，已阻止使用保存的凭据")
		}
		if err := a.verify(ctx, HostKey{p.address(), alg, fp}); err != nil {
			return err
		}
		verified = fp
		return nil
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	if ctx.Err() != nil {
		a.mu.Unlock()
		c.Close()
		return errOffline
	}
	s.fingerprint = verified
	s.client = c
	a.mu.Unlock()
	err = c.Start(func(data []byte) {
		// Bound outstanding WebView messages even when a command floods the PTY.
		select {
		case s.credits <- struct{}{}:
			a.emit("terminal:"+id, data)
		case <-ctx.Done():
		}
	}, func(cause error) {
		msg := "会话已结束"
		if cause != nil {
			msg = cause.Error()
		}
		if a.disconnectSession(id, s) {
			a.emit("closed:"+id, msg, remote.IsNetworkError(cause))
		}
	})
	if err != nil {
		return err
	}
	var save *credential
	if auth.Remember && !auth.UseSaved && (len(creds.Secret) > 0 || len(creds.Key) > 0) {
		creds.Fingerprint = verified
		save = &creds
	}
	savedID, saveErr := a.store.recordProfile(ctx, p, save)
	if saveErr != nil && ctx.Err() == nil {
		a.emit("warning", "已连接，但未能保存本次连接信息。"+saveErr.Error())
	}
	if result != nil && saveErr == nil && (auth.UseSaved || save != nil) {
		result.ProfileID = savedID
	}
	return nil
}

func (a *App) Ack(id string, count int) {
	a.mu.Lock()
	s := a.sessions[id]
	a.mu.Unlock()
	if s != nil {
		for i := 0; i < count; i++ {
			select {
			case <-s.credits:
			default:
				return
			}
		}
	}
}

func (a *App) Disconnect(id string) {
	a.disconnectSession(id, nil)
}

func (a *App) disconnectSession(id string, expected *session) bool {
	a.mu.Lock()
	s := a.sessions[id]
	if s == nil || (expected != nil && s != expected) {
		a.mu.Unlock()
		return false
	}
	delete(a.sessions, id)
	s.cancel()
	a.mu.Unlock()
	if s.client != nil {
		s.client.Close()
	}
	return true
}

func (a *App) active(id string) (*session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[id]
	if s == nil || s.client == nil || s.ctx.Err() != nil {
		return nil, errOffline
	}
	return s, nil
}

func (a *App) Input(id, data string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	return s.client.Write([]byte(data))
}

func (a *App) Resize(id string, cols, rows int) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	return s.client.Resize(cols, rows)
}
