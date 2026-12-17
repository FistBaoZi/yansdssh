package main

import "errors"

type interruptedJob struct {
	transfer    Transfer
	fingerprint string
}

func (a *App) rememberInterrupted(s *session, t Transfer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s.fingerprint == "" || a.quitting || s.loginEpoch != a.loginEpoch {
		return
	}
	a.retryJobs[t.ID] = interruptedJob{t, s.fingerprint}
}

// Only accept an opaque job ID. Reuse the previously chosen paths on the
// same verified host, never any paths supplied by the retrying WebView.
func (a *App) RetryTransfer(id string) error {
	a.mu.Lock()
	if err := a.store.unlocked(); err != nil {
		a.mu.Unlock()
		return err
	}
	item, ok := a.retryJobs[id]
	if !ok {
		a.mu.Unlock()
		return errors.New("此记录已失效，请重新选择要传输的文件")
	}
	t := item.transfer
	var chosen *session
	for sid, s := range a.sessions {
		if s.client == nil || s.ctx.Err() != nil || s.label != t.Host || s.fingerprint != item.fingerprint {
			continue
		}
		chosen = s
		if sid == item.transfer.Session {
			t.Session = sid
			break
		}
		t.Session = sid
	}
	if chosen == nil || a.quitting {
		a.mu.Unlock()
		return errors.New("请先重新连接到 " + t.Host + " 再继续传输")
	}
	delete(a.retryJobs, id)
	a.mu.Unlock()
	next := Transfer{Session: t.Session, Local: t.Local, Remote: t.Remote, Upload: t.Upload, Folder: t.Folder}
	ctx, finish := a.beginJob(chosen, &next)
	if finish == nil {
		a.rememberInterrupted(chosen, item.transfer)
		return errOffline
	}
	go func() { finish(a.transfer(ctx, chosen, &next)) }()
	return nil
}

func (a *App) ClearRetryJobs(ids []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, id := range ids {
		delete(a.retryJobs, id)
	}
}
