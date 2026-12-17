package remote

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestParseLoginAttempts(t *testing.T) {
	const log = `Dec  6 10:12:01 host sshd[7]: Accepted password for dev from 192.0.2.123 port 5011 ssh2
2026-12-16T21:01:01.123456+08:00 host sshd[12]: Failed publickey for alice from 2001:db8::1 port 5012 ssh2: ED25519 SHA256:omitted
2026-12-16T21:01:02+0800 sshd[14]: Invalid user nobody here from 192.0.2.3 port 5013
2026-12-16T21:01:02+0800 sshd[14]: pam_unix(sshd:auth): authentication failure; logname= uid=0 euid=0 tty=ssh ruser= rhost=192.0.2.3
2026-12-16T21:01:03+0800 sshd[12]: Accepted publickey for alice from 2001:db8::1 port 5012 ssh2: ED25519 SHA256:omitted
2026-12-16T21:01:04+0800 sshd[14]: Failed password for invalid user nobody here from 192.0.2.3 port 5013 ssh2
2026-12-16T21:01:07+0800 sshd[14]: Failed password for invalid user nobody here from 192.0.2.3 port 5013 ssh2
2026-12-16T21:01:09+0800 sshd-session[15]: Failed keyboard-interactive/pam for dev from 2001:db8::2 port 5014 ssh2
2026-12-16T21:01:10+0800 sshd-session[15]: Disconnected from authenticating user dev 2001:db8::2 port 5014 [preauth]`
	want := []LoginAttempt{
		{"2026-12-16T21:01:09+0800", "dev", "2001:db8::2", "keyboard-interactive/pam", "failed"},
		{"2026-12-16T21:01:07+0800", "nobody here", "192.0.2.3", "password", "invalid"},
		{"2026-12-16T21:01:04+0800", "nobody here", "192.0.2.3", "password", "invalid"},
		{"2026-12-16T21:01:03+0800", "alice", "2001:db8::1", "publickey", "accepted"},
		{"2026-12-16T21:01:01.123456+08:00", "alice", "2001:db8::1", "publickey", "failed"},
		{"Dec  6 10:12:01", "dev", "192.0.2.123", "password", "accepted"},
	}
	for _, limit := range []int{-1, 0, 1, 3, 20} {
		got := ParseLoginAttempts(strings.ReplaceAll(log, "\n", "\r\n"), limit)
		if got == nil || !slices.Equal(got, want[:max(0, min(limit, len(want)))]) {
			t.Errorf("limit=%d got %+v", limit, got)
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), "SHA256") || strings.Contains(string(raw), "sshd[") {
			t.Fatal("unexpected raw log fields")
		}
	}
}

func TestParseStandaloneLoginFailures(t *testing.T) {
	const log = `2026-12-16T12:00:00Z sshd[11]: Invalid user test from 192.0.2.1 port 4343
2026-12-16T12:00:01Z sshd[22]: pam_unix(sshd:auth): authentication failure; logname= uid=0 euid=0 tty=ssh ruser= rhost=192.0.2.1  user=ops
2026-12-16T12:00:02Z sshd[23]: error: PAM: Authentication failure for illegal user bot from 2001:db8::1
2026-12-16T12:00:03Z sshd[24]: PAM: Authentication error for ops from 192.0.2.2
2026-12-16T12:00:04Z sshd[25]: pam_unix(sshd:auth): authentication failure; rhost=192.0.2.3`
	want := []LoginAttempt{
		{"2026-12-16T12:00:04Z", "", "192.0.2.3", "pam", "failed"},
		{"2026-12-16T12:00:03Z", "ops", "192.0.2.2", "pam", "failed"},
		{"2026-12-16T12:00:02Z", "bot", "2001:db8::1", "pam", "invalid"},
		{"2026-12-16T12:00:01Z", "ops", "192.0.2.1", "pam", "failed"},
		{"2026-12-16T12:00:00Z", "test", "192.0.2.1", "", "invalid"},
	}
	if got := ParseLoginAttempts(log, 10); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestParseLoginAttemptsRejectsNoise(t *testing.T) {
	const prefix = "Jan 19 21:03:17 host sshd[100]: "
	log := strings.Join([]string{
		"no journal files",
		"Jan 19 21:03:17 host sudo[99]: sshd[100]: Failed password for dev from 192.0.2.2 port 1234",
		prefix + "pam_unix(sshd:session): session opened for user dev",
		prefix + "Accepted password for x from 192.0.2.999 port 20 ssh2",
		prefix + "Failed publickey for bad\x1b[31m from 2001:db8::1 port 20",
		prefix + "Invalid user bad\u202euser from 192.0.2.2 port 20",
		prefix + "Invalid user " + strings.Repeat("x", 300) + " from 192.0.2.2 port 20",
		prefix + "Invalid user \xff from 192.0.2.2 port 20",
		prefix + "pam_unix(sshd:auth): authentication failure; user=test",
	}, "\n")
	if got := ParseLoginAttempts(log, 10); len(got) != 0 {
		t.Errorf("unexpected attempts %+v", got)
	}
}
