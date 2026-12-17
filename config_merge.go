package main

import (
	"bytes"
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Never interpret a path from a backup as a local file. A non-empty value
// identifies key authentication in the existing session editor and vault.
const importedKey = ":yansdssh-key:"

type portableSession struct {
	Profile Profile
	Key     *credential `json:",omitempty"`
}

// Only the host keys referenced by these sessions travel to the new device.
// Local unlock information and recent (possibly one-off) connections stay local.
type configBackup struct {
	Groups    []Group
	Sessions  []portableSession
	Trusted   map[string]HostKey
	Commands  []SavedCommand
	Bookmarks []directoryBookmark
}

func portableConfig(d vaultData) (configBackup, error) {
	data := configBackup{Groups: d.Library.Groups, Trusted: make(map[string]HostKey), Commands: d.Commands, Bookmarks: d.Bookmarks}
	hosts := make(map[string]HostKey)
	for _, h := range d.Library.Trusted {
		hosts[h.Address] = h
	}
	for _, p := range d.Library.Profiles {
		session := portableSession{}
		if h, ok := hosts[p.address()]; ok {
			data.Trusted[h.Address] = h
			if c, ok := d.Keys[p.ID]; ok && c.Fingerprint == h.Fingerprint && (len(c.Key) > 0) == (p.KeyPath != "") {
				session.Key = &c
			}
		}
		p.ID, p.LastUsed, p.Saved = "", 0, false
		if p.KeyPath != "" {
			p.KeyPath = importedKey
		}
		session.Profile = p
		data.Sessions = append(data.Sessions, session)
	}
	if len(data.Sessions)+len(data.Groups)+len(data.Commands)+len(data.Bookmarks) == 0 {
		return configBackup{}, errors.New("暂无可导出的配置，请先保存会话、分组、常用命令或目录书签")
	}
	return data, data.validate()
}

func (data configBackup) clearSecrets() {
	for _, s := range data.Sessions {
		if s.Key != nil {
			clear(s.Key.Key)
			clear(s.Key.Secret)
		}
	}
}

func (data configBackup) validate() error {
	groups := map[string]bool{"": true}
	for _, g := range data.Groups {
		if groups[g.ID] || strings.TrimSpace(g.Name) != g.Name || (Library{}).checkGroupName("", g.Name) != nil {
			return errConfig
		}
		groups[g.ID] = true
	}
	for _, s := range data.Sessions {
		p := s.Profile
		if p.normalize() != nil || p != s.Profile || !groups[p.GroupID] || !validSingleLine(p.Name) ||
			!validSingleLine(p.Host) || !validSingleLine(p.Username) || p.KeyPath != "" && p.KeyPath != importedKey {
			return errConfig
		}
		h, pinned := data.Trusted[p.address()]
		if pinned && (h.Address != p.address() || !validSingleLine(h.Fingerprint)) {
			return errConfig
		}
		if c := s.Key; c != nil {
			if !pinned || c.Fingerprint != h.Fingerprint || (len(c.Key) > 0) != (p.KeyPath != "") || len(c.Key) > 1<<20 ||
				len(c.Key) == 0 && len(c.Secret) == 0 {
				return errConfig
			}
		}
	}
	for _, cmd := range data.Commands {
		if !validSingleLine(cmd.Name) || utf8.RuneCountInString(cmd.Name) > 64 || !validSingleLine(cmd.Text) || utf8.RuneCountInString(cmd.Text) > 4096 {
			return errConfig
		}
	}
	for _, m := range data.Bookmarks {
		if !validSingleLine(m.Address) || !validSingleLine(m.Username) || !validSingleLine(m.Dir) || !path.IsAbs(m.Dir) || path.Clean(m.Dir) != m.Dir {
			return errConfig
		}
	}
	return nil
}

type sessionIdentity struct {
	group, name, address, user string
	key                        bool
}

func identityOf(p Profile) sessionIdentity {
	return sessionIdentity{p.GroupID, p.Name, p.address(), p.Username, p.KeyPath != ""}
}

func (data configBackup) merge(d *vaultData) ConfigImportResult {
	var result ConfigImportResult
	l := &d.Library
	byName := make(map[string]string)
	for _, g := range l.Groups {
		byName[strings.ToUpper(g.Name)] = g.ID
	}
	groupIDs := make(map[string]string)
	for _, g := range data.Groups {
		name := strings.ToUpper(g.Name)
		if byName[name] == "" {
			byName[name] = uuid.NewString()
			l.Groups = append(l.Groups, Group{ID: byName[name], Name: g.Name})
			result.Groups++
		}
		groupIDs[g.ID] = byName[name]
	}
	// Count rather than coalesce same-named sessions that use different keys.
	existing := make(map[sessionIdentity]int)
	for _, p := range l.Profiles {
		existing[identityOf(p)]++
	}
	trusted := make(map[string]string)
	for _, h := range l.Trusted {
		trusted[h.Address] = h.Fingerprint
	}
	for _, s := range data.Sessions {
		p := s.Profile
		p.GroupID = groupIDs[p.GroupID]
		addr := p.address()
		h, pinned := data.Trusted[addr]
		local, known := trusted[addr]
		if pinned && known && local != h.Fingerprint {
			result.Conflicts++
			continue
		}
		id := identityOf(p)
		if existing[id] > 0 {
			existing[id]--
			result.Skipped++
			continue
		}
		p.ID, p.Saved, p.LastUsed = uuid.NewString(), false, 0
		l.Profiles = append(l.Profiles, p)
		result.Profiles++
		if pinned && !known {
			l.Trusted = append(l.Trusted, h)
			trusted[addr] = h.Fingerprint
		}
		if c := s.Key; c != nil {
			d.Keys[p.ID] = credential{Secret: bytes.Clone(c.Secret), Key: bytes.Clone(c.Key), Fingerprint: c.Fingerprint}
			result.Credentials++
		}
	}
	names := make(map[string]bool)
	for _, cmd := range d.Commands {
		names[strings.ToUpper(cmd.Name)] = true
	}
	for _, cmd := range data.Commands {
		name := strings.ToUpper(cmd.Name)
		if !names[name] {
			cmd.ID = uuid.NewString()
			d.Commands = append(d.Commands, cmd)
			names[name] = true
			result.Commands++
		}
	}
	marks := make(map[directoryBookmark]bool)
	for _, mark := range d.Bookmarks {
		marks[mark] = true
	}
	for _, mark := range data.Bookmarks {
		if !marks[mark] {
			d.Bookmarks = append(d.Bookmarks, mark)
			marks[mark] = true
			result.Bookmarks++
		}
	}
	return result
}
