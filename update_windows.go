//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

// Windows permits renaming a running image, but not overwriting it.
// Keep a backup on the same volume until the replacement can be started.
func replaceAndRestart(exe, staged string) error {
	token := uuid.NewString()
	backup := exe + ".previous-" + token
	if err := os.Rename(exe, backup); err != nil {
		return fmt.Errorf("无法备份当前程序，请检查程序目录写入权限：%w", err)
	}
	err := os.Rename(staged, exe)
	if err == nil {
		cmd := exec.Command(exe, "--after-update", token)
		cmd.Dir = filepath.Dir(exe)
		err = cmd.Start()
		if err == nil {
			_ = cmd.Process.Release()
			return nil
		}
	}
	if restoreErr := os.Rename(backup, exe); restoreErr != nil {
		return fmt.Errorf("更新失败，请退出后从 %s 恢复旧程序：%w", backup, restoreErr)
	}
	return fmt.Errorf("无法启动新版，已恢复原程序：%w", err)
}

// Do this before Wails acquires the single-instance lock. If the parent
// already exited there is no handle to wait for. Never accept a path here.
func finishUpdate() {
	if len(os.Args) != 3 || os.Args[1] != "--after-update" {
		return
	}
	id, err := uuid.Parse(os.Args[2])
	if err != nil || id.String() != os.Args[2] {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(os.Getppid()))
	if err == nil {
		result, waitErr := windows.WaitForSingleObject(parent, 30000)
		windows.CloseHandle(parent)
		if waitErr != nil || result != windows.WAIT_OBJECT_0 {
			return
		}
	}
	backup := exe + ".previous-" + id.String()
	for range 10 {
		if err := os.Remove(backup); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
