package remote

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAutoBlockRequiresCurrentFailures(t *testing.T) {
	clock := historyOutput{"serverTime": {"2026-12-17T00:02:00+08:00"}}.serverClock()
	for _, tc := range []struct {
		name              string
		age               time.Duration
		success, eligible bool
	}{
		{"active", 10 * time.Minute, false, true},
		{"old burst", 10*time.Minute + time.Second, false, false},
		{"future", -time.Second, false, false},
		{"shared source", time.Minute, true, false},
	} {
		var rows []LoginAttempt
		for range 5 {
			rows = append(rows, LoginAttempt{Source: "192.0.2.8", Time: clock.now.Add(-tc.age).UTC().Format(time.RFC3339), Result: "failed"})
		}
		if tc.success {
			rows = append(rows, LoginAttempt{Source: "192.0.2.8", Result: "accepted"})
		}
		got := detectBruteForce(rows, clock)
		if len(got) != 1 || got[0].AutoEligible != tc.eligible {
			t.Errorf("%s %+v", tc.name, got)
		}
		if detectBruteForce(rows, serverClock{})[0].AutoEligible {
			t.Fatal("automatic action without a server clock")
		}
	}
}

func TestBruteForceAggregatesByIP(t *testing.T) {
	const log = `2026-12-16T15:55:00Z sshd[11]: Invalid user gitlab from 192.0.2.1 port 2000
2026-12-16T15:55:00Z sshd[11]: pam_unix(sshd:auth): authentication failure; rhost=192.0.2.1
2026-12-16T15:55:00Z sshd[11]: Failed password for invalid user gitlab from ::ffff:192.0.2.1 port 2000
2026-12-16T15:55:01Z sshd[12]: Failed password for root from 2001:db8::1 port 2000
2026-12-16T15:55:01Z sshd[13]: Failed password for root from 192.0.2.1 port 2001
2026-12-16T15:55:02Z sshd[13]: Failed password for root from 192.0.2.1 port 2001
2026-12-16T15:55:03Z sshd[14]: Accepted publickey for deploy from 192.0.2.1 port 2002
2026-12-16T15:55:04Z sshd[15]: Invalid user gitlab from 192.0.2.1 port 2003
2026-12-17T00:05:00+0800 sshd[16]: Failed password for root from 192.0.2.1 port 2004
2026-12-17T00:20:00+0800 sshd[17]: Failed password for root from 192.0.2.1 port 2005`
	rows := ParseLoginAttempts(log, 200)
	before := slices.Clone(rows)
	got := detectBruteForce(rows, serverClock{})
	want := []BruteForceSource{{
		Source: "192.0.2.1", Failures: 6, Peak: 5, Successes: 1,
		Users: []string{"root", "gitlab", "deploy"}, LastTime: "2026-12-17 00:20:00",
	}}
	if !reflect.DeepEqual(got, want) || !slices.Equal(before, rows) {
		t.Fatalf("sources = %+v, attempts = %+v", got, rows)
	}
	// One microsecond outside the window must not trigger a block suggestion.
	late := strings.Replace(log, "00:05:00+0800", "00:05:00.000001+08:00", 1)
	if got := detectBruteForce(ParseLoginAttempts(late, 200), serverClock{}); len(got) != 0 {
		t.Fatalf("counted out-of-window, duplicate, successful or unrelated logins: %+v", got)
	}
}

func TestBruteForcePeakAndUnknownTime(t *testing.T) {
	var attempts []LoginAttempt
	for _, ip := range []string{"2001:db8::1", "192.0.2.1", "192.0.2.2"} {
		for _, stamp := range []string{"2026-03-08T03:03:00-04:00", "2026-03-08T01:59:59-05:00",
			"2026-03-08T07:01:00Z", "2026-03-08T03:05:00-0400", "2026-02-30T03:01:00-0400", "Jan 12 14:30:00"} {
			attempts = append(attempts, LoginAttempt{Time: stamp, Source: ip, Result: "failed"})
		}
	}
	if got := detectBruteForce(attempts, serverClock{}); len(got) != 0 {
		t.Fatalf("unknown time counted towards threshold: %+v", got)
	}
	for _, ip := range []string{"192.0.2.2", "2001:db8::1", "2001:db8::1"} {
		attempts = append(attempts, LoginAttempt{Source: ip, Time: "2026-03-08T07:05:00Z", Result: "invalid"})
	}
	got := detectBruteForce(attempts, serverClock{})
	if len(got) != 2 || got[0].Source != "2001:db8::1" || got[0].Peak != 6 || got[0].Failures != 8 ||
		got[0].LastTime != "2026-03-08 15:05:00" || got[1].Peak != 5 || got[1].Source != "192.0.2.2" {
		t.Fatalf("unexpected peaks or sort order: %+v", got)
	}
}

func TestBruteForceInferredYear(t *testing.T) {
	clock := historyOutput{"serverTime": {"2027-01-01T00:05:00-05:00"}, "timezone": {"America/New_York"}}.serverClock()
	var attempts []LoginAttempt
	for _, stamp := range []string{"Dec 31 23:54:30", "Dec 31 23:55:00", "Dec 31 23:58:00", "Jan  1 00:01:00", "Jan  1 00:04:30"} {
		attempts = append(attempts, LoginAttempt{Time: stamp, Source: "192.0.2.1", Result: "invalid"})
	}
	got := detectBruteForce(attempts, clock)
	if len(got) != 1 || got[0].Peak != 5 || got[0].LastTime != "2027-01-01 13:04:30（推算）" {
		t.Fatalf("unexpected inferred year or timezone: %+v", got)
	}
}
