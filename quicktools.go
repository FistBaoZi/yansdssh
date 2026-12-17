package main

import (
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Kept outside Library so normal session updates never send command bodies
// or saved directories to the WebView.
type SavedCommand struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"`
}

type directoryBookmark struct {
	Address, Username, Dir string
}

func validSingleLine(text string) bool {
	return utf8.ValidString(text) && strings.TrimSpace(text) != "" &&
		strings.IndexFunc(text, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control)
		}) == -1
}

func (a *App) ListCommands() ([]SavedCommand, error) {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return nil, s.readErr
	}
	if s.key == nil {
		return nil, errLocked
	}
	return append([]SavedCommand{}, s.data.Commands...), nil
}

func (a *App) SaveCommand(id, name, text string) error {
	return a.store.update(func(d *vaultData) error {
		name = strings.TrimSpace(name)
		if !validSingleLine(name) || utf8.RuneCountInString(name) > 64 {
			return errors.New("请输入 1 到 64 个字符的命令名称")
		}
		// Preserve intentional shell whitespace. Never strip line breaks or
		// control sequences to turn a multi-line paste into a different command.
		if !validSingleLine(text) || utf8.RuneCountInString(text) > 4096 {
			return errors.New("命令须为单行，不能含控制字符，最多 4096 个字符")
		}
		index := -1
		for i, item := range d.Commands {
			if id != "" && item.ID == id {
				index = i
			} else if strings.EqualFold(item.Name, name) {
				return errors.New("命令名称已存在，请换一个名称")
			}
		}
		if id == "" {
			d.Commands = append(d.Commands, SavedCommand{ID: uuid.NewString(), Name: name, Text: text})
		} else if index < 0 {
			return errors.New("命令已删除，请重新打开常用命令")
		} else {
			d.Commands[index] = SavedCommand{ID: id, Name: name, Text: text}
		}
		return nil
	})
}

func (a *App) DeleteCommand(id string) error {
	return a.store.update(func(d *vaultData) error {
		i := slices.IndexFunc(d.Commands, func(item SavedCommand) bool { return item.ID == id && id != "" })
		if i < 0 {
			return errors.New("命令不存在或已删除")
		}
		d.Commands = slices.Delete(d.Commands, i, i+1)
		return nil
	})
}

func (a *App) ListBookmarks(profile Profile) ([]string, error) {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return nil, s.readErr
	}
	if s.key == nil {
		return nil, errLocked
	}
	if err := profile.normalize(); err != nil {
		return nil, err
	}
	address := profile.address()
	dirs := []string{}
	for _, mark := range s.data.Bookmarks {
		if mark.Address == address && mark.Username == profile.Username {
			dirs = append(dirs, mark.Dir)
		}
	}
	return dirs, nil
}

func (a *App) SetBookmark(profile Profile, dir string, saved bool) error {
	return a.store.update(func(d *vaultData) error {
		if err := profile.normalize(); err != nil {
			return err
		}
		if !path.IsAbs(dir) || path.Clean(dir) != dir || !validSingleLine(dir) {
			return errors.New("请先打开有效的远程目录")
		}
		mark := directoryBookmark{Address: profile.address(), Username: profile.Username, Dir: dir}
		i := slices.Index(d.Bookmarks, mark)
		if saved && i < 0 {
			d.Bookmarks = append(d.Bookmarks, mark)
		} else if !saved && i >= 0 {
			d.Bookmarks = slices.Delete(d.Bookmarks, i, i+1)
		}
		return nil
	})
}
