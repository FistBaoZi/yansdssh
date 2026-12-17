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
