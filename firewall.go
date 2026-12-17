package main

import (
	"errors"
	"slices"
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

func (a *App) SetIPBlocked(id, source string, blocked bool) (FirewallReport, error) {
	ip, err := remote.BlockIPSource(strings.TrimSpace(source))
	if err != nil {
		return FirewallReport{}, err
	}
	return a.applyBlocks(id, []string{ip}, blocked, false)
}

func (a *App) SyncBlockedIPs(id string, sources []string) (FirewallReport, error) {
	return a.applyBlocks(id, sources, true, true)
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

func (a *App) applyBlocks(id string, sources []string, block, syncLocal bool) (FirewallReport, error) {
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
	if syncLocal {
		sources, err = syncSources(sources, local)
		if err != nil {
			return FirewallReport{}, err
		}
	}
	state, message, err := s.client.ChangeFirewall(s.ctx, sources, block)
	if err != nil {
		return FirewallReport{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions[id] != s || s.ctx.Err() != nil || a.loginEpoch != s.loginEpoch {
		return FirewallReport{}, errOffline
	}
	if !syncLocal && block && slices.ContainsFunc(state.Rules, func(r remote.FirewallRule) bool { return r.Source == sources[0] && r.Managed && !r.Shadowed }) {
		if saveErr := a.store.rememberBlockedIP(sources[0], s.label); saveErr != nil {
			message += "服务器已封禁，但写入本机封禁库失败。" + saveErr.Error()
		}
	}
	local, err = a.store.blockedIPs()
	if err != nil {
		return FirewallReport{}, err
	}
	return FirewallReport{FirewallState: state, Local: local, Session: s.label, Message: message}, nil
}
