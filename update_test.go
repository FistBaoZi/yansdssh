package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	for _, test := range []struct {
		input string
		valid bool
	}{
		{appVersion, true}, {"v1.5.1", true}, {"v0.0.0", true}, {"1.5", false}, {"1.5.0.1", false},
		{"1.05.0", false}, {"1.5.0-beta.1", false}, {"", false}, {"-1.0.0", false},
	} {
		_, err := parseVersion(test.input)
		if (err == nil) != test.valid {
			t.Errorf("parseVersion(%q): %v", test.input, err)
		}
	}
}

func testRelease() githubRelease {
	hash := strings.Repeat("ab", 32)
	return githubRelease{
		TagName: "v1.10.0",
		Body:    "新增功能\r\n\r\n## Windows x64 下载\n下载说明\n\n" + checksumMarker + hash + " -->\n",
		Assets: []githubReleaseAsset{{
			Name: updateAsset, Size: 100, DownloadURL: releaseBase + "download/v1.10.0/" + updateAsset,
			Digest: "sha256:" + hash,
		}},
	}
}

func TestUpdateStatus(t *testing.T) {
	release := testRelease()
	info, _ := json.Marshal(release)
	status, asset, err := readRelease(&http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(info)))}, "1.9.1")
	if err != nil || !status.Available || status.CurrentVersion != "1.9.1" || status.LatestVersion != "1.10.0" || status.Notes != "新增功能" || asset != release.Assets[0] {
		t.Fatalf("status=%+v asset=%+v err=%v", status, asset, err)
	}
	for _, current := range []string{"1.10.0", "2.0.0"} {
		status, _, err := updateStatus(release, current)
		if err != nil || status.Available {
			t.Errorf("current=%s status=%+v, err=%v", current, status, err)
		}
	}
	status, _, err = readRelease(&http.Response{StatusCode: 404}, appVersion)
	if err != nil || status.Available || status.CurrentVersion != appVersion || status.LatestVersion != "" {
		t.Errorf("no release: %+v %v", status, err)
	}
	for _, code := range []int{403, 429, 500} {
		if _, _, err := readRelease(&http.Response{StatusCode: code}, appVersion); err == nil {
			t.Errorf("accepted HTTP %d", code)
		}
	}
}

func TestUpdateRequiresValidWindowsRelease(t *testing.T) {
	for name, mutate := range map[string]func(*githubRelease){
		"draft":         func(r *githubRelease) { r.Draft = true },
		"prerelease":    func(r *githubRelease) { r.Prerelease = true },
		"invalid tag":   func(r *githubRelease) { r.TagName = "v1.10.0-rc1" },
		"missing exe":   func(r *githubRelease) { r.Assets[0].Name = "other.zip" },
		"duplicate":     func(r *githubRelease) { r.Assets = append(r.Assets, r.Assets[0]) },
		"invalid size":  func(r *githubRelease) { r.Assets[0].Size = maxUpdateSize + 1 },
		"untrusted URL": func(r *githubRelease) { r.Assets[0].DownloadURL = "https://example.org/" + updateAsset },
		"wrong tag":     func(r *githubRelease) { r.Assets[0].DownloadURL = releaseBase + "download/v1.9.0/" + updateAsset },
		"no hash":       func(r *githubRelease) { r.Body = "" },
		"invalid hash":  func(r *githubRelease) { r.Body = checksumMarker + "bad -->" },
		"conflict":      func(r *githubRelease) { r.Assets[0].Digest = "sha256:" + strings.Repeat("01", 32) },
	} {
		r := testRelease()
		mutate(&r)
		if status, _, err := updateStatus(r, "1.6.0"); err == nil || status.Available {
			t.Errorf("accepted %s", name)
		}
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
	if !a.beforeClose(context.Background()) || a.Logout() == nil || a.InstallUpdate("1.10.0") == nil {
		t.Fatal("concurrent update allowed")
	}
}
