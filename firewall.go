package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/FistBaoZi/yansdssh/internal/remote"
)

type FirewallReport struct {
	remote.FirewallState
	Local   []BlockedIP `json:"local"`
	Session string      `json:"session"`
	Message string      `json:"message"`
}

func (a *App) FirewallStatus(id string) (FirewallReport, error) {
	s, err := a.active(id)
	if err != nil {
		return FirewallReport{}, err
	}
	return a.readFirewall(s)
}

func (a *App) readFirewall(s *session) (FirewallReport, error) {
	local, err := a.store.blockedIPs()
	if err != nil {
		return FirewallReport{}, err
	}
	state, err := s.client.FirewallStatus(s.ctx)
	if s.ctx.Err() != nil {
		return FirewallReport{}, errOffline
	}
	if err != nil {
		state = remote.FirewallState{Notice: err.Error(), Lines: []string{}, ProtectedIPs: []string{}, Rules: []remote.FirewallRule{}}
	}
	return FirewallReport{FirewallState: state, Local: local, Session: s.label}, nil
}

type blockOperation int

const (
	blockSingle blockOperation = iota
	unblockSingle
	syncLocal
	blockSuspects
	blockInvalid
)

func (a *App) SetIPBlocked(id, source string, blocked bool) (FirewallReport, error) {
	ip, err := remote.BlockIPSource(strings.TrimSpace(source))
	if err != nil {
		return FirewallReport{}, err
	}
	op := blockSingle
	if !blocked {
		op = unblockSingle
	}
	return a.applyBlocks(id, []string{ip}, op, nil)
}

func (a *App) SyncBlockedIPs(id string, sources []string) (FirewallReport, error) {
	return a.applyBlocks(id, sources, syncLocal, nil)
}

func (a *App) BlockSuspects(id string, sources []string) (FirewallReport, error) {
	if len(sources) == 0 || len(sources) > 200 {
		return FirewallReport{}, errors.New("请刷新疑似暴力破解列表后重试")
	}
	return a.applyBlocks(id, sources, blockSuspects, nil)
}

// A previously unknown success may appear while the login page is open.
// Require a new review before blocking a shared source in that case.
func (a *App) BlockInvalidIPs(id string, sources, confirmed []string) (FirewallReport, error) {
	if len(sources) == 0 || len(sources) > 200 || len(confirmed) > len(sources) {
		return FirewallReport{}, errors.New("请刷新无效账号记录后重试")
	}
	return a.applyBlocks(id, sources, blockInvalid, confirmed)
}

func invalidSources(sources, confirmed []string, attempts []remote.LoginAttempt) ([]string, int, error) {
	allowed := make(map[string]bool)
	success := make(map[string]bool)
	for _, row := range attempts {
		switch row.Result {
		case "invalid":
			allowed[row.Source] = true
		case "accepted":
			success[row.Source] = true
		}
	}
	for _, ip := range confirmed {
		delete(success, ip)
	}
	selected, skipped, err := reviewedSources(sources, allowed)
	for _, ip := range selected {
		if success[ip] {
			return nil, 0, fmt.Errorf("%s 新增了成功登录记录，请刷新后确认是否拉黑", ip)
		}
	}
	return selected, skipped, err
}

// Intersect the displayed selection with a fresh reading from this session.
// New log rows must never add targets to an operation already in progress.
func suspectSources(sources []string, current []remote.BruteForceSource) ([]string, int, error) {
	allowed := make(map[string]bool, len(current))
	for _, row := range current {
		allowed[row.Source] = true
	}
	return reviewedSources(sources, allowed)
}

func reviewedSources(sources []string, allowed map[string]bool) ([]string, int, error) {
	seen := make(map[string]bool, len(sources))
	var selected []string
	for _, source := range sources {
		ip, err := remote.BlockIPSource(source)
		if err != nil {
			return nil, 0, err
		}
		if !seen[ip] && allowed[ip] {
			selected = append(selected, ip)
		}
		seen[ip] = true
	}
	if len(selected) == 0 {
		return nil, 0, errors.New("所选 IP 已不符合当前列表条件，请刷新后重试")
	}
	return selected, len(seen) - len(selected), nil
}

// Restrict a sync to the entries that the user reviewed and that are still
// in the vault. Adding an IP in another window cannot expand this operation.
func syncSources(sources []string, local []BlockedIP) ([]string, error) {
	if len(sources) == 0 || len(sources) > maxBlockedIPs {
		return nil, errors.New("请选择需要同步的本机封禁记录")
	}
	known := make(map[string]bool, len(local))
	for _, item := range local {
		known[item.Source] = true
	}
	out := make([]string, 0, len(sources))
	for _, ip := range sources {
		if !known[ip] {
			return nil, errors.New("本机封禁库已变化，请刷新后重新同步")
		}
		out = append(out, ip)
		delete(known, ip)
	}
	return out, nil
}

func (a *App) applyBlocks(id string, sources []string, op blockOperation, confirmed []string) (FirewallReport, error) {
	if !a.firewallMu.TryLock() {
		return FirewallReport{}, errors.New("另一项 UFW 操作正在进行，请稍后重试")
	}
	defer a.firewallMu.Unlock()
	s, err := a.active(id)
	if err != nil {
		return FirewallReport{}, err
	}
	local, err := a.store.blockedIPs()
	if err != nil {
		return FirewallReport{}, err
	}
	skipped := 0
	switch op {
	case syncLocal:
		sources, err = syncSources(sources, local)
	case blockSuspects, blockInvalid:
		var history remote.LoginHistory
		history, err = s.client.LoginHistory(s.ctx)
		if err != nil {
			return FirewallReport{}, err
		}
		if op == blockInvalid {
			sources, skipped, err = invalidSources(sources, confirmed, history.Attempts)
		} else {
			sources, skipped, err = suspectSources(sources, history.Suspects)
		}
	}
	if err != nil {
		return FirewallReport{}, err
	}
	state, message, err := s.client.ChangeFirewall(s.ctx, sources, op != unblockSingle)
	if err != nil {
		return FirewallReport{}, err
	}
	if skipped > 0 {
		message += fmt.Sprintf("另有 %d 个 IP 已不符合列表条件，已跳过。", skipped)
	}
	return a.finishFirewall(id, s, state, message, op != syncLocal)
}

func (a *App) finishFirewall(id string, s *session, state remote.FirewallState, message string, remember bool) (FirewallReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions[id] != s || s.ctx.Err() != nil || a.loginEpoch != s.loginEpoch {
		return FirewallReport{}, errOffline
	}
	if remember && len(state.NewlyBlocked) > 0 {
		if saveErr := a.store.rememberBlockedIPs(state.NewlyBlocked, s.label); saveErr != nil {
			message += "服务器已封禁，但写入本机封禁库失败。" + saveErr.Error()
		}
	}
	local, err := a.store.blockedIPs()
	if err != nil {
		return FirewallReport{}, err
	}
	return FirewallReport{FirewallState: state, Local: local, Session: s.label, Message: message}, nil
}
