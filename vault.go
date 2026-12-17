package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unicode"

	"golang.org/x/crypto/argon2"
)

const legacyMagic = "YunQiaoSSH\x00v1\n"
const vaultMagic = "YunQiaoSSH\x00v2\n"
const maxVaultSize = 128 << 20

var (
	errLocked       = errors.New("请先解锁烟神殿SSH")
	errUnlock       = errors.New("管理员密码不正确，或本机数据已损坏")
	errInvalidStore = errors.New("无法读取本机配置，请保留原文件并检查文件完整性和访问权限")
	errCredential   = errors.New("会话信息或已保存的凭据已变化，请重新输入")
)

type AuthState struct {
	Configured bool `json:"configured"`
	Unlocked   bool `json:"unlocked"`
}

// The version fixes the KDF parameters. The public fields are authenticated
// as additional data and never contain SSH profile or password information.
type envelope struct {
	LegacyUsername string `json:"Username,omitempty"` // Used only to authenticate 1.2.0 files.
	Salt           []byte
	Ciphertext     []byte
}
type credential struct {
	Secret      []byte
	Key         []byte
	Fingerprint string
}
type vaultData struct {
	Library      Library
	Keys         map[string]credential
	Commands     []SavedCommand      `json:",omitempty"`
	Bookmarks    []directoryBookmark `json:",omitempty"`
	BlockedIPs   []BlockedIP         `json:",omitempty"`
	AutoBlockOff map[string]bool     `json:",omitempty"`
}
type store struct {
	mu         sync.Mutex
	file       string
	readErr    error
	digest     [32]byte
	exists     bool
	header     envelope
	key        []byte
	data       vaultData
	generation uint64
}

func readConfig(filename string) ([]byte, bool, error) {
	file, err := os.Open(filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errInvalidStore
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxVaultSize+1))
	if err != nil || len(b) > maxVaultSize {
		return nil, false, errInvalidStore
	}
	return b, true, nil
}

func openStore(dir string) *store {
	s := &store{file: filepath.Join(dir, "library.json")}
	if dir == "" {
		s.readErr = errors.New("无法确定用户配置目录")
		return s
	}
	raw, exists, err := readConfig(s.file)
	s.exists, s.readErr, s.digest = exists, err, sha256.Sum256(raw)
	if err != nil || !exists {
		return s
	}
	encoded, current := bytes.CutPrefix(raw, []byte(vaultMagic))
	legacy := false
	if !current {
		encoded, legacy = bytes.CutPrefix(raw, []byte(legacyMagic))
	}
	if current || legacy {
		if json.Unmarshal(encoded, &s.header) != nil || len(s.header.Salt) != 16 ||
			legacy != (s.header.LegacyUsername != "") || len(s.header.Ciphertext) < 28 {
			s.readErr = errInvalidStore
		}
	} else {
		var old map[string]json.RawMessage
		if json.Unmarshal(raw, &old) != nil || old["profiles"] == nil && old["trusted"] == nil && old["recent"] == nil || json.Unmarshal(raw, &s.data.Library) != nil {
			s.readErr = errInvalidStore
		}
	}
	return s
}

func derive(password string, salt []byte) []byte {
	in := []byte(password)
	defer clear(in)
	return argon2.IDKey(in, salt, 3, 64*1024, 4, 32)
}
func validatePassword(password string) error {
	nonspace := 0
	for _, r := range password {
		if !unicode.IsSpace(r) {
			nonspace++
		}
	}
	if nonspace < 10 {
		return errors.New("密码至少需要 10 个非空白字符")
	}
	if len(password) > 4096 {
		return errors.New("密码太长，请缩短后重试")
	}
	return nil
}
func (e envelope) aad() []byte {
	if e.LegacyUsername != "" {
		return append([]byte(legacyMagic+e.LegacyUsername+"\x00"), e.Salt...)
	}
	return append([]byte(vaultMagic), e.Salt...)
}
func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errLocked
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *store) commit(next vaultData, e envelope, key []byte) error {
	if s.readErr != nil {
		return s.readErr
	}
	aead, err := gcm(key)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(next)
	if err != nil {
		return errors.New("无法编码会话数据")
	}
	defer clear(plain)
	// Upgrade the old header on the next ordinary save, never on a failed unlock.
	e.LegacyUsername = ""
	e.Ciphertext = aead.Seal(nil, nil, plain, e.aad())
	raw, err := json.Marshal(e)
	if err != nil || len(raw)+len(vaultMagic) > maxVaultSize {
		return errors.New("会话库过大，请清理不用的凭据后重试")
	}
	raw = append([]byte(vaultMagic), raw...)
	current, exists, err := readConfig(s.file)
	if err != nil || exists != s.exists || s.digest != sha256.Sum256(current) {
		return errors.New("本机配置已在程序外更改，未覆盖。请重启烟神殿SSH")
	}
	dir := filepath.Dir(s.file)
	if os.MkdirAll(dir, 0700) != nil {
		return errors.New("无法创建配置目录")
	}
	if err = writeAtomic(s.file, raw); err != nil {
		return fmt.Errorf("无法保存配置，请检查 %s 的权限和空间", dir)
	}
	s.exists, s.digest, s.data, s.header = true, sha256.Sum256(raw), next, e
	return nil
}

func writeAtomic(dest string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(dest), ".yunqiao-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), dest)
}

func (a *App) AuthStatus() (AuthState, error) {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return AuthState{}, s.readErr
	}
	return AuthState{Configured: s.header.Salt != nil, Unlocked: s.key != nil}, nil
}

func (a *App) SetAdminPassword(password string) error {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return s.readErr
	}
	if s.header.Salt != nil || s.key != nil {
		return errors.New("已设置管理员密码，请直接解锁")
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	return s.rotate(password)
}

func (s *store) rotate(password string) error {
	e := envelope{Salt: make([]byte, 16)}
	rand.Read(e.Salt)
	key := derive(password, e.Salt)
	if err := s.commit(s.data, e, key); err != nil {
		clear(key)
		return err
	}
	clear(s.key)
	s.key = key
	s.generation++
	return nil
}

func (a *App) Unlock(password string) error {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return s.readErr
	}
	if s.key != nil {
		return errors.New("烟神殿SSH 已解锁")
	}
	e := s.header
	if e.Salt == nil {
		return errors.New("请先设置管理员密码")
	}
	if password == "" || len(password) > 4096 {
		return errUnlock
	}
	key := derive(password, e.Salt)
	aead, err := gcm(key)
	if err != nil {
		clear(key)
		return errUnlock
	}
	plain, err := aead.Open(nil, nil, e.Ciphertext, e.aad())
	if err != nil {
		clear(key)
		return errUnlock
	}
	defer clear(plain)
	var next vaultData
	if json.Unmarshal(plain, &next) != nil {
		clear(key)
		return errInvalidStore
	}
	s.key, s.data = key, next
	return nil
}

func (s *store) confirm(current string) error {
	if s.key == nil {
		return errLocked
	}
	if len(current) > 4096 {
		return errUnlock
	}
	candidate := derive(current, s.header.Salt)
	defer clear(candidate)
	if subtle.ConstantTimeCompare(candidate, s.key) != 1 {
		return errors.New("当前管理员密码不正确")
	}
	return nil
}
func (a *App) ChangePassword(current, next string) error {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.confirm(current); err != nil {
		return err
	}
	if err := validatePassword(next); err != nil {
		return err
	}
	if current == next {
		return errors.New("新密码与当前管理员密码相同")
	}
	return s.rotate(next)
}

func (s *store) lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return
	}
	s.generation++
	clear(s.key)
	s.key = nil
	for _, c := range s.data.Keys {
		clear(c.Key)
		clear(c.Secret)
	}
	s.data = vaultData{}
}

func (s *store) unlocked() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return errLocked
	}
	return nil
}
