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
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	out := &monitorWriter{cancel: cancel}
	if _, err := out.Write(make([]byte, monitorMaxBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write([]byte{1}); err != errMetricsOverflow || context.Cause(ctx) != err || out.out.Len() != monitorMaxBytes {
		t.Fatal("未限制监控输出")
	}
}
