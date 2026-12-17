package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/FistBaoZi/yansdssh/internal/files"
)

const fileSearchTimeout = 20 * time.Second

type fileSearch struct {
	id     string
	cancel context.CancelFunc
}

func (a *App) CancelFileSearch(id, requestID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[id]; s != nil && s.search != nil && s.search.id == requestID {
		s.search.cancel()
	}
}

func (a *App) SearchFiles(id, requestID, dir, query string) (files.SearchResult, error) {
	var empty files.SearchResult
	if strings.TrimSpace(requestID) == "" || len(requestID) > 128 {
		return empty, errors.New("搜索请求无效，请重新搜索")
	}
	a.mu.Lock()
	s := a.sessions[id]
	if s == nil || s.client == nil || s.ctx.Err() != nil {
		a.mu.Unlock()
		return empty, errOffline
	}
	if s.search != nil {
		a.mu.Unlock()
		return empty, errors.New("当前标签页已有搜索任务，请稍后再试")
	}
	ctx, cancel := context.WithTimeout(s.ctx, fileSearchTimeout)
	defer cancel()
	s.search = &fileSearch{id: requestID, cancel: cancel}
	a.mu.Unlock()

	// Lstat and closing an SFTP directory can outlive cancellation. Never close
	// the shared transport to interrupt them. Keep this session's only slot
	// reserved until its worker exits, including on timeout.
	latest := files.SearchResult{Entries: []files.SearchEntry{}}
	done := make(chan error, 1)
	go func() {
		c, err := s.client.SFTP()
		if err == nil {
			err = files.Search(ctx, c, dir, query, func(snapshot files.SearchResult) {
				a.mu.Lock()
				latest = snapshot
				a.mu.Unlock()
			})
		}
		a.mu.Lock()
		s.search = nil
		a.mu.Unlock()
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	a.mu.Lock()
	result := latest
	a.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
		return empty, errOffline
	case errors.Is(ctx.Err(), context.Canceled):
		return empty, errors.New("搜索已取消")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		result.Limited = true
		return result, nil
	case err != nil:
		return empty, err
	default:
		return result, nil
	}
}
