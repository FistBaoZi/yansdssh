package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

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
	if local, err := c.store.blockedIPs(); err != nil || len(local) != 1 {
		t.Fatal(local, err)
	}
	if _, err := c.List(sessionID, "/"); err != nil {
		t.Fatal(err)
	}
}
