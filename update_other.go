//go:build !windows

package main

import "errors"

func finishUpdate() {}

func replaceAndRestart(string, string) error {
	return errors.New("自动更新目前仅支持 Windows x64")
}
