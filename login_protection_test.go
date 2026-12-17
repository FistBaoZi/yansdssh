package main

import (
	"errors"
	"github.com/FistBaoZi/yansdssh/internal/remote"
	"path/filepath"
	"slices"
	"testing"
)

func TestAutoBlockExclusions(t *testing.T) {
	h := remote.LoginHistory{Source: "systemd journal"}
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "::ffff:192.0.2.5", "::1", "2001:db8::8"} {
		h.Suspects = append(h.Suspects, remote.BruteForceSource{Source: ip, AutoEligible: true})
	}
	h.Suspects = append(h.Suspects, remote.BruteForceSource{Source: "192.0.2.6", AutoEligible: true, Successes: 1}, remote.BruteForceSource{Source: "192.0.2.7"})
	fw := remote.FirewallState{Active: true, ClientIP: "192.0.2.1", ServerIP: "192.0.2.2", ProtectedIPs: []string{"192.0.2.3"}, Rules: []remote.FirewallRule{{Source: "192.0.2.4"}}}
	if got := autoBlockTargets(h, fw); !slices.Equal(got, []string{"192.0.2.5", "2001:db8::8"}) {
		t.Fatal(got)
	}
	fw.Active = false
	if len(autoBlockTargets(h, fw)) > 0 {
		t.Fatal("inactive UFW")
	}
	fw.Active = true
	fw.ClientIP = ""
	if len(autoBlockTargets(h, fw)) > 0 {
		t.Fatal("unknown client")
	}
}

func TestAutoBlockPreference(t *testing.T) {
	c := setupController(t)
	if err := c.SetAutoBlock(sessionID, false); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	c.connect(t)
	defer c.Disconnect(sessionID)
	s, err := c.active(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if enabled, err := c.store.autoBlockEnabled(s.fingerprint); err != nil || !enabled {
		t.Fatal("not enabled by default", err)
	}
	if err := c.SetAutoBlock(sessionID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateGroup("unrelated"); err != nil {
		t.Fatal(err)
	}
	if enabled, err := c.store.autoBlockEnabled(s.fingerprint); err != nil || enabled {
		t.Fatal("opt-out lost", err)
	}
	reopened := unlockedTestApp(t, filepath.Dir(c.store.file))
	if enabled, err := reopened.store.autoBlockEnabled(s.fingerprint); err != nil || enabled {
		t.Fatal("preference not persisted after reopening", err)
	}
	if enabled, err := c.store.autoBlockEnabled("another-host"); err != nil || !enabled {
		t.Fatal("affected another host", err)
	}
	if err := c.SetAutoBlock(sessionID, true); err != nil {
		t.Fatal(err)
	}
	if enabled, err := c.store.autoBlockEnabled(s.fingerprint); err != nil || !enabled {
		t.Fatal("could not turn back on", err)
	}
}
