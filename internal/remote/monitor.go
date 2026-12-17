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
read -r first < /proc/stat || exit 1
sleep 1 || exit 1
read -r second < /proc/stat || exit 1
printf "YQ-CPU\n%s\n%s\nYQ-MEM\n" "$first" "$second"
cat /proc/meminfo || exit 1
printf "YQ-DF\n"
df -Pk -l 2>/dev/null || df -Pk / 2>/dev/null || :
printf "YQ-END\n"
'`

const monitorMaxBytes = 128 << 10

type Usage struct {
	Used  int64 `json:"used"`
	Total int64 `json:"total"`
}

type Disk struct {
	Mount string `json:"mount"`
	Usage
}

type Metrics struct {
	Session string  `json:"session"`
	CPU     float64 `json:"cpu"`
	Memory  Usage   `json:"memory"`
	Disks   []Disk  `json:"disks"`
}

var (
	errMetricsUnsupported = errors.New("无法读取监控数据。请确认服务器运行 Linux，允许独立执行命令并可读取 /proc。")
	errMetricsOverflow    = errors.New("监控数据超出大小限制，请检查服务器挂载数量")
	// NewSession cannot be interrupted without closing the shared SSH transport.
	// Keep one slot per connection until even a delayed channel open exits.
	monitoring sync.Map
)

type monitorWriter struct {
	out    bytes.Buffer
	cancel context.CancelCauseFunc
}

func (w *monitorWriter) Write(p []byte) (int, error) {
	if len(p) > monitorMaxBytes-w.out.Len() {
		w.cancel(errMetricsOverflow)
		return 0, errMetricsOverflow
	}
	return w.out.Write(p)
}

type monitorReply struct {
	data Metrics
	err  error
}

func (c *Client) Monitor(parent context.Context) (Metrics, error) {
	if c.closed() || parent.Err() != nil {
		return Metrics{}, errClosed
	}
	if _, busy := monitoring.LoadOrStore(c, struct{}{}); busy {
		return Metrics{}, errors.New("上次监控采样尚未结束，请稍后刷新")
	}
	timeout, stop := context.WithTimeout(parent, 8*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(timeout)
	defer cancel(nil)
	done := make(chan monitorReply, 1)
	go func() {
		data, err := c.sampleMetrics(ctx, cancel)
		monitoring.Delete(c)
		done <- monitorReply{data, err}
	}()
	var reply monitorReply
	select {
	case <-c.done:
		return Metrics{}, errClosed
	case <-ctx.Done():
	case reply = <-done:
	}
	switch context.Cause(ctx) {
	case nil:
		return reply.data, reply.err
	case context.DeadlineExceeded:
		return Metrics{}, errors.New("监控采样超时，请稍后刷新")
	case errMetricsOverflow:
		return Metrics{}, errMetricsOverflow
	default:
		return Metrics{}, errClosed
	}
}

func (c *Client) sampleMetrics(ctx context.Context, cancel context.CancelCauseFunc) (Metrics, error) {
	channel, err := c.conn.NewSession()
	if err != nil {
		return Metrics{}, errors.New("无法打开监控通道，请检查服务器的会话数量限制")
	}
	// Only close this exec channel, never the terminal or SFTP transport.
	stop := context.AfterFunc(ctx, func() { channel.Close() })
	defer func() {
		if stop() {
			channel.Close()
		}
	}()
	if ctx.Err() != nil {
		return Metrics{}, errClosed
	}
	out := &monitorWriter{cancel: cancel}
	channel.Stdout = out
	channel.Stderr = &monitorWriter{cancel: cancel}
	if err := channel.Run(monitorCommand); err != nil {
		return Metrics{}, errMetricsUnsupported
	}
	return parseMetrics(out.out.String())
}

func parseMetrics(output string) (Metrics, error) {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	_, raw, ok := strings.Cut(output, "YQ-CPU\n")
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
	return Metrics{CPU: usage, Memory: memory, Disks: diskUsage(disk)}, nil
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
