package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// BlockIPSource accepts one host address only. Never send raw form or log
// contents to UFW, including CIDRs, interface scopes or command options.
func BlockIPSource(input string) (string, error) {
	ip, err := netip.ParseAddr(input)
	if ip.Zone() != "" {
		return "", errors.New("不支持带接口名的 IP")
	}
	ip = ip.Unmap()
	if err != nil || !ip.IsGlobalUnicast() || ip.Is4() && ip.As4()[0] == 0 {
		return "", errors.New("请输入单个有效的 IPv4 或 IPv6 单播地址，不支持网段、回环或链路本地地址")
	}
	return ip.String(), nil
}

type FirewallRule struct {
	Source   string `json:"source"`
	Managed  bool   `json:"managed"`
	Shadowed bool   `json:"shadowed"`
}

type FirewallState struct {
	Active       bool           `json:"active"`
	Notice       string         `json:"notice"`
	ClientIP     string         `json:"clientIP"`
	ServerIP     string         `json:"serverIP"`
	ProtectedIPs []string       `json:"protectedIPs"`
	Rules        []FirewallRule `json:"rules"`
	Lines        []string       `json:"lines"`
	// Only populated by a write, after checking the resulting UFW rules.
	NewlyBlocked []string `json:"-"`
}

// The only variable data is a list of canonical single addresses on stdin.
// Use sudo only for UFW itself, without an interactive password prompt.
const ufwMarker = "yansdssh-block"

var errFirewallOverflow = errors.New("UFW 输出超过 4 MiB，无法完整核对规则")

const ufwPrelude = `bash -c '
export LC_ALL=C PATH=/usr/sbin:/usr/bin:/sbin:/bin
fw() {
  if [ "$EUID" = 0 ]; then /usr/sbin/ufw "$@"
  else /usr/bin/sudo -n /usr/sbin/ufw "$@"; fi
}
`
const ufwRead = ufwPrelude + `
echo YQ-UFW
printf "peer %s\n" "$SSH_CONNECTION"
ip -o addr show 2>/dev/null | while read -r n dev family addr rest; do
  case "$family" in inet|inet6) printf "local %s\n" "${addr%/*}" ;; esac
done
if [ ! -x /usr/sbin/ufw ]; then
  echo missing
elif status=$(fw status 2>/dev/null); then
  printf "%s\n" "$status" | sed "s/^/status /"
else
  echo denied
fi
echo YQ-END
'`

const ufwWrite = ufwPrelude + `
read -r mode
status=$(fw status </dev/null 2>/dev/null) || exit 1
case "$status" in "Status: active"*) ;; *) exit 1 ;; esac
case "$mode" in
  block)
    while read -r addr; do
      fw prepend deny in from "$addr" to any comment ` + ufwMarker + ` </dev/null >/dev/null 2>&1 || echo "failed $addr"
    done
    ;;
  unblock)
    read -r addr
    # UFW can ignore comments when matching deletes. Check the rule again
    # immediately before deletion, including its owner, direction and scope.
    found=0
    while read -r dest action ip hash owner; do
      if [ "$dest" = Anywhere ] && [ "$action" = DENY ] && [ "$ip" = "$addr" ] && [ "$hash" = "#" ] && [ "$owner" = ` + ufwMarker + ` ]; then
        ((found++))
      fi
    done < <(printf "%s\n" "$status" | sed "s/ (v6)//g")
    [ "$found" = 1 ] || exit 1
    fw delete deny in from "$addr" to any comment ` + ufwMarker + ` </dev/null >/dev/null 2>&1 || echo "failed $addr"
    ;;
  *) exit 1 ;;
esac
echo YQ-END
'`

func (s *FirewallState) protect(value string) string {
	ip, err := netip.ParseAddr(value)
	if err != nil {
		return ""
	}
	source := ip.WithZone("").Unmap().String()
	if !slices.Contains(s.ProtectedIPs, source) {
		s.ProtectedIPs = append(s.ProtectedIPs, source)
	}
	return source
}

func parseFirewall(raw string) (FirewallState, error) {
	s := FirewallState{Rules: []FirewallRule{}, ProtectedIPs: []string{}, Lines: []string{}}
	_, body, ok := strings.Cut(strings.ReplaceAll(raw, "\r\n", "\n"), "YQ-UFW\n")
	body, done := strings.CutSuffix(strings.TrimSpace(body), "\nYQ-END")
	if !ok || !done {
		return s, errors.New("未完整读取 UFW 状态，请刷新后重试")
	}
	for line := range strings.SplitSeq(body, "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "peer":
			f := strings.Fields(value)
			if len(f) == 4 && isPort(f[1]) && isPort(f[3]) {
				s.ClientIP, s.ServerIP = s.protect(f[0]), s.protect(f[2])
			}
		case "local":
			s.protect(value)
		case "missing":
			s.Notice = "服务器未安装 UFW。"
		case "denied":
			s.Notice = "无法读取 UFW，请使用 root 或具备 UFW 免密 sudo 权限的账号，并检查防火墙状态。"
		case "status":
			s.Lines = append(s.Lines, strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					return ' '
				}
				return r
			}, value))
		}
	}
	if s.Notice != "" {
		return s, nil
	}
	if len(s.Lines) == 0 || strings.TrimSpace(s.Lines[0]) != "Status: active" {
		s.Notice = "无法识别 UFW 状态，已禁用写入。"
		if len(s.Lines) > 0 && strings.TrimSpace(s.Lines[0]) == "Status: inactive" {
			s.Notice = "UFW 未启用，请在服务器上确认放行 SSH 并启用 UFW 后刷新。"
		}
		return s, nil
	}
	s.Active = true
	if s.ClientIP == "" || s.ServerIP == "" {
		s.Notice = "无法确定当前 SSH 连接地址，为避免误封已禁用写入。"
	}
	s.Rules = parseFirewallRules(s.Lines[1:])
	return s, nil
}

func isPort(value string) bool {
	n, err := strconv.ParseUint(value, 10, 16)
	return err == nil && n > 0
}

// UFW's plain status uses "Anywhere [ (v6) ] DENY <source>".
// Never claim a per-port, per-interface, forwarded or outbound rule as ours.
func parseFirewallRules(lines []string) []FirewallRule {
	rules := []FirewallRule{}
	index := map[string]int{}
	var allows []netip.Prefix
	for _, line := range lines {
		body, comment, _ := strings.Cut(line, "#")
		v6 := strings.Contains(body, "(v6)")
		f := strings.Fields(strings.ReplaceAll(body, "(v6)", ""))
		if len(f) < 3 {
			continue
		}
		if i := slices.IndexFunc(f, func(v string) bool { return v == "ALLOW" || v == "LIMIT" }); i >= 0 && i+1 < len(f) {
			src := f[i+1]
			if src == "OUT" || src == "FWD" {
				continue
			}
			if src == "IN" && i+2 < len(f) {
				src = f[i+2]
			}
			if src == "Anywhere" {
				src = "0.0.0.0/0"
				if v6 {
					src = "::/0"
				}
			}
			if p, err := netip.ParsePrefix(src); err == nil {
				allows = append(allows, p)
			} else if ip, err := netip.ParseAddr(src); err == nil {
				allows = append(allows, netip.PrefixFrom(ip, ip.BitLen()))
			}
			continue
		}
		if f[0] != "Anywhere" || (f[1] != "DENY" && f[1] != "REJECT") || !(len(f) == 3 || len(f) == 4 && f[2] == "IN") {
			continue
		}
		src, err := BlockIPSource(f[len(f)-1])
		if err != nil {
			continue
		}
		if i, ok := index[src]; ok {
			rules[i].Managed = false
			continue
		}
		ip := netip.MustParseAddr(src)
		r := FirewallRule{Source: src, Managed: f[1] == "DENY" && strings.TrimSpace(comment) == ufwMarker}
		r.Shadowed = slices.ContainsFunc(allows, func(p netip.Prefix) bool { return p.Contains(ip) })
		index[src] = len(rules)
		rules = append(rules, r)
	}
	return rules
}

// Use a fresh snapshot for every action. No access to the local vault here.
func (c *Client) FirewallStatus(ctx context.Context) (FirewallState, error) {
	raw, err := c.firewallExec(ctx, "")
	if err != nil {
		return FirewallState{}, err
	}
	s, err := parseFirewall(raw)
	for _, endpoint := range []net.Addr{c.conn.RemoteAddr(), c.conn.LocalAddr()} {
		if tcp, ok := endpoint.(*net.TCPAddr); ok {
			s.protect(tcp.IP.String())
		}
	}
	return s, err
}

func (c *Client) firewallExec(ctx context.Context, input string) (string, error) {
	if input == "" {
		return c.execReport(ctx, ufwRead, "", "UFW 查询", 20*time.Second)
	}
	return c.execReport(ctx, ufwWrite, input, "UFW 修改", 2*time.Minute)
}

func (s FirewallState) bySource() map[string]FirewallRule {
	m := make(map[string]FirewallRule, len(s.Rules))
	for _, r := range s.Rules {
		m[r.Source] = r
	}
	return m
}

// Only the freshly read server state determines whether an address can be
// changed. The caller selects one removal or one or more additions.
func (s FirewallState) plan(sources []string, block bool) ([]string, error) {
	if !s.Active || s.ClientIP == "" || s.ServerIP == "" {
		if s.Notice != "" {
			return nil, errors.New(s.Notice)
		}
		return nil, errors.New("无法核实防火墙状态或 SSH 连接地址，已停止操作")
	}
	if len(sources) == 0 || !block && len(sources) != 1 {
		return nil, errors.New("无效的 UFW 请求")
	}
	known := s.bySource()
	var todo []string
	for _, input := range sources {
		ip, err := BlockIPSource(input)
		if err != nil {
			return nil, err
		}
		rule, exists := known[ip]
		if !block {
			if !rule.Managed {
				return nil, errors.New("只能解除烟神殿SSH 创建的全部端口封禁，请刷新规则")
			}
		} else {
			if ip == s.ClientIP || ip == s.ServerIP || slices.Contains(s.ProtectedIPs, ip) {
				if len(sources) == 1 {
					return nil, errors.New("当前 SSH 连接或服务器自身地址受保护，不能拉黑")
				}
				continue
			}
			if exists {
				continue
			}
		}
		todo = append(todo, ip)
		known[ip] = FirewallRule{Source: ip}
	}
	return todo, nil
}

type firewallConnection interface {
	FirewallStatus(context.Context) (FirewallState, error)
	firewallExec(context.Context, string) (string, error)
}

func (c *Client) ChangeFirewall(ctx context.Context, sources []string, block bool) (FirewallState, string, error) {
	return changeFirewall(ctx, c, sources, block)
}

func changeFirewall(ctx context.Context, host firewallConnection, sources []string, block bool) (FirewallState, string, error) {
	state, err := host.FirewallStatus(ctx)
	if err != nil {
		return state, "", err
	}
	todo, err := state.plan(sources, block)
	if err != nil {
		return state, "", err
	}
	if len(todo) == 0 {
		return state, "没有需要新增的规则，已跳过现有规则和受保护的地址。", nil
	}
	mode := "block"
	if !block {
		mode = "unblock"
	}
	var writeErr error
	for chunk := range slices.Chunk(todo, 64) {
		if ctx.Err() != nil {
			return state, "", errClosed
		}
		var output string
		output, writeErr = host.firewallExec(ctx, mode+"\n"+strings.Join(chunk, "\n")+"\n")
		if writeErr != nil || !strings.HasSuffix(strings.TrimSpace(output), "YQ-END") {
			writeErr = errors.New("UFW 操作中断，部分规则可能已写入")
			break
		}
	}
	after, err := host.FirewallStatus(ctx)
	if err != nil || !after.Active {
		return after, "", errors.New("无法复核 UFW，操作可能已部分生效，请刷新规则再重试")
	}
	rules := after.bySource()
	if !block {
		if _, exists := rules[todo[0]]; exists || writeErr != nil {
			return after, "", errors.New("未确认解除封禁，请刷新并检查 UFW 权限和规则")
		}
		return after, "已解除当前服务器对 " + todo[0] + " 的封禁。本机封禁库保持不变。", nil
	}
	var failed []string
	for _, ip := range todo {
		if r := rules[ip]; !r.Managed || r.Shadowed {
			failed = append(failed, ip)
		} else {
			after.NewlyBlocked = append(after.NewlyBlocked, ip)
		}
	}
	if len(failed) == len(todo) {
		if writeErr != nil {
			return after, "", writeErr
		}
		return after, "", errors.New("未确认新增封禁，请刷新并检查 UFW 写入权限、规则顺序和 IPv6 设置")
	}
	msg := fmt.Sprintf("已封禁 %d 个 IP，跳过 %d 个。", len(todo)-len(failed), len(sources)-len(todo))
	if len(failed) > 0 {
		msg += fmt.Sprintf("有 %d 个未确认，请检查 UFW 权限、规则顺序和 IPv6 设置。", len(failed))
		msg += strings.Join(failed[:min(3, len(failed))], "、")
	}
	return after, msg, nil
}
