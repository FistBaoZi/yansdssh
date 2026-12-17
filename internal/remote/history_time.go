package remote

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Windows clients also need the server's historical zone rules.
)

const historyTime = "2006-01-02 15:04:05"

var (
	chinaTime     = time.FixedZone("UTC+8", 8*60*60)
	isoStamp      = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)`)
	bootStamp     = regexp.MustCompile(`(?:[A-Z][a-z]{2} +)?(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)(?: UTC)?`)
	localStamp    = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)
	rebootSetting = regexp.MustCompile(`(?i)^Unattended-Upgrade::Automatic-Reboot-Time\s+"([0-9]{1,2}:[0-9]{2})"`)
)

type serverClock struct {
	now  time.Time
	zone *time.Location
	name string
}

func (h historyOutput) serverClock() serverClock {
	c := serverClock{name: h.first("timezone")}
	c.now, _ = time.Parse(time.RFC3339, h.first("serverTime"))
	if c.name != "" && c.name != "Local" {
		c.zone, _ = time.LoadLocation(c.name)
	}
	if !c.now.IsZero() {
		if c.zone == nil {
			c.name = "UTC" + c.now.Format("-07:00")
		} else {
			c.now = c.now.In(c.zone)
		}
	}
	return c
}

func (c serverClock) chinaNow() string {
	if c.now.IsZero() {
		return ""
	}
	return c.now.In(chinaTime).Format(historyTime)
}

func utcToChina(value string) string {
	if value == "" {
		return ""
	}
	stamp, err := time.Parse(historyTime, value)
	if err != nil {
		return value + "（原时间）"
	}
	return stamp.In(chinaTime).Format(historyTime)
}

func parseISOTime(value string) (time.Time, error) {
	stamp, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Parse("2006-01-02T15:04:05-0700", value)
	}
	return stamp, nil
}

func isoToChina(value string) string {
	stamp, err := parseISOTime(value)
	if err != nil {
		return value + "（原时间）"
	}
	return stamp.In(chinaTime).Format(historyTime)
}

func (c serverClock) localTime(value string) string {
	if c.zone != nil {
		stamp, err := time.ParseInLocation(historyTime, value, c.zone)
		if err == nil && stamp.Format(historyTime) == value {
			return stamp.In(chinaTime).Format(historyTime)
		}
	}
	return value + "（原时间）"
}

// loginInstant also reports whether the year had to be inferred. A zero
// timestamp cannot be used in a time window, but the row stays visible.
func (c serverClock) loginInstant(value string) (time.Time, bool) {
	if isoStamp.MatchString(value) {
		stamp, _ := parseISOTime(value)
		return stamp, false
	}
	// Traditional syslog omits the year. Infer it from the server's date,
	// including a December entry read just after New Year.
	if c.zone != nil && !c.now.IsZero() {
		for _, year := range []int{c.now.Year(), c.now.Year() - 1} {
			stamp, err := time.ParseInLocation("2006 Jan _2 15:04:05", strconv.Itoa(year)+" "+value, c.zone)
			if err == nil && !stamp.After(c.now.Add(time.Minute)) {
				return stamp, true
			}
		}
	}
	return time.Time{}, false
}

func (c serverClock) loginTime(value string) string {
	stamp, inferred := c.loginInstant(value)
	if stamp.IsZero() {
		return value + "（原时间）"
	}
	result := stamp.In(chinaTime).Format(historyTime)
	if inferred {
		result += "（推算）"
	}
	return result
}

func (c serverClock) localize(key, line string) string {
	switch key {
	case "automatic":
		// APT specifies a wall-clock time, not an actual restart event.
		if m := rebootSetting.FindStringSubmatch(line); m != nil && c.zone != nil && !c.now.IsZero() {
			wall, err := time.Parse("15:04", m[1])
			if err == nil {
				year, month, day := c.now.Date()
				next := time.Date(year, month, day, wall.Hour(), wall.Minute(), 0, 0, c.zone)
				if next.Before(c.now) {
					next = next.AddDate(0, 0, 1)
				}
				if next.Hour() == wall.Hour() && next.Minute() == wall.Minute() {
					return line + "  （下次对应北京时间 " + next.In(chinaTime).Format("2006-01-02 15:04") + "）"
				}
			}
		}
	case "boots":
		// --utc --list-boots prints first/last message times with weekday names.
		return bootStamp.ReplaceAllStringFunc(line, func(s string) string {
			return utcToChina(bootStamp.FindStringSubmatch(s)[1])
		})
	case "events":
		return isoStamp.ReplaceAllStringFunc(line, isoToChina)
	case "previous", "kernel", "upgrades":
		// Preserve any other timestamps in the message itself.
		if stamp, rest, _ := strings.Cut(line, " "); isoStamp.MatchString(stamp) {
			return isoToChina(stamp) + " " + rest
		}
		if key == "upgrades" {
			return localStamp.ReplaceAllStringFunc(line, c.localTime)
		}
	}
	return line
}
