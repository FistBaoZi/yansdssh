package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Run two copies of this test executable in an isolated directory to exercise
// Windows file locking, the single-instance handoff and backup cleanup.
func TestMain(m *testing.M) {
	if os.Getenv("YANSDSSH_TEST_RESTART") == "1" && len(os.Args) == 3 && os.Args[1] == "--after-update" {
		finishUpdate()
		if os.WriteFile("ready", []byte("ok"), 0600) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestUpdateRunningWindowsExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("YANSDSSH_TEST_RESTART") == "1" {
		if err := replaceAndRestart(exe, filepath.Join(filepath.Dir(exe), "new.tmp")); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "烟神殿 SSH.exe")
	for _, path := range []string{target, filepath.Join(dir, "new.tmp")} {
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(target, "-test.run=^TestUpdateRunningWindowsExecutable$")
	cmd.Env = append(os.Environ(), "YANSDSSH_TEST_RESTART=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, _ := os.ReadFile(filepath.Join(dir, "ready")); string(b) == "ok" {
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 2 {
				t.Fatalf("leftover files: %v %v", files, err)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("replacement did not restart")
}

func TestUpdateRestoresOldExecutableOnStartError(t *testing.T) {
	dir := t.TempDir()
	exe, newFile := filepath.Join(dir, "test.exe"), filepath.Join(dir, "update.tmp")
	original := []byte("original")
	if err := os.WriteFile(exe, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte("invalid executable"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceAndRestart(exe, newFile); err == nil {
		t.Fatal("unexpected start")
	}
	if b, err := os.ReadFile(exe); err != nil || !bytes.Equal(b, original) {
		t.Fatal("rollback failed")
	}
}
