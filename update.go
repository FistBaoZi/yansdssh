package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	wails "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	releaseAPI     = "https://api.github.com/repos/FistBaoZi/yansdssh/releases/latest"
	releaseBase    = "https://github.com/FistBaoZi/yansdssh/releases/"
	updateAsset    = "yansdssh-windows-x64.exe"
	checksumMarker = "<!-- yansdssh-update-sha256:"
	maxReleaseSize = 1 << 20
	maxUpdateSize  = 100 << 20
)

type UpdateStatus struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	Available      bool   `json:"available"`
	Notes          string `json:"notes"`
}

type githubRelease struct {
	TagName    string               `json:"tag_name"`
	Body       string               `json:"body"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubReleaseAsset `json:"assets"`
}

type githubReleaseAsset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"browser_download_url"`
	Digest      string `json:"digest"`
}

func (a *App) CheckForUpdates() (UpdateStatus, error) {
	if err := a.store.unlocked(); err != nil {
		return UpdateStatus{}, err
	}
	status, _, err := latestUpdate(a.ctx)
	return status, err
}

// The public repository requires no GitHub login or SSH configuration.
func latestUpdate(parent context.Context) (UpdateStatus, githubReleaseAsset, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPI, nil)
	if err != nil {
		return UpdateStatus{}, githubReleaseAsset{}, err
	}
	req.Header.Set("User-Agent", "YansdSSH-Updater")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return UpdateStatus{}, githubReleaseAsset{}, errors.New("无法连接 GitHub，请检查网络后重试")
	}
	defer resp.Body.Close()
	return readRelease(resp, appVersion)
}

func readRelease(resp *http.Response, current string) (UpdateStatus, githubReleaseAsset, error) {
	var asset githubReleaseAsset
	switch resp.StatusCode {
	case http.StatusNotFound:
		return UpdateStatus{CurrentVersion: current}, asset, nil
	case http.StatusForbidden, http.StatusTooManyRequests:
		return UpdateStatus{}, asset, errors.New("GitHub 暂时限制了请求，请稍后再试")
	case http.StatusOK:
	default:
		return UpdateStatus{}, asset, fmt.Errorf("GitHub 版本查询失败（HTTP %d）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseSize+1))
	var release githubRelease
	if err != nil || len(body) > maxReleaseSize || json.Unmarshal(body, &release) != nil {
		return UpdateStatus{}, asset, errors.New("无法读取 GitHub 发布信息")
	}
	return updateStatus(release, current)
}

func updateStatus(release githubRelease, current string) (UpdateStatus, githubReleaseAsset, error) {
	status := UpdateStatus{CurrentVersion: current}
	var asset githubReleaseAsset
	local, err := parseVersion(current)
	if err != nil {
		return status, asset, errors.New("本机版本号无效")
	}
	latest, err := parseVersion(release.TagName)
	if err != nil || !strings.HasPrefix(release.TagName, "v") || release.Draft || release.Prerelease {
		return status, asset, errors.New("发布标签不是有效的正式版本")
	}
	status.LatestVersion = strings.TrimPrefix(release.TagName, "v")
	if compareVersion(latest, local) <= 0 {
		return status, asset, nil
	}
	for _, candidate := range release.Assets {
		if candidate.Name != updateAsset {
			continue
		}
		if asset.Name != "" || candidate.Size <= 0 || candidate.Size > maxUpdateSize ||
			candidate.DownloadURL != releaseBase+"download/"+release.TagName+"/"+updateAsset {
			return status, asset, errors.New("Windows 更新文件信息无效")
		}
		asset = candidate
	}
	if asset.Name == "" {
		return status, asset, errors.New("发布版本缺少 Windows x64 程序")
	}
	notes, suffix, found := strings.Cut(release.Body, checksumMarker)
	raw, tail, closed := strings.Cut(suffix, "-->")
	hash := strings.ToLower(strings.TrimSpace(raw))
	decoded, err := hex.DecodeString(hash)
	if !found || !closed || strings.TrimSpace(tail) != "" || err != nil || len(decoded) != sha256.Size ||
		(asset.Digest != "" && !strings.EqualFold(asset.Digest, "sha256:"+hash)) {
		return status, asset, errors.New("发布版本缺少有效的 SHA-256 校验值，或与 GitHub 附件不一致")
	}
	asset.Digest = "sha256:" + hash
	notes, _, _ = strings.Cut(notes, "## Windows x64 下载")
	status.Notes = strings.TrimSpace(notes)
	status.Available = true
	return status, asset, nil
}

func parseVersion(value string) ([3]uint64, error) {
	var result [3]uint64
	value = strings.TrimPrefix(value, "v")
	parts := strings.Split(value, ".")
	if len(parts) != len(result) {
		return result, fmt.Errorf("需要使用 vX.Y.Z 格式")
	}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return result, fmt.Errorf("需要使用 vX.Y.Z 格式")
		}
		for _, char := range part {
			if char < '0' || char > '9' {
				return result, fmt.Errorf("需要使用 vX.Y.Z 格式")
			}
		}
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return result, err
		}
		result[i] = number
	}
	return result, nil
}

func compareVersion(left, right [3]uint64) int {
	for i := range left {
		if left[i] < right[i] {
			return -1
		}
		if left[i] > right[i] {
			return 1
		}
	}
	return 0
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) >= 5 || u.Scheme != "https" || u.User != nil ||
		(u.Host != "github.com" && u.Host != "release-assets.githubusercontent.com" && u.Host != "objects.githubusercontent.com") {
		return errors.New("更新包重定向地址无效")
	}
	return nil
}

func downloadUpdate(ctx context.Context, asset githubReleaseAsset, dest *os.File, report func(string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YansdSSH-Updater")
	client := &http.Client{Timeout: 5 * time.Minute, CheckRedirect: checkRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("无法下载更新，请检查 GitHub 连接后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != asset.Size {
		return errors.New("更新文件大小与发布信息不一致")
	}
	if err := copyAndVerify(dest, resp.Body, asset, report); err != nil {
		return err
	}
	return dest.Sync()
}

func copyAndVerify(dest io.Writer, src io.Reader, asset githubReleaseAsset, report func(string)) error {
	if asset.Size <= 0 || asset.Size > maxUpdateSize {
		return errors.New("更新文件大小无效")
	}
	hash := sha256.New()
	writer := io.MultiWriter(dest, hash)
	reader := io.LimitReader(src, asset.Size+1)
	var written int64
	for {
		n, err := io.CopyN(writer, reader, 256<<10)
		written += n
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("更新文件写入中断：%w", err)
		}
		report(fmt.Sprintf("正在下载更新… %d%%", written*100/asset.Size))
	}
	report("正在校验更新文件…")
	if written != asset.Size || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != asset.Digest {
		return errors.New("更新文件校验失败，已取消安装")
	}
	return nil
}

// Hold App.mu for both checks, including the handoff after the download.
func (a *App) updateReady() error {
	if err := a.store.unlocked(); err != nil {
		return err
	}
	if a.quitting {
		return errors.New("应用正在退出")
	}
	if a.editorOpen || a.dragging || len(a.jobs) > 0 {
		return errors.New("请先完成文件传输、结束拖拽，并保存和关闭远程编辑器")
	}
	return nil
}

func (a *App) InstallUpdate(version string) error {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return errors.New("仅支持 Windows x64 自动更新")
	}
	a.mu.Lock()
	if a.updating {
		a.mu.Unlock()
		return errors.New("正在安装更新")
	}
	if err := a.updateReady(); err != nil {
		a.mu.Unlock()
		return err
	}
	a.updating = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.updating = false; a.mu.Unlock() }()

	status, asset, err := latestUpdate(a.ctx)
	if err != nil {
		return err
	}
	if !status.Available || version != status.LatestVersion {
		return errors.New("发布版本已变更，请重新检查更新")
	}
	exe, err := os.Executable()
	if err != nil {
		return errors.New("无法定位当前程序")
	}
	file, err := os.CreateTemp(filepath.Dir(exe), ".yansdssh-update-*.tmp")
	if err != nil {
		return errors.New("无法写入程序目录，请将程序移到有写入权限的文件夹")
	}
	staged := file.Name()
	defer os.Remove(staged)
	report := func(message string) { a.emit("update-progress", message) }
	report("正在下载更新…")
	err = downloadUpdate(a.ctx, asset, file, report)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return fmt.Errorf("无法保存更新文件：%w", closeErr)
	}
	report("校验通过，正在重启烟神殿SSH…")
	a.mu.Lock()
	err = a.updateReady()
	if err == nil {
		err = replaceAndRestart(exe, staged)
	}
	if err == nil {
		a.quitting = true
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	wails.Quit(a.ctx)
	return nil
}
