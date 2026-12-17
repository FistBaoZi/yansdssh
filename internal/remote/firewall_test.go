package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const statusFixture = `YQ-UFW
peer ::ffff:192.0.2.10 32567 192.0.2.20 2222
local 192.0.2.21
status Status: active
status
status To                         Action      From
status --                         ------      ----
status Anywhere                   DENY        192.0.2.9   # yansdssh-block
status Anywhere                   DENY        192.0.2.8   # yansdssh-block-other
status 22/tcp                     ALLOW       Anywhere
status Anywhere                   DENY        192.0.2.7
status 22                         DENY        192.0.2.6   # yansdssh-block
status Anywhere on eth0           DENY        192.0.2.5
status Anywhere                   DENY OUT    192.0.2.4
status Anywhere                   DENY FWD    192.0.2.3
status Anywhere                   DENY        192.0.2.0/24
status Anywhere (v6)              DENY        2001:db8::9     # yansdssh-block
YQ-END
`

func TestUFWPlan(t *testing.T) {
	s, err := parseFirewall(statusFixture)
	if err != nil || !s.Active || s.ClientIP != "192.0.2.10" || !slices.Equal(s.Rules, []FirewallRule{
		{"192.0.2.9", true, false}, {"192.0.2.8", false, false}, {"192.0.2.7", false, true}, {"2001:db8::9", true, false},
	}) {
		t.Fatalf("status %+v %v", s, err)
	}
	for _, v := range []string{"127.0.0.1", "::1", "::", "169.254.2.3", "ff02::2", "0.0.0.0", "::ffff:192.0.2.10", "192.0.2.21", "192.0.2.20", "::ffff:192.0.2.1%foo", "192.0.2.9/24", "192.0.2.2\n192.0.2.1", "-n", "2001:db8::1;exit"} {
		if _, err := s.plan([]string{v}, true); err == nil {
			t.Errorf("accepted %s", v)
		}
	}
	if _, err := s.plan([]string{"192.0.2.8"}, false); err == nil {
		t.Fatal("must not delete someone else's rule")
	}
	todo, err := s.plan([]string{"192.0.2.8", "192.0.2.9", "192.0.2.10", "192.0.2.20", "2001:DB8::3", "2001:db8::3", "192.0.2.6"}, true)
	if err != nil || !slices.Equal(todo, []string{"2001:db8::3", "192.0.2.6"}) {
		t.Fatal(todo, err)
	}
	for _, broken := range []string{"denied", "missing", "status Status: inactive", "status Status: active", "status invalid"} {
		st, err := parseFirewall("YQ-UFW\n" + broken + "\nYQ-END\n")
		if err != nil || st.Notice == "" {
			t.Fatal(st, err)
		}
		if _, err = st.plan([]string{"192.0.2.9"}, true); err == nil {
			t.Fatal(broken)
		}
	}
	if _, err := parseFirewall(strings.TrimSuffix(statusFixture, "YQ-END\n")); err == nil {
		t.Fatal("incomplete status")
	}
}

type testUFW struct {
	snapshots []string
	sent      []string
}

func (f *testUFW) FirewallStatus(context.Context) (FirewallState, error) {
	raw := f.snapshots[0]
	f.snapshots = f.snapshots[1:]
	return parseFirewall(raw)
}
func (f *testUFW) firewallExec(_ context.Context, input string) (string, error) {
	f.sent = append(f.sent, input)
	return "YQ-END\n", nil
}

func TestUFWRecheck(t *testing.T) {
	after := strings.Replace(statusFixture, "status To", "status Anywhere DENY 192.0.2.1 # yansdssh-block\nstatus To", 1)
	f := &testUFW{snapshots: []string{statusFixture, after, after, statusFixture, statusFixture, statusFixture}}
	state, msg, err := changeFirewall(t.Context(), f, []string{"192.0.2.10", "192.0.2.1", "192.0.2.8", "2001:db8::1"}, true)
	if !slices.Equal(state.NewlyBlocked, []string{"192.0.2.1"}) {
		t.Fatalf("only newly verified rules should be saved locally: %v", state.NewlyBlocked)
	}
	if err != nil || !strings.Contains(msg, "未确认") || !strings.Contains(msg, "2001:db8::1") || f.sent[0] != "block\n192.0.2.1\n2001:db8::1\n" {
		t.Fatal(msg, err, f.sent)
	}
	_, _, err = changeFirewall(t.Context(), f, []string{"192.0.2.1"}, false)
	if err != nil || f.sent[1] != "unblock\n192.0.2.1\n" {
		t.Fatal(err, f.sent)
	}
	_, _, err = changeFirewall(t.Context(), f, []string{"192.0.2.1"}, true)
	if err == nil {
		t.Fatal("successful command without rule was accepted")
	}
}

// Replace the entire privilege wrapper before running the shell in a temporary
// directory. This never calls sudo or interacts with a real firewall.
func TestUFWCommands(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if runtime.GOOS == "windows" {
		bash = filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
		_, err = os.Stat(bash)
	}
	if err != nil {
		t.Skip("requires bash")
	}
	const fixture = `
 SSH_CONNECTION="192.0.2.1 1234 192.0.2.2 22"
 ip() { echo "2: eth0 inet 192.0.2.3/24 scope global eth0"; }
 fw(){
  if [ "$1" = status ];then
    echo "Status: active"
    echo "Anywhere (v6) DENY 2001:db8::1 # yansdssh-block"
    echo "Anywhere DENY 192.0.2.6 # manual"
  else
    echo "$*" >> calls
  fi
 }
`
	dir := t.TempDir()
	run := func(script, input string) (string, error) {
		if !strings.HasPrefix(script, ufwPrelude) {
			t.Fatal("unexpected command")
		}
		body := strings.TrimSuffix(strings.TrimPrefix(script, ufwPrelude), "'")
		body = strings.ReplaceAll(body, "[ ! -x /usr/sbin/ufw ]", "false")
		if strings.Contains(body, "/usr/sbin/ufw") || strings.Contains(body, "sudo") {
			t.Fatal("unsafe test stub")
		}
		cmd := exec.CommandContext(t.Context(), bash, "--norc", "--noprofile", "-c", fixture+body)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	raw, err := run(ufwRead, "")
	if err != nil {
		t.Fatal(err, raw)
	}
	state, err := parseFirewall(raw)
	if err != nil || !state.Active || !slices.Contains(state.ProtectedIPs, "192.0.2.3") {
		t.Fatal(state, err, raw)
	}
	for _, input := range []string{"block\n192.0.2.7\n2001:db8::9\n", "unblock\n2001:db8::1\n"} {
		if out, err := run(ufwWrite, input); err != nil || strings.TrimSpace(out) != "YQ-END" {
			t.Fatal(out, err)
		}
	}
	if _, err := run(ufwWrite, "unblock\n192.0.2.6\n"); err == nil {
		t.Fatal("external rule deleted")
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || strings.ReplaceAll(string(calls), "\r", "") != `prepend deny in from 192.0.2.7 to any comment yansdssh-block
prepend deny in from 2001:db8::9 to any comment yansdssh-block
delete deny in from 2001:db8::1 to any comment yansdssh-block
` {
		t.Fatal(err, string(calls))
	}
}
