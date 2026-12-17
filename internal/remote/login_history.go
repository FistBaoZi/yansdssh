package remote

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type LoginAttempt struct {
	Time   string `json:"time"`
	User   string `json:"user"`
	Source string `json:"source"`
	Method string `json:"method"`
	Result string `json:"result"`
}

var (
	// journalctl -o short-iso [--no-hostname], RFC 3339 and traditional auth.log.
	sshdLine    = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)|[A-Z][a-z]{2} +\d{1,2} \d\d:\d\d:\d\d) +(?:[^\s:]+ +)?sshd(?:-session|-auth)?(?:\[(\d+)\])?: +(.+)$`)
	sshdAuth    = regexp.MustCompile(`^(Accepted|Failed) ([a-z0-9/-]+) for (invalid user )?(.*) from (\S+) port \d+(?: |$)`)
	sshdInvalid = regexp.MustCompile(`^Invalid user (.*) from (\S+) port \d+(?: |$)`)
	sshdPAM     = regexp.MustCompile(`^(?:error: )?PAM: Authentication (?:failure|error) for (illegal user |invalid user )?(\S+) from (\S+)`)
)

func parseLoginLine(line string) (LoginAttempt, string) {
	var a LoginAttempt
	if len(line) > 8192 || !utf8.ValidString(line) {
		return a, ""
	}
	fields := sshdLine.FindStringSubmatch(line)
	if fields == nil {
		return a, ""
	}
	msg := fields[3]
	if m := sshdAuth.FindStringSubmatch(msg); m != nil {
		a.Result, a.Method, a.User, a.Source = strings.ToLower(m[1]), m[2], m[4], m[5]
		if m[3] != "" {
			a.Result = "invalid"
		}
	} else if m := sshdInvalid.FindStringSubmatch(msg); m != nil {
		a.Result, a.User, a.Source = "invalid", m[1], m[2]
	} else if m := sshdPAM.FindStringSubmatch(msg); m != nil {
		a.Result, a.Method, a.User, a.Source = "failed", "pam", m[2], m[3]
		if m[1] != "" {
			a.Result = "invalid"
		}
	} else if rest, ok := strings.CutPrefix(msg, "pam_unix(sshd:auth): authentication failure;"); ok {
		a.Result, a.Method = "failed", "pam"
		for _, field := range strings.Fields(rest) {
			switch key, value, _ := strings.Cut(field, "="); key {
			case "rhost":
				a.Source = value
			case "user":
				a.User = value
			}
		}
	} else {
		return a, ""
	}
	ip, err := netip.ParseAddr(a.Source)
	if err != nil || ip.Zone() != "" || len(a.User) > 256 || strings.IndexFunc(a.User, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return LoginAttempt{}, ""
	}
	a.Source, a.Time = ip.Unmap().String(), fields[1]
	return a, fields[2]
}

// ParseLoginAttempts expects chronological log lines and returns the newest
// authentication attempts first. Keep the server's original timestamp and zone.
func ParseLoginAttempts(text string, limit int) []LoginAttempt {
	attempts := []LoginAttempt{}
	if limit <= 0 {
		return attempts
	}
	pending := make(map[string]int)
	for line := range strings.SplitSeq(text, "\n") {
		a, pid := parseLoginLine(strings.TrimSuffix(line, "\r"))
		if a.Result == "" {
			continue
		}
		// sshd can log Invalid user, pam_unix and Failed password for
		// one attempt. Merge only its precursors, never two password retries.
		if i, ok := pending[pid]; ok {
			prev := &attempts[i]
			if a.Result != "accepted" && prev.Source == a.Source && prev.Method != a.Method &&
				(prev.User == "" || a.User == "" || prev.User == a.User) {
				if a.User == "" {
					a.User = prev.User
				}
				if prev.Result == "invalid" {
					a.Result = "invalid"
				}
				prev.Result = ""
			}
			delete(pending, pid)
		}
		if pid != "" && (a.Method == "" || a.Method == "pam") {
			pending[pid] = len(attempts)
		}
		attempts = append(attempts, a)
	}
	attempts = slices.DeleteFunc(attempts, func(a LoginAttempt) bool { return a.Result == "" })
	slices.Reverse(attempts)
	// Copy only display fields, so no returned string keeps the raw log alive.
	out := make([]LoginAttempt, min(limit, len(attempts)))
	for i := range out {
		a := attempts[i]
		a.Time, a.User, a.Method = strings.Clone(a.Time), strings.Clone(a.User), strings.Clone(a.Method)
		out[i] = a
	}
	return out
}
