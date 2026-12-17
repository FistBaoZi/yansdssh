package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestLinkedBuild(t *testing.T) {
	if expected := os.Getenv("APP_BUILD"); expected != "" && appBuild != expected {
		t.Errorf("linked build %q, expected %q", appBuild, expected)
	}
	if _, _, err := updateStatus(testRelease(), appBuild); err != nil {
		t.Fatal(err)
	}
}

func testRelease() githubRelease {
	hash := strings.Repeat("ab", 32)
	return githubRelease{
		TagName: "latest",
		Body:    "新增功能\n\n## Windows x64 下载\n下载说明\n\n<!-- yansdssh updater\nbuild=10\nsha256[yansdssh-windows-x64.exe]=" + hash + "\n-->",
		Assets: []githubReleaseAsset{{
			Name: updateAsset, Size: 100, DownloadURL: "https://github.com/FistBaoZi/yansdssh/releases/download/latest/yansdssh-windows-x64.exe",
			Digest: "sha256:" + hash,
		}},
	}
}

func TestUpdateStatus(t *testing.T) {
	release := testRelease()
	info, _ := json.Marshal(release)
	status, asset, err := readRelease(&http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(info)))}, "9")
	if err != nil || !status.Available || status.Build != "10" || status.Notes != "新增功能" || asset != release.Assets[0] {
		t.Fatalf("status=%+v asset=%+v err=%v", status, asset, err)
	}
	release.Body = strings.ReplaceAll(release.Body, "\n", "\r\n") + "\r\n"
	release.Assets[0].Digest = ""
	status, asset, err = updateStatus(release, "0")
	if err != nil || !status.Available || asset.Digest != "sha256:"+strings.Repeat("ab", 32) {
		t.Fatalf("local build: %+v %+v %v", status, asset, err)
	}
	release.Assets = nil
	for _, current := range []string{"10", "11", "100"} {
		status, asset, err := updateStatus(release, current)
		if err != nil || status.Available || status.Build != "10" || asset.Name != "" {
			t.Errorf("current=%s status=%+v, err=%v", current, status, err)
		}
	}
	release.Body = "旧发布说明\nbuild=123"
	if status, _, err := updateStatus(release, "0"); err != nil || status != (UpdateStatus{}) {
		t.Errorf("legacy release: %+v %v", status, err)
	}
	status, _, err = readRelease(&http.Response{StatusCode: 404}, appBuild)
	if err != nil || status != (UpdateStatus{}) {
		t.Errorf("no release: %+v %v", status, err)
	}
	for _, code := range []int{403, 429, 500} {
		if _, _, err := readRelease(&http.Response{StatusCode: code}, appBuild); err == nil {
			t.Errorf("accepted HTTP %d", code)
		}
	}
}

func TestUpdateRequiresValidWindowsRelease(t *testing.T) {
	if _, _, err := updateStatus(testRelease(), "bad"); err == nil {
		t.Error("accepted invalid local build")
	}
	for _, build := range []string{"", "0", "010", "-1", "1.2.3", "18446744073709551616", "11\nbuild=12"} {
		r := testRelease()
		r.Body = strings.Replace(r.Body, "build=10", "build="+build, 1)
		if status, _, err := updateStatus(r, "0"); err == nil || status.Available {
			t.Errorf("accepted build %q", build)
		}
	}
	for name, mutate := range map[string]func(*githubRelease){
		"draft":           func(r *githubRelease) { r.Draft = true },
		"prerelease":      func(r *githubRelease) { r.Prerelease = true },
		"invalid tag":     func(r *githubRelease) { r.TagName = "v1.10.0" },
		"missing exe":     func(r *githubRelease) { r.Assets[0].Name = "other.zip" },
		"duplicate":       func(r *githubRelease) { r.Assets = append(r.Assets, r.Assets[0]) },
		"invalid size":    func(r *githubRelease) { r.Assets[0].Size = maxUpdateSize + 1 },
		"untrusted URL":   func(r *githubRelease) { r.Assets[0].DownloadURL = "https://example.org/" + updateAsset },
		"wrong tag":       func(r *githubRelease) { r.Assets[0].DownloadURL = strings.Replace(updateURL, "/latest/", "/other/", 1) },
		"no hash":         func(r *githubRelease) { r.Body = updateMarker + "\nbuild=10\n-->" },
		"wrong hash name": func(r *githubRelease) { r.Body = strings.Replace(r.Body, updateAsset, "other.exe", 1) },
		"invalid hash":    func(r *githubRelease) { r.Body = strings.Replace(r.Body, "]=ab", "]=xx", 1) },
		"extra block":     func(r *githubRelease) { r.Body += "\n" + r.Body },
		"conflict":        func(r *githubRelease) { r.Assets[0].Digest = "sha256:" + strings.Repeat("01", 32) },
	} {
		r := testRelease()
		mutate(&r)
		if status, _, err := updateStatus(r, "9"); err == nil || status.Available {
			t.Errorf("accepted %s", name)
		}
	}
}

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUpdateRechecksBuildBeforeDownload(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("Windows x64 only")
	}
	a := unlockedTestApp(t, t.TempDir())
	a.ctx = context.Background()
	oldTransport, oldBuild := http.DefaultTransport, appBuild
	t.Cleanup(func() { http.DefaultTransport, appBuild = oldTransport, oldBuild })
	appBuild = "9"
	release := testRelease()
	calls := 0
	http.DefaultTransport = updateTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://api.github.com/repos/FistBaoZi/yansdssh/releases/tags/latest" {
			t.Fatalf("unexpected request %s", req.URL)
		}
		body, _ := json.Marshal(release)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
	status, err := a.CheckForUpdates()
	if err != nil || !status.Available || status.Build != "10" {
		t.Fatalf("check: %+v %v", status, err)
	}
	release.Body = strings.Replace(release.Body, "build=10", "build=11", 1)
	if err := a.InstallUpdate(status.Build); err == nil || !strings.Contains(err.Error(), "重新检查") || calls != 2 || a.updating {
		t.Fatalf("install: err=%v calls=%d updating=%t", err, calls, a.updating)
	}
}

func TestUpdateDownload(t *testing.T) {
	payload := strings.Repeat("x", 1<<19)
	asset := githubReleaseAsset{Size: int64(len(payload)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(payload)))}
	for _, body := range []string{payload, payload[1:], payload + "x", "a" + payload[1:]} {
		var messages []string
		err := copyAndVerify(io.Discard, strings.NewReader(body), asset, func(s string) { messages = append(messages, s) })
		if (err == nil) != (body == payload) || len(messages) == 0 {
			t.Errorf("size=%d err=%v", len(body), err)
		}
	}
	for _, target := range []string{"https://release-assets.githubusercontent.com/path", "http://github.com/path", "https://other.example/path", "https://github.com@other.example/path"} {
		req, _ := http.NewRequest("GET", target, nil)
		if (checkRedirect(req, nil) == nil) != (target == "https://release-assets.githubusercontent.com/path") {
			t.Errorf("unexpected redirect decision: %s", target)
		}
	}
}

func TestUpdateGuards(t *testing.T) {
	a := newApp(t.TempDir())
	if _, err := a.CheckForUpdates(); !errors.Is(err, errLocked) {
		t.Fatal(err)
	}
	a = unlockedTestApp(t, t.TempDir())
	if err := a.updateReady(); err != nil {
		t.Fatal(err)
	}
	a.editorOpen = true
	if a.updateReady() == nil {
		t.Fatal("editor was open")
	}
	a.editorOpen = false
	a.dragging = true
	if a.updateReady() == nil {
		t.Fatal("drag active")
	}
	a.dragging = false
	a.jobs["upload"] = func() {}
	if a.updateReady() == nil {
		t.Fatal("transfer active")
	}
	delete(a.jobs, "upload")
	a.updating = true
	if !a.beforeClose(context.Background()) || a.Logout() == nil || a.InstallUpdate("10") == nil {
		t.Fatal("concurrent update allowed")
	}
}
