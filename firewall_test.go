package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/FistBaoZi/yansdssh/internal/remote"
)

func TestSuspectSelectionAndPersistence(t *testing.T) {
	current := []remote.BruteForceSource{{Source: "192.0.2.1"}, {Source: "2001:db8::8"}, {Source: "192.0.2.55"}}
	selected, skipped, err := suspectSources([]string{"192.0.2.1", "::ffff:192.0.2.1", "192.0.2.9", "2001:DB8::8"}, current)
	if err != nil || skipped != 1 || !slices.Equal(selected, []string{"192.0.2.1", "2001:db8::8"}) {
		t.Fatalf("batch did not respect reviewed list and fresh logs: %v %d %v", selected, skipped, err)
	}
	for _, invalid := range [][]string{{"192.0.2.9"}, {"192.0.2.1", "192.0.2.2/24"}} {
		if _, _, err := suspectSources(invalid, current); err == nil {
			t.Fatal("unexpected batch", invalid)
		}
	}
	dir := t.TempDir()
	s := unlockedTestApp(t, dir).store
	if err := s.rememberBlockedIPs([]string{"192.0.2.1", "192.0.2.5"}, "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.rememberBlockedIPs(selected, "second"); err != nil {
		t.Fatal(err)
	}
	if err := s.rememberBlockedIPs([]string{"192.0.2.11", "bad"}, "other"); err == nil {
		t.Fatal("bad input should not commit partial results")
	}
	got, err := unlockedTestApp(t, dir).store.blockedIPs()
	if err != nil || len(got) != 3 || got[0].Source != "192.0.2.1" || got[0].Origin != "second" || got[1].Source != "2001:db8::8" || got[2].Origin != "first" {
		t.Fatal(got, err)
	}
}

func TestInvalidAccountBatch(t *testing.T) {
	attempts := []remote.LoginAttempt{
		{Source: "192.0.2.8", Result: "invalid", User: "test"},
		{Source: "192.0.2.8", Result: "invalid", User: "ftp"},
		{Source: "192.0.2.9", Result: "failed"},
		{Source: "2001:db8::1", Result: "invalid"},
		{Source: "192.0.2.10", Result: "invalid"},
	}
	selection := []string{"192.0.2.8", "::ffff:192.0.2.8", "192.0.2.9", "2001:DB8::1", "192.0.2.11"}
	want := []string{"192.0.2.8", "2001:db8::1"}
	got, skipped, err := invalidSources(selection, nil, attempts)
	if err != nil || skipped != 2 || !slices.Equal(got, want) {
		t.Fatal(got, skipped, err)
	}
	if _, _, err := invalidSources([]string{"192.0.2.9"}, nil, attempts); err == nil {
		t.Fatal("ordinary failures must not qualify")
	}
	attempts = append(attempts, remote.LoginAttempt{Source: "192.0.2.8", User: "dev", Result: "accepted"})
	if got, _, err := invalidSources(selection, []string{"192.0.2.9"}, attempts); err == nil || len(got) > 0 {
		t.Fatal("new success needs review")
	}
	if got, _, err := invalidSources(selection, []string{"192.0.2.8"}, attempts); err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
}

func TestSyncSources(t *testing.T) {
	local := []BlockedIP{{Source: "192.0.2.1"}, {Source: "2001:db8::2"}}
	for _, sources := range [][]string{nil, {"192.0.2.10"}, {"192.0.2.1", "192.0.2.1"}, {"192.0.2.1", "no"}} {
		if _, err := syncSources(sources, local); err == nil {
			t.Fatal("invalid selection", sources)
		}
	}
	if got, err := syncSources([]string{"192.0.2.1"}, local); err != nil || !slices.Equal(got, []string{"192.0.2.1"}) {
		t.Fatal(got, err)
	}
}

func TestFirewallOfflineAndUnavailable(t *testing.T) {
	c := setupController(t)
	if _, err := c.BlockSuspects(sessionID, []string{"192.0.2.8"}); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	if _, err := c.SetIPBlocked(sessionID, "192.0.2.8", true); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	c.connect(t)
	defer c.Disconnect(sessionID)
	if err := c.store.rememberBlockedIP("192.0.2.8", "test.invalid"); err != nil {
		t.Fatal(err)
	}
	data, err := c.FirewallStatus(sessionID)
	if err != nil || data.Active || data.Notice == "" || len(data.Local) != 1 {
		t.Fatal(data, err)
	}
	raw, err := json.Marshal(data)
	if err != nil || !strings.Contains(string(raw), `"rules":[]`) || !strings.Contains(string(raw), `"active":false`) {
		t.Fatal(string(raw), err)
	}
	if _, err := c.SetIPBlocked(sessionID, "192.0.2.9", true); err == nil {
		t.Fatal("unconfirmed block accepted")
	}
	if _, err := c.BlockSuspects(sessionID, []string{"192.0.2.9"}); err == nil {
		t.Fatal("unverified log accepted")
	}
	if local, err := c.store.blockedIPs(); err != nil || len(local) != 1 {
		t.Fatal(local, err)
	}
	if _, err := c.List(sessionID, "/"); err != nil {
		t.Fatal(err)
	}
}
