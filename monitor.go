package main

import "github.com/FistBaoZi/yansdssh/internal/remote"

// ServerMetrics samples only an already authenticated, live terminal's SSH connection.
func (a *App) ServerMetrics(id string) (remote.Metrics, error) {
	s, err := a.active(id)
	if err != nil {
		return remote.Metrics{}, err
	}
	sample, err := s.client.Monitor(s.ctx)
	if err != nil {
		return remote.Metrics{}, err
	}
	if s.ctx.Err() != nil {
		return remote.Metrics{}, errOffline
	}
	sample.Session = s.label
	return sample, nil
}

// History is read on demand and only over the selected terminal connection.
func (a *App) BootHistory(id string) (remote.BootHistory, error) {
	s, err := a.active(id)
	if err != nil {
		return remote.BootHistory{}, err
	}
	history, err := s.client.BootHistory(s.ctx)
	if err != nil {
		return remote.BootHistory{}, err
	}
	if s.ctx.Err() != nil {
		return remote.BootHistory{}, errOffline
	}
	history.Session = s.label
	return history, nil
}

func (a *App) LoginHistory(id string) (remote.LoginHistory, error) {
	s, err := a.active(id)
	if err != nil {
		return remote.LoginHistory{}, err
	}
	history, err := s.client.LoginHistory(s.ctx)
	if err != nil {
		return remote.LoginHistory{}, err
	}
	if s.ctx.Err() != nil {
		return remote.LoginHistory{}, errOffline
	}
	history.Session = s.label
	return history, nil
}
