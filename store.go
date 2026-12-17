package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Profile deliberately has no field for credentials.
type Profile struct {
	ID       string `json:"id"`
	GroupID  string `json:"groupId"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	KeyPath  string `json:"keyPath"`
	Saved    bool   `json:"saved"`
	Favorite bool   `json:"favorite"`
	LastUsed int64  `json:"lastUsed"`
}

type HostKey struct {
	Address     string `json:"address"`
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
}

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Library struct {
	Groups   []Group   `json:"groups"`
	Profiles []Profile `json:"profiles"`
	Recent   []Profile `json:"recent"`
	Trusted  []HostKey `json:"trusted"`
}

func (p *Profile) normalize() error {
	p.Host = strings.TrimSpace(p.Host)
	if strings.HasPrefix(p.Host, "[") && strings.HasSuffix(p.Host, "]") {
		p.Host = p.Host[1 : len(p.Host)-1]
	}
	p.Username = strings.TrimSpace(p.Username)
	p.Name = strings.TrimSpace(p.Name)
	if p.Host == "" || strings.ContainsAny(p.Host, " \r\n\t\x00/@[]\\") ||
		(strings.Contains(p.Host, ":") && net.ParseIP(strings.SplitN(p.Host, "%", 2)[0]) == nil) {
		return errors.New("请填写主机名或 IP 地址，端口请单独填写")
	}
	if p.Port < 1 || p.Port > 65535 {
		return errors.New("端口必须在 1 到 65535 之间")
	}
	if p.Username == "" || strings.ContainsAny(p.Username, "\r\n\x00") {
		return errors.New("请填写有效的用户名")
	}
	if p.Name == "" {
		p.Name = p.Host
	}
	return nil
}

func (p Profile) address() string {
	return net.JoinHostPort(strings.ToLower(p.Host), strconv.Itoa(p.Port))
}

func (p Profile) matches(other Profile) bool {
	return p.address() == other.address() && p.Username == other.Username && p.KeyPath == other.KeyPath
}

func (l Library) clone() Library {
	return Library{
		Groups:   slices.Clone(l.Groups),
		Profiles: slices.Clone(l.Profiles),
		Recent:   slices.Clone(l.Recent),
		Trusted:  slices.Clone(l.Trusted),
	}
}

var errGroupMissing = errors.New("分组已不存在，请重新选择")

func (l Library) groupIndex(id string) int {
	return slices.IndexFunc(l.Groups, func(g Group) bool { return id != "" && g.ID == id })
}

// An empty ID represents the built-in “未分组” section.
func (l Library) validGroup(id string) bool {
	return id == "" || l.groupIndex(id) >= 0
}

func (l Library) checkGroupName(id, name string) error {
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("分组名称需为 1 到 64 个字符，不能包含控制字符")
	}
	if name == "未分组" {
		return errors.New("“未分组”是保留名称，请换一个名称")
	}
	for _, group := range l.Groups {
		if group.ID != id && strings.EqualFold(group.Name, name) {
			return errors.New("已有同名分组，请换一个名称")
		}
	}
	return nil
}

// Keep the connection history when a session is removed or retargeted.
func (l Library) syncRecent(id string, saved *Profile) {
	for i := range l.Recent {
		r := &l.Recent[i]
		if r.ID != id || id == "" {
			continue
		}
		if saved == nil || !saved.matches(*r) {
			r.ID, r.GroupID, r.Favorite = "", "", false
		} else {
			r.Name, r.GroupID, r.Favorite = saved.Name, saved.GroupID, saved.Favorite
		}
	}
}

func (d vaultData) find(id string) (Profile, bool) {
	for _, v := range d.Library.Profiles {
		if v.ID == id && id != "" {
			return v, true
		}
	}
	return Profile{}, false
}
func (d vaultData) valid(p Profile, c credential) bool {
	stored, ok := d.find(p.ID)
	if !ok || !p.matches(stored) || c.Fingerprint == "" || ((len(c.Key) > 0) != (p.KeyPath != "")) {
		return false
	}
	for _, h := range d.Library.Trusted {
		if h.Address == p.address() && h.Fingerprint == c.Fingerprint {
			return true
		}
	}
	return false
}

// Secret holds a passphrase for key-based logins. Only expose password logins.
func (d vaultData) savedPassword(p Profile) (string, bool) {
	c := d.Keys[p.ID]
	if p.KeyPath != "" || len(c.Key) != 0 || len(c.Secret) == 0 || !d.valid(p, c) {
		return "", false
	}
	return string(c.Secret), true
}

func (a *App) ViewPassword(current string, p Profile) (string, error) {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.confirm(current); err != nil {
		return "", err
	}
	password, ok := s.data.savedPassword(p)
	if !ok {
		return "", errors.New("此会话没有可查看的密码，或会话信息已更改")
	}
	return password, nil
}

func (s *store) view() (Library, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return Library{}, s.readErr
	}
	if s.key == nil {
		return Library{}, errLocked
	}
	out := s.data.Library.clone()
	for _, list := range [][]Profile{out.Profiles, out.Recent} {
		for i, p := range list {
			list[i].Saved = s.data.valid(p, s.data.Keys[p.ID])
		}
	}
	return out, nil
}

func (s *store) update(change func(*vaultData) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return s.readErr
	}
	if s.key == nil {
		return errLocked
	}
	v := vaultData{
		Library:      s.data.Library.clone(),
		Keys:         maps.Clone(s.data.Keys),
		Commands:     slices.Clone(s.data.Commands),
		Bookmarks:    slices.Clone(s.data.Bookmarks),
		BlockedIPs:   slices.Clone(s.data.BlockedIPs),
		AutoBlockOff: maps.Clone(s.data.AutoBlockOff),
	}
	if v.Keys == nil {
		v.Keys = make(map[string]credential)
	}
	if err := change(&v); err != nil {
		return err
	}
	return s.commit(v, s.header, s.key)
}

func (s *store) remember(p Profile) error {
	return s.record(context.Background(), p, nil)
}

func (s *store) record(ctx context.Context, p Profile, auth *credential) error {
	_, err := s.recordProfile(ctx, p, auth)
	return err
}

// Return the exact saved ID, even when a quick connection created a new profile.
func (s *store) recordProfile(ctx context.Context, p Profile, auth *credential) (string, error) {
	err := s.update(func(d *vaultData) error {
		if ctx.Err() != nil {
			return errOffline
		}
		l := &d.Library
		// A connection can finish after its session's metadata has changed.
		p.Favorite = false
		if p.ID != "" {
			if current, ok := d.find(p.ID); ok && current.matches(p) {
				p = current
			} else if auth != nil {
				return errCredential
			} else {
				p.ID, p.GroupID = "", ""
			}
		} else if !l.validGroup(p.GroupID) {
			p.GroupID = ""
		}
		p.Saved = false
		p.LastUsed = 0
		if auth != nil {
			if p.ID == "" {
				p.ID = uuid.NewString()
				l.Profiles = append(l.Profiles, p)
			}
			if !d.valid(p, *auth) {
				return errCredential
			}
			d.Keys[p.ID] = credential{bytes.Clone(auth.Secret), bytes.Clone(auth.Key), auth.Fingerprint}
		}
		p.LastUsed = time.Now().UnixMilli()
		l.Recent = slices.DeleteFunc(l.Recent, func(r Profile) bool { return r.address() == p.address() && r.Username == p.Username })
		l.Recent = append([]Profile{p}, l.Recent...)
		l.Recent = l.Recent[:min(len(l.Recent), 20)]
		return nil
	})
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

func (s *store) retrieve(p Profile) (credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return credential{}, errLocked
	}
	c := s.data.Keys[p.ID]
	if !s.data.valid(p, c) {
		return credential{}, errCredential
	}
	return credential{bytes.Clone(c.Secret), bytes.Clone(c.Key), c.Fingerprint}, nil
}

func (a *App) Library() (Library, error) { return a.store.view() }

func (a *App) CreateGroup(name string) (Group, error) {
	group := Group{ID: uuid.NewString(), Name: strings.TrimSpace(name)}
	err := a.store.update(func(d *vaultData) error {
		l := &d.Library
		if err := l.checkGroupName("", group.Name); err != nil {
			return err
		}
		l.Groups = append(l.Groups, group)
		return nil
	})
	if err != nil {
		return Group{}, err
	}
	return group, nil
}

func (a *App) RenameGroup(id, name string) error {
	name = strings.TrimSpace(name)
	return a.store.update(func(d *vaultData) error {
		l := &d.Library
		i := l.groupIndex(id)
		if i < 0 {
			return errGroupMissing
		}
		if err := l.checkGroupName(id, name); err != nil {
			return err
		}
		l.Groups[i].Name = name
		return nil
	})
}

func (a *App) DeleteGroup(id string) error {
	return a.store.update(func(d *vaultData) error {
		l := &d.Library
		i := l.groupIndex(id)
		if i < 0 {
			return errGroupMissing
		}
		l.Groups = slices.Delete(l.Groups, i, i+1)
		for _, list := range [][]Profile{l.Profiles, l.Recent} {
			for j := range list {
				if list[j].GroupID == id {
					list[j].GroupID = ""
				}
			}
		}
		return nil
	})
}

func (a *App) MoveProfile(id, groupID string) error {
	return a.store.updateProfile(id, func(l *Library, p *Profile) error {
		if !l.validGroup(groupID) {
			return errGroupMissing
		}
		p.GroupID = groupID
		return nil
	})
}

func (a *App) SetFavorite(id string, favorite bool) error {
	return a.store.updateProfile(id, func(_ *Library, p *Profile) error {
		p.Favorite = favorite
		return nil
	})
}

func (s *store) updateProfile(id string, change func(*Library, *Profile) error) error {
	return s.update(func(d *vaultData) error {
		l := &d.Library
		for i := range l.Profiles {
			p := &l.Profiles[i]
			if p.ID == id && id != "" {
				if err := change(l, p); err != nil {
					return err
				}
				l.syncRecent(id, p)
				return nil
			}
		}
		return errors.New("会话已被移除，请刷新后重试")
	})
}

func (a *App) SaveProfile(p Profile) (Profile, error) {
	if err := p.normalize(); err != nil {
		return Profile{}, err
	}
	p.LastUsed = 0
	p.Saved = false
	p.Favorite = false
	err := a.store.update(func(d *vaultData) error {
		l := &d.Library
		if !l.validGroup(p.GroupID) {
			return errGroupMissing
		}
		if p.ID == "" {
			p.ID = uuid.NewString()
			l.Profiles = append(l.Profiles, p)
			return nil
		}
		for i, old := range l.Profiles {
			if old.ID == p.ID {
				if !old.matches(p) {
					delete(d.Keys, p.ID)
				}
				p.Favorite = old.Favorite
				l.Profiles[i] = p
				l.syncRecent(p.ID, &p)
				p.Saved = d.valid(p, d.Keys[p.ID])
				return nil
			}
		}
		return errors.New("会话已被移除，请重新新建会话")
	})
	return p, err
}

func (a *App) DeleteProfile(id string) error {
	return a.store.update(func(d *vaultData) error {
		l := &d.Library
		l.Profiles = slices.DeleteFunc(l.Profiles, func(p Profile) bool { return p.ID == id })
		l.syncRecent(id, nil)
		delete(d.Keys, id)
		return nil
	})
}

func (a *App) ForgetCredential(id string) error {
	return a.store.update(func(d *vaultData) error {
		delete(d.Keys, id)
		return nil
	})
}

func (a *App) ClearRecent() error {
	return a.store.update(func(d *vaultData) error { d.Library.Recent = nil; return nil })
}

func (a *App) ForgetKey(key HostKey) error {
	return a.store.update(func(d *vaultData) error {
		l := &d.Library
		l.Trusted = slices.DeleteFunc(l.Trusted, func(k HostKey) bool { return k == key })
		for _, p := range l.Profiles {
			if p.address() == key.Address && d.Keys[p.ID].Fingerprint == key.Fingerprint {
				delete(d.Keys, p.ID)
			}
		}
		return nil
	})
}

func (l Library) check(key HostKey) (bool, error) {
	for _, v := range l.Trusted {
		if key.Address == v.Address {
			if key.Fingerprint != v.Fingerprint {
				return false, fmt.Errorf("%s 的主机指纹已变化，已阻止连接。请通过可信渠道向管理员核实新指纹 %s。确认服务器已更换密钥后，可在设置中移除旧指纹。", key.Address, key.Fingerprint)
			}
			return true, nil
		}
	}
	return false, nil
}

func (s *store) trust(key HostKey) error {
	return s.trustWhile(context.Background(), key)
}
func (s *store) trustWhile(ctx context.Context, key HostKey) error {
	return s.update(func(d *vaultData) error {
		if ctx.Err() != nil {
			return errOffline
		}
		l := &d.Library
		if found, err := l.check(key); found || err != nil {
			return err
		}
		l.Trusted = append(l.Trusted, key)
		return nil
	})
}
