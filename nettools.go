package main

// Network diagnostics used by the small network-tools panel.  These helpers
// deliberately use the operating system's ping command and Go's TCP dialer so
// they work on a stock Windows build without requiring administrator rights or
// an additional native dependency.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PingReply struct {
	Sequence int     `json:"sequence"`
	Success  bool    `json:"success"`
	Latency  float64 `json:"latency"`
	Message  string  `json:"message"`
}

type PingResult struct {
	Host           string      `json:"host"`
	Address        string      `json:"address"`
	Sent           int         `json:"sent"`
	Received       int         `json:"received"`
	Loss           float64     `json:"loss"`
	MinLatency     float64     `json:"minLatency"`
	AverageLatency float64     `json:"averageLatency"`
	MaxLatency     float64     `json:"maxLatency"`
	Replies        []PingReply `json:"replies"`
	Output         string      `json:"output"`
}

type PortResult struct {
	Port    int     `json:"port"`
	Open    bool    `json:"open"`
	Service string  `json:"service"`
	Latency float64 `json:"latency"`
	Error   string  `json:"error,omitempty"`
}

type PortScanResult struct {
	Host      string       `json:"host"`
	Ports     []PortResult `json:"ports"`
	Duration  float64      `json:"duration"`
	OpenCount int          `json:"openCount"`
}

var commonPortServices = map[int]string{
	21: "FTP", 22: "SSH", 23: "Telnet", 25: "SMTP", 53: "DNS", 80: "HTTP",
	110: "POP3", 143: "IMAP", 443: "HTTPS", 445: "SMB", 587: "SMTP",
	3306: "MySQL", 3389: "RDP", 5432: "PostgreSQL", 6379: "Redis", 8080: "HTTP-alt",
}

var pingLatencyPattern = regexp.MustCompile(`(?i)(?:time|时间)\s*[=<]\s*([0-9]+(?:\.[0-9]+)?)\s*(?:ms|毫秒)?`)

// NetworkPing sends count one-shot pings. timeoutMs is the timeout for each
// packet. The raw command output is retained so users can inspect diagnostics
// when the host does not answer.
func (a *App) NetworkPing(host string, count, timeoutMs int) (PingResult, error) {
	host = strings.TrimSpace(host)
	host = normalizeNetworkHost(host)
	if err := validateNetworkHost(host); err != nil {
		return PingResult{}, err
	}
	if count < 1 || count > 10 {
		return PingResult{}, errors.New("次数应为 1 到 10 之间")
	}
	if timeoutMs < 100 || timeoutMs > 30000 {
		return PingResult{}, errors.New("超时应为 100 到 30000 毫秒之间")
	}

	result := PingResult{Host: host, Sent: count, Replies: make([]PingReply, 0, count)}
	if addresses, err := net.LookupHost(host); err == nil && len(addresses) > 0 {
		result.Address = addresses[0]
	}
	var latencies []float64
	var output strings.Builder
	for seq := 1; seq <= count; seq++ {
		reply := PingReply{Sequence: seq}
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs+1000)*time.Millisecond)
		args := pingArgs(host, timeoutMs)
		cmd := exec.CommandContext(ctx, "ping", args...)
		data, err := cmd.CombinedOutput()
		timedOut := ctx.Err() != nil
		cancel()
		text := strings.TrimSpace(string(data))
		if text != "" {
			if output.Len() > 0 {
				output.WriteByte('\n')
			}
			output.WriteString(text)
		}
		if err == nil {
			reply.Success = true
			reply.Latency = float64(time.Since(started).Microseconds()) / 1000
			// Keep the measured process time as a useful fallback. Individual
			// command output is platform/localisation dependent.
			if ms := parsePingLatency(text); ms >= 0 {
				reply.Latency = ms
			}
			result.Received++
			latencies = append(latencies, reply.Latency)
		} else if timedOut {
			reply.Message = "请求超时"
		} else if text != "" {
			reply.Message = text
		} else {
			reply.Message = err.Error()
		}
		result.Replies = append(result.Replies, reply)
	}
	result.Loss = float64(result.Sent-result.Received) * 100 / float64(result.Sent)
	if len(latencies) > 0 {
		result.MinLatency, result.MaxLatency = latencies[0], latencies[0]
		for _, ms := range latencies {
			if ms < result.MinLatency {
				result.MinLatency = ms
			}
			if ms > result.MaxLatency {
				result.MaxLatency = ms
			}
			result.AverageLatency += ms
		}
		result.AverageLatency /= float64(len(latencies))
	}
	result.Output = output.String()
	return result, nil
}

func pingArgs(host string, timeoutMs int) []string {
	if runtime.GOOS == "windows" {
		return []string{"-n", "1", "-w", strconv.Itoa(timeoutMs), host}
	}
	// Linux and macOS accept -c for count. Linux -W uses seconds, while macOS
	// accepts a fractional value, so use the portable one-second lower bound.
	seconds := (timeoutMs + 999) / 1000
	return []string{"-c", "1", "-W", strconv.Itoa(seconds), host}
}

func parsePingLatency(output string) float64 {
	if match := pingLatencyPattern.FindStringSubmatch(output); len(match) == 2 {
		if n, err := strconv.ParseFloat(match[1], 64); err == nil {
			return n
		}
	}
	fields := strings.Fields(output)
	for i, field := range fields {
		field = strings.TrimSpace(field)
		if !strings.Contains(strings.ToLower(field), "time") && !strings.Contains(field, "时间") {
			continue
		}
		for _, candidate := range []string{field, func() string {
			if i+1 < len(fields) {
				return fields[i+1]
			}
			return ""
		}()} {
			candidate = strings.Trim(candidate, "=<>:，,ms毫秒")
			if n, err := strconv.ParseFloat(candidate, 64); err == nil {
				return n
			}
		}
	}
	return -1
}

// NetworkPortScan checks TCP ports in a comma separated list. Ranges such as
// "20-25" are accepted. A bounded worker pool prevents accidental scans from
// exhausting local sockets while still making common 1-1024 scans responsive.
func (a *App) NetworkPortScan(host, ports string, timeoutMs int) (PortScanResult, error) {
	host = strings.TrimSpace(host)
	host = normalizeNetworkHost(host)
	if err := validateNetworkHost(host); err != nil {
		return PortScanResult{}, err
	}
	if timeoutMs < 50 || timeoutMs > 30000 {
		return PortScanResult{}, errors.New("超时应为 50 到 30000 毫秒之间")
	}
	portList, err := parsePortList(ports)
	if err != nil {
		return PortScanResult{}, err
	}
	started := time.Now()
	result := PortScanResult{Host: host, Ports: make([]PortResult, len(portList))}
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for i, port := range portList {
		wg.Add(1)
		go func(i, port int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			begin := time.Now()
			conn, dialErr := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Duration(timeoutMs)*time.Millisecond)
			if conn != nil {
				_ = conn.Close()
			}
			result.Ports[i] = PortResult{Port: port, Open: dialErr == nil, Service: commonPortServices[port], Latency: float64(time.Since(begin).Microseconds()) / 1000}
			if dialErr != nil && !isClosedPort(dialErr) {
				result.Ports[i].Error = dialErr.Error()
			}
		}(i, port)
	}
	wg.Wait()
	sort.Slice(result.Ports, func(i, j int) bool { return result.Ports[i].Port < result.Ports[j].Port })
	for _, p := range result.Ports {
		if p.Open {
			result.OpenCount++
		}
	}
	result.Duration = float64(time.Since(started).Microseconds()) / 1000
	return result, nil
}

func normalizeNetworkHost(host string) string {
	if len(host) > 1 && strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

func validateNetworkHost(host string) error {
	if host == "" {
		return errors.New("请输入主机地址")
	}
	if len(host) > 253 {
		return errors.New("主机地址过长")
	}
	// The host is passed as an argument to the system ping executable. Reject
	// option-looking values so a value such as -t cannot alter ping behavior.
	if strings.HasPrefix(host, "-") {
		return errors.New("主机地址格式无效")
	}
	return nil
}

func parsePortList(spec string) ([]int, error) {
	if strings.TrimSpace(spec) == "" {
		return nil, errors.New("请输入端口或端口范围")
	}
	seen := make(map[int]bool)
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return nil, fmt.Errorf("端口范围格式无效：%s", part)
		}
		start, err := strconv.Atoi(strings.TrimSpace(bounds[0]))
		if err != nil {
			return nil, fmt.Errorf("端口格式无效：%s", part)
		}
		end := start
		if len(bounds) == 2 {
			end, err = strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err != nil {
				return nil, fmt.Errorf("端口范围格式无效：%s", part)
			}
		}
		if start > end {
			start, end = end, start
		}
		if start < 1 || end > 65535 {
			return nil, errors.New("端口应在 1 到 65535 之间")
		}
		if end-start > 4095 {
			return nil, errors.New("单个端口范围不能超过 4096 个端口")
		}
		for p := start; p <= end; p++ {
			seen[p] = true
			if len(seen) > 4096 {
				return nil, errors.New("一次最多扫描 4096 个端口")
			}
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("请输入有效端口")
	}
	ports := make([]int, 0, len(seen))
	for p := range seen {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	return ports, nil
}

func isClosedPort(err error) bool {
	var e *net.OpError
	if errors.As(err, &e) {
		if e.Timeout() || e.Err == nil {
			return true
		}
		message := strings.ToLower(e.Err.Error())
		return strings.Contains(message, "refused") || strings.Contains(message, "unreachable")
	}
	return false
}
