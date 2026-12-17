package remote

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Exercise the actual filters and exit statuses with fixtures only. No SSH,
// host logs or system configuration are needed for this test.
func TestHistoryCommands(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if runtime.GOOS == "windows" {
		bash = filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
		_, err = os.Stat(bash)
	}
	if err != nil {
		t.Skip("requires bash")
	}
	const fixtures = `
timedatectl() { [ "$DENIED" = no ] && echo America/New_York; }
readlink() { [ "$2" = /etc/localtime ] && echo /usr/share/zoneinfo/America/New_York; }
date() { echo 2026-12-17T00:00:00-05:00; }
uptime() { [ "$TZ" = UTC0 ] && echo "2026-12-16 19:25:16"; }
last() { echo "reboot   system boot   2026-12-16T14:25:16-05:00"; echo "wtmp begins"; }
apt-config() { echo "Unattended-Upgrade::Automatic-Reboot \"true\";"; }
journalctl() {
  if [ "$DENIED" = yes ]; then echo "Permission denied" >&2; return 1; fi
  case "$*" in
    *"--list-boots"*) echo " -1 11111111111111111111111111111111 Wed 2026-12-16 19:20:00 UTC Wed 2026-12-16 19:24:15 UTC" ;;
    *"-t sshd"*) echo "2026-12-16T14:25:40-0500 sshd[67]: Accepted publickey for dev from 192.0.2.1 port 52233 ssh2" ;;
    *"-k -b"*) echo "2026-12-16T14:24:10-0500 kernel: Out of memory" ;;
    *"-b -1"*) echo "2026-12-16T14:24:14-0500 systemd[1]: Rebooting." ;;
    *) echo "A warning before the journal entry" >&2; echo "2026-12-16T14:24:15-0500 test[1]: Permission denied" ;;
  esac
}
`
	dir := t.TempDir()
	for name, content := range map[string]string{
		"auth.log":    "Dec 16 15:00:00 host sshd[3]: Failed password for demo from 192.0.2.3 port 2300 ssh2\n",
		"updates.log": "2026-12-16 14:20:01,456 INFO reboot requested\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(command, denied string) historyOutput {
		t.Helper()
		script := strings.TrimSuffix(strings.TrimPrefix(command, "bash -o pipefail -c '"), "'")
		script = strings.NewReplacer("/var/log/unattended-upgrades/unattended-upgrades.log", "updates.log",
			"/var/log/auth.log", "auth.log", "/etc/timezone", "timezone").Replace(script)
		cmd := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-o", "pipefail", "-s")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DENIED="+denied)
		cmd.Stdin = strings.NewReader(fixtures + script)
		raw, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		h, err := parseHistory(string(raw))
		if err != nil {
			t.Fatalf("failed to parse script output %q", raw)
		}
		return h
	}
	report := run(bootHistoryCommand, "no").bootHistory()
	if report.BootTime != "2026-12-17 03:25:16" || report.ServerTime != "2026-12-17 13:00:00" {
		t.Fatal(report)
	}
	for _, section := range report.Sections {
		if len(section.Lines) != 1 || section.Notice != "" {
			t.Fatalf("unexpected section %+v", section)
		}
	}
	for denied, source := range map[string]string{"no": "systemd journal", "yes": "/var/log/auth.log"} {
		report := run(loginHistoryCommand, denied).loginHistory()
		if report.Source != source || report.Timezone != "America/New_York" || len(report.Attempts) != 1 || !strings.HasPrefix(report.Attempts[0].Time, "2026-12-17") {
			t.Fatalf("expected %s, got %+v", source, report)
		}
	}
}

const bootOutput = `YQ-HISTORY
serverTime 2026-12-17T11:22:33+08:00
timezone Asia/Shanghai
access ok
bootTime 2026-12-16 19:25:16
events reboot   system boot 6.8.0 2026-12-16T19:25:16+00:00   still running
events shutdown system down 6.8.0 2026-12-16T19:24:57+00:00 - 2026-12-16T19:25:16+00:00
boots -1 88888888888888888888888888888888 Tue 2026-12-15 23:10:00 UTC Wed 2026-12-16 19:25:00 UTC
previous 2026-12-16T14:24:57-0500 systemd[1]: Rebooting. 2026-12-16T19:00:00Z
previous YQ-END
kernel 2026-12-16T19:24:55+0000 kernel: Out of memory
automatic Unattended-Upgrade::Automatic-Reboot "true";
upgrades 2026-12-17 03:24:56,101 WARNING reboot required
YQ-END
`

const loginOutput = `YQ-HISTORY
serverTime 2026-12-17T00:31:02+08:00
timezone Asia/Shanghai
access ok
auth 2026-12-16T16:25:16+0000 sshd[991]: Failed password for demo from 192.0.2.20 port 43567 ssh2
auth 2026-12-17T00:30:00+0800 sshd[992]: Accepted publickey for ops from 2001:db8::1 port 47426 ssh2
source journal
YQ-END
`

func TestBootHistoryChinaTime(t *testing.T) {
	h, err := parseHistory("banner\n" + strings.ReplaceAll(bootOutput, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := h.bootHistory()
	if b.BootTime != "2026-12-17 03:25:16" || b.ServerTime != "2026-12-17 11:22:33" || len(b.Sections) != 6 {
		t.Fatalf("开机时间或当前时间错误 %+v", b)
	}
	for i, want := range []string{
		"2026-12-17 03:24:57 - 2026-12-17 03:25:16",
		"2026-12-16 07:10:00 2026-12-17 03:25:00",
		"2026-12-17 03:24:57 systemd[1]: Rebooting. 2026-12-16T19:00:00Z\nYQ-END",
		"2026-12-17 03:24:55 kernel: Out of memory", "Automatic-Reboot", "2026-12-17 03:24:56,101",
	} {
		section := b.Sections[i]
		if section.Notice != "" || !strings.Contains(strings.Join(section.Lines, "\n"), want) {
			t.Errorf("期望包含 %q，得到 %+v", want, section)
		}
	}
}

func TestHistoryServerZone(t *testing.T) {
	h := historyOutput{"serverTime": {"2027-01-01T00:20:00-05:00"}, "timezone": {"America/New_York"}}
	clock := h.serverClock()
	if clock.chinaNow() != "2027-01-01 13:20:00" {
		t.Fatal("服务器时间未按偏移换算")
	}
	for input, want := range map[string]string{
		"Dec 31 20:00:00":                  "2027-01-01 09:00:00（推算）",
		"Jul  2 11:30:00":                  "2026-07-02 23:30:00（推算）",
		"2026-12-16T22:20:00.012345+05:30": "2026-12-17 00:50:00",
		"2026-12-17T00:00:00Z":             "2026-12-17 08:00:00",
		"2026-12-17T08:00:00+0800":         "2026-12-17 08:00:00",
		"2026-12-17T02:00:00+1100":         "2026-12-16 23:00:00",
	} {
		if got := clock.loginTime(input); got != want {
			t.Errorf("%s 换算为 %s，应为 %s", input, got, want)
		}
	}
	if line := clock.localize("upgrades", "2026-07-02 13:30:00,000 reboot"); line != "2026-07-03 01:30:00,000 reboot" {
		t.Error(line)
	}
	if line := clock.localize("automatic", `Unattended-Upgrade::Automatic-Reboot-Time "22:30";`); !strings.Contains(line, "2027-01-02 11:30") {
		t.Error(line)
	}
	delete(h, "timezone")
	if got := h.serverClock().loginTime("Dec 31 23:00:00"); !strings.Contains(got, "原时间") {
		t.Error("缺失时区时不应使用客户端时区")
	}
}

func TestLoginHistorySources(t *testing.T) {
	h, err := parseHistory(loginOutput)
	if err != nil {
		t.Fatal(err)
	}
	l := h.loginHistory()
	if l.Source != "systemd journal" || len(l.Attempts) != 2 || l.Attempts[0].Result != "accepted" || l.Attempts[1].Time != "2026-12-17 00:25:16" {
		t.Fatalf("登录记录异常 %+v", l)
	}
	h["access"], h["source"] = []string{"denied"}, []string{"file"}
	h["auth"] = []string{"Dec 16 23:28:19 host sshd[9]: Invalid user x from 192.0.2.123 port 1234"}
	l = h.loginHistory()
	if l.Source != "/var/log/auth.log" || len(l.Attempts) != 1 || l.Attempts[0].Time != "2026-12-16 23:28:19（推算）" {
		t.Fatalf("auth.log 读取异常 %+v", l)
	}
}

func TestHistoryPartialAndUnavailable(t *testing.T) {
	for _, raw := range []string{"", "YQ-HISTORY\naccess ok\n", "YQ-HISTORY\naccess fake\nYQ-END"} {
		if _, err := parseHistory(raw); !errors.Is(err, errHistoryUnsupported) {
			t.Fatalf("未拒绝不完整输出 %q", raw)
		}
	}
	h, err := parseHistory("YQ-HISTORY\naccess denied\nbootTime 2026-12-17 00:02:00\nmissingUpgrades yes\nYQ-END\n")
	if err != nil {
		t.Fatal(err)
	}
	if b := h.bootHistory(); b.BootTime == "" || !strings.Contains(b.Sections[2].Notice, "权限") || !strings.Contains(b.Sections[5].Notice, "无权") {
		t.Errorf("无日志权限时应仍可查看开机时间 %+v", b)
	}
	if l := h.loginHistory(); len(l.Attempts) != 0 || !strings.Contains(l.Notice, "权限") {
		t.Errorf("未提示权限不足 %+v", l)
	}
	h["access"] = []string{"ok"}
	if l := h.loginHistory(); !strings.Contains(l.Notice, "未找到可识别") || strings.Contains(l.Notice, "权限") {
		t.Errorf("未区分无记录和无权限 %+v", l)
	}
}
