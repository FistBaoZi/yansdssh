package main

import (
	"errors"
	"strings"

	"github.com/FistBaoZi/yansdssh/internal/remote"
)

type LoginProtection struct {
	History  remote.LoginHistory `json:"history"`
	Firewall FirewallReport      `json:"firewall"`
	Enabled  bool                `json:"enabled"`
}

// A host key survives reconnects, changes in the account name and SSH aliases.
// Only explicit opt-outs need to be stored in the local encrypted vault.
func (s *store) autoBlockEnabled(host string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return false, errLocked
	}
	return host != "" && !s.data.AutoBlockOff[host], nil
}

func (a *App) SetAutoBlock(id string, enabled bool) error {
	if !a.firewallMu.TryLock() {
		return errors.New("UFW 正在处理请求，请稍后重试")
	}
	defer a.firewallMu.Unlock()
	s, err := a.active(id)
	if err != nil {
		return err
	}
	if s.fingerprint == "" {
		return errors.New("无法识别当前服务器，自动封禁已停用")
	}
	return a.store.update(func(d *vaultData) error {
		if s.ctx.Err() != nil {
			return errOffline
		}
		if enabled {
			delete(d.AutoBlockOff, s.fingerprint)
		} else {
			if d.AutoBlockOff == nil {
				d.AutoBlockOff = make(map[string]bool)
			}
			d.AutoBlockOff[s.fingerprint] = true
		}
		return nil
	})
}

func autoBlockTargets(history remote.LoginHistory, fw remote.FirewallState) []string {
	if !fw.Active || fw.ClientIP == "" || fw.ServerIP == "" || history.Source == "" {
		return nil
	}
	skip := map[string]bool{fw.ClientIP: true, fw.ServerIP: true}
	for _, ip := range fw.ProtectedIPs {
		skip[ip] = true
	}
	for _, rule := range fw.Rules {
		skip[rule.Source] = true
	}
	var targets []string
	for _, row := range history.Suspects {
		if !row.AutoEligible || row.Successes != 0 {
			continue
		}
		ip, err := remote.BlockIPSource(row.Source)
		if err == nil && !skip[ip] {
			targets = append(targets, ip)
			skip[ip] = true
		}
	}
	return targets
}

// The UI schedules checks while the login page is visible. Neither the source
// list nor the automatic write decision is accepted from the browser.
func (a *App) CheckLoginProtection(id string) (LoginProtection, error) {
	s, err := a.active(id)
	if err != nil {
		return LoginProtection{}, err
	}
	history, err := s.client.LoginHistory(s.ctx)
	if err != nil {
		return LoginProtection{}, err
	}
	history.Session = s.label
	fw, err := a.readFirewall(s)
	if err != nil {
		return LoginProtection{}, err
	}
	if !a.firewallMu.TryLock() {
		return LoginProtection{}, errors.New("UFW 正在处理请求，请稍后刷新")
	}
	defer a.firewallMu.Unlock()
	enabled, err := a.store.autoBlockEnabled(s.fingerprint)
	if err != nil {
		return LoginProtection{}, err
	}
	result := LoginProtection{History: history, Firewall: fw, Enabled: enabled}
	if !enabled {
		return result, nil
	}
	targets := autoBlockTargets(history, fw.FirewallState)
	if len(targets) == 0 {
		return result, nil
	}
	state, msg, err := s.client.ChangeFirewall(s.ctx, targets, true)
	if s.ctx.Err() != nil {
		return LoginProtection{}, errOffline
	}
	if err != nil {
		result.Firewall.Active = false
		result.Firewall.Notice = "自动封禁未完成。" + err.Error()
		return result, nil
	}
	if len(state.NewlyBlocked) > 0 {
		msg = "自动封禁完成。" + msg + strings.Join(state.NewlyBlocked[:min(3, len(state.NewlyBlocked))], "、")
	}
	result.Firewall, err = a.finishFirewall(id, s, state, msg, true)
	return result, err
}
