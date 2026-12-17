package remote

import (
	"cmp"
	"slices"
	"time"
)

const (
	bruteForceWindow    = 10 * time.Minute
	bruteForceThreshold = 5
)

type BruteForceSource struct {
	Source       string   `json:"source"`
	Failures     int      `json:"failures"`
	Peak         int      `json:"peak"`
	Successes    int      `json:"successes"`
	Users        []string `json:"users"`
	LastTime     string   `json:"lastTime"`
	AutoEligible bool     `json:"-"`
}

// detectBruteForce takes deduplicated attempts before conversion to display
// strings. Only the peak is windowed. Totals describe the whole visible sample.
func detectBruteForce(attempts []LoginAttempt, clock serverClock) []BruteForceSource {
	type activity struct {
		BruteForceSource
		times  []time.Time
		latest time.Time
		recent int
	}
	byIP := make(map[string]*activity)
	for _, a := range attempts {
		group := byIP[a.Source]
		if group == nil {
			group = &activity{BruteForceSource: BruteForceSource{Source: a.Source, Users: []string{}}}
			byIP[a.Source] = group
		}
		if a.User != "" && !slices.Contains(group.Users, a.User) {
			group.Users = append(group.Users, a.User)
		}
		switch a.Result {
		case "accepted":
			group.Successes++
		case "failed", "invalid":
			group.Failures++
			if stamp, _ := clock.loginInstant(a.Time); !stamp.IsZero() {
				if age := clock.now.Sub(stamp); !clock.now.IsZero() && age >= 0 && age <= bruteForceWindow {
					group.recent++
				}
				group.times = append(group.times, stamp)
				if stamp.After(group.latest) {
					group.latest, group.LastTime = stamp, a.Time
				}
			}
		}
	}

	result := []BruteForceSource{}
	for _, group := range byIP {
		if len(group.times) < bruteForceThreshold {
			continue
		}
		// Use elapsed time instead of clock-aligned buckets. Include both
		// endpoints even when the interval crosses a date or UTC offset change.
		slices.SortFunc(group.times, time.Time.Compare)
		start := 0
		for end, stamp := range group.times {
			for stamp.Sub(group.times[start]) > bruteForceWindow {
				start++
			}
			group.Peak = max(group.Peak, end-start+1)
		}
		if group.Peak >= bruteForceThreshold {
			group.AutoEligible = group.recent >= bruteForceThreshold && group.Successes == 0
			group.LastTime = clock.loginTime(group.LastTime)
			result = append(result, group.BruteForceSource)
		}
	}
	slices.SortFunc(result, func(a, b BruteForceSource) int {
		return cmp.Or(cmp.Compare(b.Peak, a.Peak), cmp.Compare(b.Failures, a.Failures), cmp.Compare(a.Source, b.Source))
	})
	return result
}
