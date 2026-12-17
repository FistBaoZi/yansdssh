package remote

import (
	"context"
	"strings"
	"unicode"
)

// Only fixed commands run on the connected host. Prefix every data line so
// that even a multiline journal message cannot start another section.
const historyPrelude = `bash -o pipefail -c '
export LC_ALL=C SYSTEMD_COLORS=0
printf "YQ-HISTORY\n"
emit() { cut -b 1-"$2" | sed "s/^/$1 /"; }
date -Iseconds | emit serverTime 48
zone=$(timedatectl show -p Timezone --value 2>/dev/null) || zone=
if [ -z "$zone" ]; then
  zonefile=$(readlink -f /etc/localtime 2>/dev/null)
  case "$zonefile" in */zoneinfo/*) zone=${zonefile#*/zoneinfo/} ;; esac
fi
if [ -z "$zone" ] && [ -r /etc/timezone ]; then read -r zone < /etc/timezone; fi
printf "%s\n" "$zone" | emit timezone 100
journal() { journalctl --system --no-pager --no-hostname -o short-iso "$@"; }
probe=$(journal -n 1 2>&1)
if printf "%s\n" "$probe" | grep -E "^[0-9]{4}-[0-9]{2}-[0-9]{2}T" >/dev/null; then
  access=ok
else
  case "$probe" in
    *"Permission denied"*|*"insufficient permissions"*|*"not seeing messages"*|*"permission denied"*) access=denied ;;
    *) access=unavailable ;;
  esac
fi
printf "access %s\n" "$access"
`

const bootHistoryCommand = historyPrelude + `
TZ=UTC0 uptime -s 2>/dev/null | emit bootTime 40
last -x --time-format iso -n 20 reboot shutdown 2>/dev/null |
  grep -E "^(reboot|shutdown)[[:space:]]+" | emit events 300
if [ "$access" = ok ]; then
  journalctl --system --no-pager --utc --list-boots 2>/dev/null |
    grep -E "^[[:space:]]*-?[0-9]+[[:space:]]" | tail -n 12 | emit boots 320
  if journal -q -b -1 -n 100 2>/dev/null | tail -n 100 | emit previous 2048; then
    journal -q -k -b -1 -n 5000 2>/dev/null |
      grep -iE "out of memory|oom|killed process|panic|watchdog|segfault|thermal|hardware error" |
      tail -n 50 | emit kernel 1600
    if [ "${PIPESTATUS[0]}" != 0 ]; then echo "missingKernel yes"; fi
  fi
fi
apt-config dump 2>/dev/null | grep -i "^Unattended-Upgrade::Automatic-Reboot" | head -n 8 | emit automatic 300
updates=/var/log/unattended-upgrades/unattended-upgrades.log
if [ -r "$updates" ]; then
  tail -n 2000 "$updates" | grep -iE "reboot|restart" | tail -n 30 | emit upgrades 1024
else
  echo "missingUpgrades yes"
fi
echo YQ-END
'`

const loginHistoryCommand = historyPrelude + `
authlines() {
  grep -E "sshd(-session|-auth)?(\\[[0-9]+\\])?: (Accepted |Failed |Invalid user |(error: )?PAM: Authentication |pam_unix\\(sshd:auth\\): authentication failure)" |
    tail -n 400 | emit auth 1024
}
if [ "$access" = ok ]; then
  journal -q -n 1200 -t sshd -t sshd-session -t sshd-auth 2>/dev/null | authlines
  status=("${PIPESTATUS[@]}")
  if [ "${status[0]}" = 0 ] && [ "${status[1]}" = 0 ]; then
    echo "source journal"
    echo YQ-END
    exit 0
  fi
  if [ "${status[0]}" != 0 ]; then echo "missingSSH yes"; fi
fi
if [ -r /var/log/auth.log ]; then
  tail -n 3000 /var/log/auth.log | authlines
  if [ "${PIPESTATUS[0]}" = 0 ]; then echo "source file"; fi
fi
echo YQ-END
'`

type HistorySection struct {
	Key    string   `json:"key"`
	Lines  []string `json:"lines"`
	Notice string   `json:"notice"`
}

type BootHistory struct {
	Session    string           `json:"session"`
	BootTime   string           `json:"bootTime"`
	ServerTime string           `json:"serverTime"`
	Timezone   string           `json:"timezone"`
	Sections   []HistorySection `json:"sections"`
}

type LoginHistory struct {
	Session  string             `json:"session"`
	Timezone string             `json:"timezone"`
	Source   string             `json:"source"`
	Notice   string             `json:"notice"`
	Attempts []LoginAttempt     `json:"attempts"`
	Suspects []BruteForceSource `json:"suspects"`
}

type historyOutput map[string][]string

func (h historyOutput) first(key string) string {
	if len(h[key]) == 0 {
		return ""
	}
	return h[key][0]
}

func parseHistory(raw string) (historyOutput, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	_, body, ok := strings.Cut(raw, "YQ-HISTORY\n")
	if !ok || !strings.HasSuffix(strings.TrimSpace(body), "\nYQ-END") {
		return nil, errHistoryUnsupported
	}
	h := historyOutput{}
	for line := range strings.SplitSeq(body, "\n") {
		key, value, found := strings.Cut(line, " ")
		if !found || value == "" {
			continue
		}
		if key != "auth" {
			value = strings.Map(func(r rune) rune {
				if r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
					return -1
				}
				return r
			}, value)
		}
		h[key] = append(h[key], value)
	}
	switch h.first("access") {
	case "ok", "denied", "unavailable":
		return h, nil
	}
	return nil, errHistoryUnsupported
}

func (h historyOutput) journalNotice() string {
	switch h.first("access") {
	case "denied":
		return "当前 SSH 账号没有系统日志读取权限，请联系服务器管理员。"
	case "unavailable":
		return "系统日志不可用，请检查 journalctl、日志保留设置和当前账号权限。"
	}
	return ""
}

func (h historyOutput) bootHistory() BootHistory {
	clock := h.serverClock()
	history := BootHistory{BootTime: utcToChina(h.first("bootTime")), ServerTime: clock.chinaNow(), Timezone: clock.name}
	for _, key := range []string{"events", "boots", "previous", "kernel", "automatic", "upgrades"} {
		section := HistorySection{Key: key, Lines: make([]string, len(h[key]))}
		for i, line := range h[key] {
			section.Lines[i] = clock.localize(key, line)
		}
		if len(section.Lines) == 0 {
			switch key {
			case "events":
				section.Notice = "未获取到开关机记录，请检查 last 命令和 /var/log/wtmp 是否可读。"
			case "boots", "previous", "kernel":
				section.Notice = h.journalNotice()
				if section.Notice == "" {
					if key == "boots" {
						section.Notice = "没有可读取的启动记录。"
					} else if len(h["previous"]) == 0 {
						section.Notice = "无法读取上次启动的日志，可能未启用持久化或日志已被清理。"
					} else if h.first("missingKernel") != "" {
						section.Notice = "无法读取上次启动的内核日志，请检查权限和日志保留设置。"
					} else {
						section.Notice = "在最近 5000 条可读取的内核日志中未找到匹配的异常线索。"
					}
				}
			case "automatic":
				section.Notice = "未读取到 APT 自动重启配置。"
			case "upgrades":
				if h.first("missingUpgrades") != "" {
					section.Notice = "无人值守更新日志不存在或当前账号无权读取。"
				} else {
					section.Notice = "最近 2000 行无人值守更新日志中没有重启相关记录。"
				}
			}
		}
		history.Sections = append(history.Sections, section)
	}
	return history
}

func (h historyOutput) loginHistory() LoginHistory {
	clock := h.serverClock()
	result := LoginHistory{Timezone: clock.name, Attempts: ParseLoginAttempts(strings.Join(h["auth"], "\n"), 200)}
	result.Suspects = detectBruteForce(result.Attempts, clock)
	for i := range result.Attempts {
		result.Attempts[i].Time = clock.loginTime(result.Attempts[i].Time)
	}
	switch h.first("source") {
	case "journal":
		result.Source = "systemd journal"
	case "file":
		result.Source = "/var/log/auth.log"
		result.Notice = "已改查 /var/log/auth.log 的最近 3000 行。"
	default:
		result.Notice = h.journalNotice()
		if h.first("missingSSH") != "" {
			result.Notice = "无法查询 SSH 系统日志，请检查 journalctl 和当前账号权限。"
		}
		if result.Notice != "" {
			result.Notice += "未找到可读的 /var/log/auth.log。"
		}
	}
	if len(result.Attempts) == 0 && (result.Source != "" || result.Notice == "") {
		result.Notice += "在可读取的近期日志中未找到可识别的 SSH 登录记录。"
	}
	return result
}

func (c *Client) BootHistory(ctx context.Context) (BootHistory, error) {
	out, err := c.readMonitor(ctx, bootHistoryCommand)
	if err != nil {
		return BootHistory{}, err
	}
	h, err := parseHistory(out)
	if err != nil {
		return BootHistory{}, err
	}
	return h.bootHistory(), nil
}

func (c *Client) LoginHistory(ctx context.Context) (LoginHistory, error) {
	out, err := c.readMonitor(ctx, loginHistoryCommand)
	if err != nil {
		return LoginHistory{}, err
	}
	h, err := parseHistory(out)
	if err != nil {
		return LoginHistory{}, err
	}
	return h.loginHistory(), nil
}
