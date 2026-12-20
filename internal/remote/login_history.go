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
}

var (
	// journalctl -o short-iso [--no-hostname], RFC 3339 and traditional auth.log.
	sshdLine = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)|[A-Z][a-z]{2} +\d{1,2} \d\d:\d\d:\d\d) +(?:[^\s:]+ +)?sshd(?:-session|-auth)?(?:\[\d+\])?: +(.+)$`)
	sshdAuth = regexp.MustCompile(`^Accepted ([a-z0-9/-]+) for (.*) from (\S+) port \d+(?: |$)`)
)

func parseLoginLine(line string) LoginAttempt {
	var a LoginAttempt
	if len(line) > 8192 || !utf8.ValidString(line) {
		return a
	}
	fields := sshdLine.FindStringSubmatch(line)
	if fields == nil {
		return a
	}
	m := sshdAuth.FindStringSubmatch(fields[2])
	if m == nil {
		return a
	}
	a.Method, a.User, a.Source = m[1], m[2], m[3]
	ip, err := netip.ParseAddr(a.Source)
	if err != nil || ip.Zone() != "" || len(a.User) > 256 || strings.IndexFunc(a.User, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return LoginAttempt{}
	}
	a.Source, a.Time = ip.Unmap().String(), fields[1]
	return a
}

// ParseLoginAttempts expects chronological log lines and returns the newest
// authentication attempts first. Keep the server's original timestamp and zone.
func ParseLoginAttempts(text string, limit int) []LoginAttempt {
	attempts := []LoginAttempt{}
	if limit <= 0 {
		return attempts
	}
	for line := range strings.SplitSeq(text, "\n") {
		a := parseLoginLine(strings.TrimSuffix(line, "\r"))
		if a.Source == "" {
			continue
		}
		attempts = append(attempts, a)
	}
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
