package main

import (
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestParsePortList(t *testing.T) {
	ports, err := parsePortList("22, 80-82,82")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{22, 80, 81, 82}
	if len(ports) != len(want) {
		t.Fatalf("got %v, want %v", ports, want)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Fatalf("got %v, want %v", ports, want)
		}
	}
	for _, spec := range []string{"", "0", "65536", "1-5000", "1-2-3"} {
		if _, err := parsePortList(spec); err == nil {
			t.Errorf("parsePortList(%q) unexpectedly succeeded", spec)
		}
	}
}

func TestNetworkPortScanFindsListeningPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("TCP listener unavailable: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	result, err := (&App{}).NetworkPortScan("127.0.0.1", strconv.Itoa(port), 500)
	if err != nil {
		t.Fatal(err)
	}
	if result.OpenCount != 1 || len(result.Ports) != 1 || !result.Ports[0].Open {
		t.Fatalf("unexpected scan result: %+v", result)
	}
}

func TestNetworkToolsRejectOptionLookingHost(t *testing.T) {
	if _, err := (&App{}).NetworkPing("-t", 1, 100); err == nil {
		t.Fatal("ping accepted an option-looking host")
	}
	if _, err := (&App{}).NetworkPortScan(strings.Repeat("a", 254), "22", 100); err == nil {
		t.Fatal("port scan accepted an overlong host")
	}
}

func TestParsePingLatency(t *testing.T) {
	for _, sample := range []string{
		"Reply from 127.0.0.1: bytes=32 time<1ms TTL=128",
		"来自 127.0.0.1 的回复: 字节=32 时间=12ms TTL=128",
	} {
		if got := parsePingLatency(sample); got < 0 {
			t.Errorf("parsePingLatency(%q) = %v, want a non-negative latency", sample, got)
		}
	}
}
