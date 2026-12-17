package remote

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

const sampleOutput = `YQ-CPU
cpu 100 20 50 900 40 10 2 0 1 2
cpu 115 20 60 965 50 10 2 0 9 2
YQ-MEM
MemTotal:       8388608 kB
MemFree:        1024 kB
MemAvailable:   6291456 kB
YQ-DF
Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/sdb1   262144 131072 114688 53% /数据 有空格
tmpfs       100 50 50 50% /tmp
/dev/sda1   524288 131072 360448 27% /
/dev/sda1   524288 131072 360448 27% /
/dev/error  10 20 5 200% /异常
YQ-END
`

func TestMonitorParsing(t *testing.T) {
	m, err := parseMetrics("Banner\n" + strings.ReplaceAll(sampleOutput, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(m.CPU-25) > 0.001 || m.Memory != (Usage{Used: 2 << 30, Total: 8 << 30}) {
		t.Fatalf("采样值异常 %+v", m)
	}
	if len(m.Disks) != 2 || m.Disks[0].Mount != "/" || m.Disks[1].Mount != "/数据 有空格" || m.Disks[0].Used != 128<<20 {
		t.Fatalf("挂载点异常 %+v", m.Disks)
	}
	raw, err := json.Marshal(m)
	if err != nil || !strings.Contains(string(raw), `"mount":"/","used":134217728,"total":536870912`) {
		t.Fatalf("磁盘容量未正确传递 %s %v", raw, err)
	}
	withoutDisk := strings.Split(sampleOutput, "YQ-DF\n")[0] + "YQ-DF\nYQ-END\n"
	if got, err := parseMetrics(withoutDisk); err != nil || got.Disks == nil || len(got.Disks) != 0 {
		t.Fatalf("df 不可用时应显示 CPU 和内存 %+v %v", got, err)
	}
}

func TestMonitorNetwork(t *testing.T) {
	// The two samples are 1.25 seconds apart. Only eth0 and eth1 have
	// comparable counters. Keep the 64-bit subtraction exact above 2^53.
	const network = `YQ-NET
100.00
lo 1 1
eth0 100 200
eth1 9007199254740993 440
old 30 20
reset 10 10
YQ-NET
101.25
eth1 9007199254740998 465
lo 200000 200000
eth0 220 425
new 200000 200000
reset 9 200000
`
	m, err := parseMetrics("Banner\n" + strings.ReplaceAll(network+sampleOutput, "\n", "\r\n"))
	if err != nil || m.Network == nil || m.Network.Upload != 200 || m.Network.Download != 100 {
		t.Fatalf("网络上下行速率异常 %+v %v", m.Network, err)
	}
	raw, err := json.Marshal(m)
	if err != nil || !strings.Contains(string(raw), `"network":{"upload":200,"download":100}`) {
		t.Fatalf("未正确传递上下行速率 %s %v", raw, err)
	}
}

func TestMonitorOptionalNetwork(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after string
		want          *NetworkRate
	}{
		{"空闲", "1\neth0 20 20", "2\neth0 20 20", &NetworkRate{}},
		{"无运行时间", "-\neth0 10 10", "-\neth0 20 30", &NetworkRate{Upload: 20, Download: 10}},
		{"无网卡", "1", "2", nil},
		{"仅回环", "1\nlo 20 20", "2\nlo 30 40", nil},
		{"计数重置", "1\neth0 20 20", "2\neth0 30 0", nil},
		{"无效计数", "1\neth0 20 20", "2\neth0 30 -1", nil},
		{"时间未推进", "1\neth0 20 20", "1\neth0 30 40", nil},
		{"无效时间", "1\neth0 20 20", "NaN\neth0 30 40", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseMetrics("YQ-NET\n" + tc.before + "\nYQ-NET\n" + tc.after + "\n" + sampleOutput)
			if err != nil || got.CPU != 25 || got.Memory.Used != 2<<30 || len(got.Disks) != 2 {
				t.Fatalf("网络数据影响了其他指标 %+v %v", got, err)
			}
			if (got.Network == nil) != (tc.want == nil) || tc.want != nil && *got.Network != *tc.want {
				t.Fatalf("网络速率 %+v，应为 %+v", got.Network, tc.want)
			}
		})
	}
}

func TestMonitorRejectsMalformedData(t *testing.T) {
	for _, bad := range []string{
		"",
		strings.Replace(sampleOutput, "cpu 115", "cpu invalid", 1),
		strings.Replace(sampleOutput, "cpu 115", "cpu 95", 1),
		strings.Replace(sampleOutput, "MemAvailable:", "unknown:", 1),
		strings.Replace(sampleOutput, "6291456", "10000000", 1),
		strings.Replace(sampleOutput, "8388608", "999999999999999999999999", 1),
		strings.Replace(sampleOutput, "YQ-END", "", 1),
	} {
		if _, err := parseMetrics(bad); !errors.Is(err, errMetricsUnsupported) {
			t.Fatalf("不应接收 %q", bad)
		}
	}
}

func TestMonitorOutputLimits(t *testing.T) {
	for _, tc := range []struct {
		history bool
		limit   int
		want    error
	}{
		{false, 128 << 10, errMetricsOverflow},
		{true, 512 << 10, errHistoryOverflow},
	} {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		out := &monitorWriter{cancel: cancel, history: tc.history}
		if _, err := out.Write(make([]byte, tc.limit)); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte{1}); err != tc.want || context.Cause(ctx) != err || out.out.Len() != tc.limit {
			t.Fatalf("未限制监控输出，预期上限 %d 字节", tc.limit)
		}
	}
}

func TestReadMonitorRejectsUnknownCommand(t *testing.T) {
	client := &Client{}
	for _, command := range []string{"", "other", monitorCommand + " ", bootHistoryCommand + " ", loginHistoryCommand + " "} {
		if out, err := client.readMonitor(t.Context(), command); err == nil || out != "" {
			t.Fatal("监控通道接受了未定义的命令")
		}
	}
}
