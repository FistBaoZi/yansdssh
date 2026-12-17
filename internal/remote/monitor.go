package remote

import (
	"bytes"
	"context"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The SSH exec channel receives this fixed literal. The account, hostname,
// mount points and all other remote data are never interpolated as shell text.
const monitorCommand = `sh -c '
LC_ALL=C
export LC_ALL
net_sample() {
  read -r stamp rest < /proc/uptime || stamp=-
  printf "%s\n" "$stamp"
  count=0
  while IFS=" :" read -r dev rx packets errors dropped fifo frame compressed multicast tx rest; do
    case "$rx" in ""|*[!0-9]*) continue ;; esac
    count=$((count+1))
    [ "$count" -le 512 ] || return 1
    printf "%s %s %s\n" "$dev" "$rx" "$tx"
  done < /proc/net/dev
}
read -r first < /proc/stat || exit 1
before=$(net_sample 2>/dev/null) || before=
sleep 1 || exit 1
read -r second < /proc/stat || exit 1
after=$(net_sample 2>/dev/null) || after=
printf "YQ-NET\n%s\nYQ-NET\n%s\n" "$before" "$after"
printf "YQ-CPU\n%s\n%s\nYQ-MEM\n" "$first" "$second"
cat /proc/meminfo || exit 1
printf "YQ-DF\n"
df -Pk -l 2>/dev/null || df -Pk / 2>/dev/null || :
printf "YQ-END\n"
'`

const (
	monitorMaxBytes = 128 << 10
	historyMaxBytes = 512 << 10
)

type Usage struct {
	Used  int64 `json:"used"`
	Total int64 `json:"total"`
}

type Disk struct {
	Mount string `json:"mount"`
	Usage
}

// NetworkRate is measured in bytes per second from the server's perspective.
type NetworkRate struct {
	Upload   float64 `json:"upload"`
	Download float64 `json:"download"`
}

type Metrics struct {
	Session string       `json:"session"`
	CPU     float64      `json:"cpu"`
	Memory  Usage        `json:"memory"`
	Disks   []Disk       `json:"disks"`
	Network *NetworkRate `json:"network"`
}

var (
	errMetricsUnsupported = errors.New("无法读取监控数据。请确认服务器运行 Linux，允许独立执行命令并可读取 /proc。")
	errMetricsOverflow    = errors.New("监控数据超出大小限制，请检查服务器挂载数量")
	errHistoryUnsupported = errors.New("无法读取服务器日志。请确认服务器运行 Linux，允许独立执行命令并有日志读取权限。")
	errHistoryOverflow    = errors.New("服务器日志超出大小限制")
	// NewSession cannot be interrupted without closing the shared SSH transport.
	// Keep a slot per command and connection until even a delayed open exits.
	monitoring sync.Map
)

type monitorWriter struct {
	out      bytes.Buffer
	cancel   context.CancelCauseFunc
	history  bool
	firewall bool
}

func (w *monitorWriter) Write(p []byte) (int, error) {
	limit, overflow := monitorMaxBytes, errMetricsOverflow
	if w.history {
		limit, overflow = historyMaxBytes, errHistoryOverflow
	}
	if w.firewall {
		limit, overflow = 4<<20, errFirewallOverflow
	}
	if len(p) > limit-w.out.Len() {
		w.cancel(overflow)
		return 0, overflow
	}
	return w.out.Write(p)
}

type monitorReply struct {
	data string
	err  error
}

func (c *Client) Monitor(parent context.Context) (Metrics, error) {
	out, err := c.readMonitor(parent, monitorCommand)
	if err != nil {
		return Metrics{}, err
	}
	return parseMetrics(out)
}

func (c *Client) readMonitor(parent context.Context, command string) (string, error) {
	var operation string
	var duration time.Duration
	switch command {
	case monitorCommand:
		operation, duration = "监控采样", 8*time.Second
	case bootHistoryCommand, loginHistoryCommand:
		operation, duration = "日志读取", 15*time.Second
	default:
		return "", errors.New("不支持的监控请求")
	}
	return c.execReport(parent, command, "", operation, duration)
}

func (c *Client) execReport(parent context.Context, command, input, operation string, duration time.Duration) (string, error) {
	if c.closed() || parent.Err() != nil {
		return "", errClosed
	}
	slot := struct {
		client  *Client
		command string
	}{c, command}
	if _, busy := monitoring.LoadOrStore(slot, struct{}{}); busy {
		return "", errors.New("上次" + operation + "尚未结束，请稍后刷新")
	}
	timeout, stop := context.WithTimeout(parent, duration)
	defer stop()
	ctx, cancel := context.WithCancelCause(timeout)
	defer cancel(nil)
	done := make(chan monitorReply, 1)
	go func() {
		data, err := c.runMonitor(ctx, cancel, command, input)
		monitoring.Delete(slot)
		done <- monitorReply{data, err}
	}()
	var reply monitorReply
	select {
	case <-c.done:
		return "", errClosed
	case <-ctx.Done():
	case reply = <-done:
	}
	switch cause := context.Cause(ctx); cause {
	case nil:
		return reply.data, reply.err
	case context.DeadlineExceeded:
		return "", errors.New(operation + "超时，请稍后刷新")
	case errMetricsOverflow, errHistoryOverflow, errFirewallOverflow:
		return "", cause
	default:
		return "", errClosed
	}
}

func (c *Client) runMonitor(ctx context.Context, cancel context.CancelCauseFunc, command, input string) (string, error) {
	channel, err := c.conn.NewSession()
	if err != nil {
		return "", errors.New("无法打开监控通道，请检查服务器的会话数量限制")
	}
	// Only close this exec channel, never the terminal or SFTP transport.
	stop := context.AfterFunc(ctx, func() { channel.Close() })
	defer func() {
		if stop() {
			channel.Close()
		}
	}()
	if ctx.Err() != nil {
		return "", errClosed
	}
	history := command != monitorCommand
	firewall := command == ufwRead || command == ufwWrite
	if command == ufwWrite {
		channel.Stdin = strings.NewReader(input)
	}
	out := &monitorWriter{cancel: cancel, history: history, firewall: firewall}
	channel.Stdout = out
	channel.Stderr = &monitorWriter{cancel: cancel, history: history, firewall: firewall}
	if err := channel.Run(command); err != nil {
		if firewall {
			return "", errors.New("无法执行 UFW 命令，请检查 SSH 命令执行权限并刷新规则")
		}
		if history {
			return "", errHistoryUnsupported
		}
		return "", errMetricsUnsupported
	}
	return out.out.String(), nil
}

func parseMetrics(output string) (Metrics, error) {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	prefix, raw, ok := strings.Cut(output, "YQ-CPU\n")
	if !ok {
		return Metrics{}, errMetricsUnsupported
	}
	cpu, remaining, ok := strings.Cut(raw, "\nYQ-MEM\n")
	if !ok {
		return Metrics{}, errMetricsUnsupported
	}
	mem, remaining, ok := strings.Cut(remaining, "\nYQ-DF\n")
	if !ok {
		return Metrics{}, errMetricsUnsupported
	}
	disk, _, ok := strings.Cut(remaining, "YQ-END\n")
	if !ok {
		return Metrics{}, errMetricsUnsupported
	}
	usage, valid := cpuUsage(cpu)
	memory, good := memoryUsage(mem)
	if !valid || !good {
		return Metrics{}, errMetricsUnsupported
	}
	return Metrics{CPU: usage, Memory: memory, Disks: diskUsage(disk), Network: networkRate(prefix)}, nil
}

func networkRate(prefix string) *NetworkRate {
	_, samples, _ := strings.Cut(prefix, "YQ-NET\n")
	left, right, ok := strings.Cut(samples, "YQ-NET\n")
	if !ok {
		return nil
	}
	start, first, _ := strings.Cut(left, "\n")
	end, second, _ := strings.Cut(right, "\n")
	// Fall back to the fixed sleep only if uptime is inaccessible.
	seconds := 1.0
	if start != "-" || end != "-" {
		a, e1 := strconv.ParseFloat(start, 64)
		b, e2 := strconv.ParseFloat(end, 64)
		seconds = b - a
		if e1 != nil || e2 != nil || a < 0 || !(seconds >= 0.01 && seconds <= 8) {
			return nil
		}
	}
	type counters struct{ rx, tx uint64 }
	before := make(map[string]counters)
	var rate *NetworkRate
	for i, sample := range []string{first, second} {
		for line := range strings.SplitSeq(sample, "\n") {
			f := strings.Fields(line)
			if len(f) != 3 || f[0] == "lo" {
				continue
			}
			rx, e1 := strconv.ParseUint(f[1], 10, 64)
			tx, e2 := strconv.ParseUint(f[2], 10, 64)
			if e1 != nil || e2 != nil {
				continue
			}
			if i == 0 {
				before[f[0]] = counters{rx, tx}
				continue
			}
			prev, found := before[f[0]]
			if !found || rx < prev.rx || tx < prev.tx {
				continue
			}
			delete(before, f[0])
			if rate == nil {
				rate = &NetworkRate{}
			}
			rate.Upload += float64(tx-prev.tx) / seconds
			rate.Download += float64(rx-prev.rx) / seconds
		}
	}
	return rate
}

func cpuUsage(input string) (float64, bool) {
	a, b, ok := strings.Cut(input, "\n")
	left, right := strings.Fields(a), strings.Fields(b)
	if !ok || len(left) < 5 || len(left) != len(right) || left[0] != "cpu" || right[0] != "cpu" {
		return 0, false
	}
	var total, idle float64
	// guest and guest_nice are already included in user and nice.
	for i := 1; i < min(9, len(left)); i++ {
		before, e1 := strconv.ParseUint(left[i], 10, 64)
		after, e2 := strconv.ParseUint(right[i], 10, 64)
		if e1 != nil || e2 != nil {
			return 0, false
		}
		if after < before {
			// Linux explicitly permits iowait to decrease.
			if i == 5 {
				continue
			}
			return 0, false
		}
		ticks := float64(after - before)
		total += ticks
		if i == 4 || i == 5 {
			idle += ticks
		}
	}
	if total == 0 {
		return 0, false
	}
	return (total - idle) * 100 / total, true
}

// /proc/meminfo and df -k both expose KiB.
func kib(value string) (int64, bool) {
	n, err := strconv.ParseUint(value, 10, 53)
	if err != nil || n > math.MaxInt64/1024 {
		return 0, false
	}
	return int64(n) * 1024, true
}

func memoryUsage(input string) (Usage, bool) {
	var total, available int64
	var haveAvailable bool
	for line := range strings.SplitSeq(input, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total, _ = kib(f[1])
		case "MemAvailable:":
			available, haveAvailable = kib(f[1])
		}
	}
	if !haveAvailable || total <= 0 || available > total {
		return Usage{}, false
	}
	return Usage{Used: total - available, Total: total}, true
}

var diskLine = regexp.MustCompile(`^(.+?)\s+(\d+)\s+(\d+)\s+-?\d+\s+\d+%\s+(/.*)$`)

func diskUsage(input string) []Disk {
	disks := []Disk{}
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(input, "\n") {
		match := diskLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		device, mount := match[1], match[4]
		if mount != "/" && (device == "tmpfs" || device == "devtmpfs" || device == "shm" || strings.HasPrefix(device, "/dev/loop")) {
			continue
		}
		if seen[mount] || !utf8.ValidString(mount) || strings.IndexFunc(mount, unicode.IsControl) >= 0 {
			continue
		}
		total, ok := kib(match[2])
		used, good := kib(match[3])
		if !ok || !good || total == 0 || used > total {
			continue
		}
		disks = append(disks, Disk{Mount: mount, Usage: Usage{Used: used, Total: total}})
		seen[mount] = true
	}
	slices.SortFunc(disks, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return disks
}
