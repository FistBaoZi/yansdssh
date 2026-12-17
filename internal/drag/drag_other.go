//go:build !windows

package drag

import (
	"context"
	"errors"
)

func Start(context.Context, string, func(string) error) (bool, error) {
	return false, errors.New("拖拽到资源管理器仅支持 Windows，请使用下载按钮")
}

func Cleanup() {}
