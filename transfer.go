package main

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/FistBaoZi/yansdssh/internal/drag"
	"github.com/FistBaoZi/yansdssh/internal/files"
)

func (a *App) PickKey() (string, error) {
	if err := a.store.unlocked(); err != nil {
		return "", err
	}
	file, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择 SSH 私钥文件"})
	if err != nil {
		return "", errors.New("无法选择私钥文件")
	}
	return file, nil
}

func (a *App) List(id, dir string) (files.Listing, error) {
	s, err := a.active(id)
	if err != nil {
		return files.Listing{}, err
	}
	c, err := s.client.SFTP()
	if err != nil {
		return files.Listing{}, err
	}
	return files.List(c, dir)
}

func (a *App) Mkdir(id, dir, name string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	c, err := s.client.SFTP()
	if err != nil {
		return err
	}
	return files.Mkdir(c, dir, name)
}

func (a *App) Upload(id, dir string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	selected, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传的文件"})
	if err != nil {
		return errors.New("无法打开文件选择窗口")
	}
	return a.uploadPaths(id, s, dir, selected)
}

func (a *App) UploadFolder(id, dir string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	local, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择要上传的文件夹"})
	if err != nil {
		return errors.New("无法打开文件夹选择窗口")
	}
	if local == "" {
		return nil
	}
	return a.uploadPaths(id, s, dir, []string{local})
}

func (a *App) UploadDrop(id, dir string, paths []string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	a.mu.Lock()
	dragging := a.dragging
	a.mu.Unlock()
	if dragging {
		return nil
	}
	if len(paths) == 0 {
		return errors.New("未识别到本地路径，请使用上传按钮")
	}
	return a.uploadPaths(id, s, dir, paths)
}

func (a *App) uploadPaths(id string, s *session, dir string, paths []string) error {
	if !path.IsAbs(dir) {
		return errors.New("请先打开目标目录")
	}
	var batch []Transfer
	targets := make(map[string]bool)
	for _, local := range paths {
		local = filepath.Clean(local)
		name := filepath.Base(local)
		if !filepath.IsAbs(local) || safeName(name) != name || filepath.Dir(local) == local {
			return errors.New("请选择普通文件或文件夹，不能上传整个磁盘")
		}
		if rel, err := filepath.Rel(filepath.Join(os.TempDir(), "YunQiaoSSH-Drag"), local); err == nil && filepath.IsLocal(rel) {
			return errors.New("无法直接上传拖出时产生的临时文件")
		}
		info, err := os.Lstat(local)
		if err != nil {
			return errors.New("无法读取本地项目 " + name)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("不支持上传链接或特殊文件 " + name)
		}
		target := path.Join(dir, name)
		if targets[target] {
			return errors.New("本次上传包含重名项目，请分开上传")
		}
		targets[target] = true
		batch = append(batch, Transfer{Session: id, Local: local, Remote: target, Upload: true, Folder: info.IsDir()})
	}
	for _, t := range batch {
		a.enqueue(s, t)
	}
	return nil
}

func safeName(name string) string {
	if name == "." || !filepath.IsLocal(name) || name != filepath.Base(name) ||
		strings.ContainsAny(name, "<>:\"/\\|?*") || strings.TrimRight(name, ". ") != name ||
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return "下载文件"
	}
	return name
}

func remoteItem(dir, name string) (string, error) {
	if !path.IsAbs(dir) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", errors.New("远程路径无效")
	}
	return path.Join(dir, name), nil
}

func (a *App) Download(id, dir, name string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	target, err := remoteItem(dir, name)
	if err != nil {
		return err
	}
	local, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: "将远程文件另存为", DefaultFilename: safeName(name)})
	if err != nil {
		return errors.New("无法打开文件保存窗口")
	}
	if local != "" {
		a.startTransfer(id, s, local, target, false)
	}
	return nil
}

func (a *App) DownloadFolder(id, dir, name string) error {
	s, err := a.active(id)
	if err != nil {
		return err
	}
	target, err := remoteItem(dir, name)
	if err != nil {
		return err
	}
	if safeName(name) != name {
		return errors.New("文件夹名称不适用于 Windows，请先在服务器上改名")
	}
	dest, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择下载位置，将在其中创建文件夹 " + name})
	if err != nil {
		return errors.New("无法选择下载位置")
	}
	if dest != "" {
		a.enqueue(s, Transfer{Session: id, Local: filepath.Join(dest, name), Remote: target, Folder: true})
	}
	return nil
}

type Transfer struct {
	ID       string `json:"id"`
	Session  string `json:"session"`
	Host     string `json:"host"`
	Upload   bool   `json:"upload"`
	Folder   bool   `json:"folder"`
	Explorer bool   `json:"explorer"`
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	Done     int64  `json:"done"`
	Total    int64  `json:"total"`
	Resumed  int64  `json:"resumed"`
	State    string `json:"state"`
	Message  string `json:"message"`
}

func (a *App) startTransfer(id string, s *session, local, target string, upload bool) {
	a.enqueue(s, Transfer{Session: id, Upload: upload, Local: local, Remote: target})
}

func (a *App) enqueue(s *session, t Transfer) {
	ctx, finish := a.beginJob(s, &t)
	if finish == nil {
		return
	}
	go func() { finish(a.transfer(ctx, s, &t)) }()
}

func (a *App) beginJob(s *session, t *Transfer) (context.Context, func(error)) {
	t.ID, t.Host, t.State = uuid.NewString(), s.label, "waiting"
	a.mu.Lock()
	if a.quitting || s.ctx.Err() != nil {
		a.mu.Unlock()
		return nil, nil
	}
	ctx, cancel := context.WithCancel(s.ctx)
	a.jobs[t.ID] = cancel
	a.transfers.Add(1)
	a.mu.Unlock()
	a.emit("transfer", *t)
	return ctx, func(err error) {
		defer a.transfers.Done()
		defer cancel()
		defer func() { a.mu.Lock(); delete(a.jobs, t.ID); a.mu.Unlock() }()
		switch {
		case err == nil:
			t.State = "success"
		case errors.Is(err, context.Canceled) || ctx.Err() != nil:
			t.State = "cancelled"
		default:
			t.State = "failed"
			t.Message = err.Error()
		}
		if t.State != "success" && !t.Explorer {
			a.rememberInterrupted(s, *t)
		}
		a.emit("transfer", *t)
	}
}

// DragOut starts the native copy while the left button is still down. Only
// start a transfer if the drop target asks Windows for the file contents.
func (a *App) DragOut(id, dir, name string, folder bool) (bool, error) {
	s, err := a.active(id)
	if err != nil {
		return false, err
	}
	target, err := remoteItem(dir, name)
	if err != nil {
		return false, err
	}
	if safeName(name) != name {
		return false, errors.New("此名称不适用于 Windows，请使用下载按钮或先改名")
	}
	a.mu.Lock()
	if a.dragging || a.quitting {
		a.mu.Unlock()
		return false, nil
	}
	a.dragging = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.dragging = false; a.mu.Unlock() }()
	t := Transfer{Session: id, Remote: target, Folder: folder, Explorer: true}
	var finish func(error)
	var copyErr error
	dropped, err := drag.Start(s.ctx, name, func(local string) error {
		if finish != nil {
			return copyErr
		}
		var ctx context.Context
		ctx, finish = a.beginJob(s, &t)
		if finish == nil {
			return errOffline
		}
		t.Local = local
		copyErr = a.transfer(ctx, s, &t)
		return copyErr
	})
	if finish != nil {
		switch {
		case copyErr != nil:
			finish(copyErr)
		case err != nil:
			finish(err)
		case !dropped:
			finish(context.Canceled)
		default:
			finish(nil)
		}
		return dropped, nil
	}
	return dropped, err
}

func (a *App) transfer(ctx context.Context, s *session, t *Transfer) error {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	c, err := s.client.SFTP()
	if err != nil {
		return err
	}
	if !t.Explorer && s.fingerprint != "" {
		dir := filepath.Join(filepath.Dir(a.store.file), "resume")
		ctx = files.WithResume(ctx, dir, s.label+"\x00"+s.fingerprint, s.client.PrefixSHA256, func(n int64) { t.Resumed += n })
	}
	transfer, dest := files.Download, t.Local
	if t.Upload {
		transfer, dest = files.Upload, t.Remote
	}
	if t.Folder {
		if t.Upload {
			transfer = files.UploadTree
		} else {
			transfer = files.DownloadTree
		}
	}
	notify := func(done, total int64) {
		t.Done, t.Total, t.State = done, total, "running"
		a.emit("transfer", *t)
	}
	err = transfer(ctx, c, t.Local, t.Remote, false, notify)
	if !errors.Is(err, files.ErrExists) {
		return err
	}
	if t.Explorer {
		return errors.New("临时目录中出现同名项目，请重试")
	}
	title, detail := "覆盖已有文件？", "目标文件已存在，覆盖后将无法恢复。"
	if t.Folder {
		title, detail = "合并文件夹并覆盖同名文件？", "合并此目录及子目录，将覆盖同名文件。仅存在于目标目录中的项目会保留。"
	}
	if !a.ask(ctx, "overwrite", title, detail, dest) {
		return context.Canceled
	}
	return transfer(ctx, c, t.Local, t.Remote, true, notify)
}

func (a *App) CancelTransfer(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cancel := a.jobs[id]; cancel != nil {
		cancel()
	}
}
