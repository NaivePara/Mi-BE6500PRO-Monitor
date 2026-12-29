package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const ssdkSampleOutput = ` SSDK Init OK!
dev0@qca>port linkstatus get 1
[Status]:ENABLE
operation done.

dev0@qca>port speed get 1
[speed]:2500(Mbps)
operation done.

dev0@qca>mib counter get 1

[MIB Counter]
RxGoodByte    <0x0000000000000a>  RxBadByte     <0x00000000000000>  
TxByte        <0x00000000000014>  TxCollision   <0x00000000000000>  
operation done.

dev0@qca>port linkstatus get 2
[Status]:ENABLE
operation done.

dev0@qca>port speed get 2
[speed]:2500(Mbps)
operation done.

dev0@qca>mib counter get 2

[MIB Counter]
RxGoodByte    <0x00000000000010>  RxBadByte     <0x00000000000000>  
TxByte        <0x00000000000011>  TxCollision   <0x00000000000000>  
operation done.

dev0@qca>port linkstatus get 3
[Status]:DISABLE
operation done.

dev0@qca>port speed get 3
[speed]:10(Mbps)
operation done.

dev0@qca>mib counter get 3

[MIB Counter]
RxGoodByte    <0x00000000000000>  RxBadByte     <0x00000000000000>  
TxByte        <0x00000000000000>  TxCollision   <0x00000000000000>  
operation done.

dev0@qca>port linkstatus get 4
[Status]:ENABLE
operation done.

dev0@qca>port speed get 4
[speed]:10(Mbps)
operation done.

dev0@qca>mib counter get 4

[MIB Counter]
RxGoodByte    <0x00000000000020>  RxBadByte     <0x00000000000000>  
TxByte        <0x00000000000021>  TxCollision   <0x00000000000000>  
operation done.

dev0@qca>quit
`

func TestSSDKQueryIncludesAllPortReads(t *testing.T) {
	query := ssdkQuery([]int{1, 2, 3, 4})
	for _, port := range []int{1, 2, 3, 4} {
		for _, want := range []string{
			fmt.Sprintf("port linkstatus get %d\n", port),
			fmt.Sprintf("port speed get %d\n", port),
			fmt.Sprintf("mib counter get %d\n", port),
		} {
			if !strings.Contains(query, want) {
				t.Fatalf("query missing %q:\n%s", want, query)
			}
		}
	}
	if !strings.HasSuffix(query, "quit\n") {
		t.Fatalf("query should end with quit: %q", query)
	}
}

func TestParseSSDKPorts(t *testing.T) {
	ports := []int{1, 2, 3, 4}
	readings, err := parseSSDKPorts(ssdkSampleOutput, ports)
	if err != nil {
		t.Fatalf("parseSSDKPorts returned error: %v", err)
	}
	if len(readings) != 4 {
		t.Fatalf("got %d readings, want 4", len(readings))
	}

	want := []portReading{
		{ID: 1, Link: true, SpeedMbps: 2500, RxBytes: 0x0a, TxBytes: 0x14},
		{ID: 2, Link: true, SpeedMbps: 2500, RxBytes: 0x10, TxBytes: 0x11},
		{ID: 3, Link: false, SpeedMbps: 10, RxBytes: 0, TxBytes: 0},
		{ID: 4, Link: true, SpeedMbps: 10, RxBytes: 0x20, TxBytes: 0x21},
	}
	for i, w := range want {
		if readings[i] != w {
			t.Fatalf("reading[%d] = %+v, want %+v", i, readings[i], w)
		}
	}
}

func TestParseSSDKPortsRejectsIncompleteOutput(t *testing.T) {
	truncated := strings.Split(ssdkSampleOutput, "dev0@qca>port linkstatus get 4")[0]
	if _, err := parseSSDKPorts(truncated, []int{1, 2, 3, 4}); err == nil {
		t.Fatal("expected error for truncated ssdk output")
	}

	badSpeed := strings.Replace(ssdkSampleOutput, "[speed]:2500(Mbps)", "[speed]:fast", 1)
	if _, err := parseSSDKPorts(badSpeed, []int{1, 2, 3, 4}); err == nil {
		t.Fatal("expected error for malformed speed entry")
	}
}

func TestBuildNetworkInfo(t *testing.T) {
	previous := networkSample{
		Time: time.Unix(100, 0),
		Counters: map[int]portCounterValue{
			1: {Rx: 1000, Tx: 2000},
			2: {Rx: 500, Tx: 500},
		},
	}
	now := time.Unix(102, 0)
	readings := []portReading{
		{ID: 1, Link: true, SpeedMbps: 2500, RxBytes: 1000 + 2500000, TxBytes: 2000 + 1250000},
		{ID: 2, Link: true, SpeedMbps: 2500, RxBytes: 500, TxBytes: 500 + 500000},
		{ID: 3, Link: false, SpeedMbps: 10, RxBytes: 999, TxBytes: 999},
		{ID: 4, Link: true, SpeedMbps: 2500, RxBytes: 100, TxBytes: 100},
	}

	info, next := buildNetworkInfo(readings, previous, now)
	if len(info.Ports) != 4 {
		t.Fatalf("got %d ports, want 4", len(info.Ports))
	}
	if info.Ports[0].RxMbps != 10 || info.Ports[0].TxMbps != 5 {
		t.Fatalf("port 1 rates = %+v, want 10/5 Mbps", info.Ports[0])
	}
	if info.Ports[1].RxMbps != 0 || info.Ports[1].TxMbps != 2 {
		t.Fatalf("port 2 rates = %+v, want 0/2 Mbps", info.Ports[1])
	}
	if info.Ports[2].RxMbps != 0 || info.Ports[2].TxMbps != 0 {
		t.Fatalf("new port rates = %+v, want 0/0", info.Ports[2])
	}
	if info.Ports[2].Name != "网口3" || info.Ports[2].Link {
		t.Fatalf("unexpected port 3 metadata: %+v", info.Ports[2])
	}
	if info.TotalRxMbps != 10 || info.TotalTxMbps != 7 {
		t.Fatalf("totals = %.2f/%.2f, want 10/7", info.TotalRxMbps, info.TotalTxMbps)
	}
	if next.Counters[1].Rx != 1000+2500000 || next.Counters[4].Tx != 100 {
		t.Fatalf("next counters = %+v", next.Counters)
	}
	if !next.Time.Equal(now) {
		t.Fatalf("next time = %v, want %v", next.Time, now)
	}
}

func TestBuildNetworkInfoHandlesCounterReset(t *testing.T) {
	previous := networkSample{
		Time:     time.Unix(100, 0),
		Counters: map[int]portCounterValue{1: {Rx: 5000, Tx: 5000}},
	}
	readings := []portReading{{ID: 1, Link: true, SpeedMbps: 2500, RxBytes: 10, TxBytes: 20}}
	info, _ := buildNetworkInfo(readings, previous, time.Unix(101, 0))
	if info.Ports[0].RxMbps != 0 || info.Ports[0].TxMbps != 0 {
		t.Fatalf("counter reset should yield 0 rates, got %+v", info.Ports[0])
	}
}

func TestCollectNetworkWithSuccess(t *testing.T) {
	previous := networkSample{
		Time:     time.Unix(100, 0),
		Counters: map[int]portCounterValue{1: {Rx: 0x0a - 0, Tx: 0x14 - 0}},
	}
	runner := func(name string, args []string, stdin string) (string, error) {
		if name != ssdkShellPath || !strings.Contains(stdin, "mib counter get 4") {
			t.Fatalf("unexpected runner call: %s %v %q", name, args, stdin)
		}
		return ssdkSampleOutput, nil
	}
	info, next := collectNetwork(previous, time.Unix(102, 0), runner)
	if len(info.Ports) != 4 || info.Ports[1].LinkSpeedMbps != 2500 {
		t.Fatalf("unexpected network info: %+v", info)
	}
	if next.Counters[4].Rx != 0x20 {
		t.Fatalf("unexpected next counters: %+v", next.Counters)
	}
}

func TestCollectNetworkHandlesErrors(t *testing.T) {
	previous := networkSample{Time: time.Unix(100, 0), Counters: map[int]portCounterValue{1: {Rx: 1, Tx: 2}}}
	failing := func(string, []string, string) (string, error) { return "", fmt.Errorf("boom") }
	info, next := collectNetwork(previous, time.Unix(101, 0), failing)
	if len(info.Ports) != 0 {
		t.Fatalf("expected empty ports on error, got %+v", info.Ports)
	}
	if next.Time != previous.Time || next.Counters[1].Rx != 1 {
		t.Fatalf("previous sample should be preserved, got %+v", next)
	}

	garbled := func(string, []string, string) (string, error) { return "nonsense", nil }
	if _, next := collectNetwork(previous, time.Unix(101, 0), garbled); next.Time != previous.Time {
		t.Fatalf("parse failure should preserve previous sample")
	}
}

func TestParseWifiTemperature(t *testing.T) {
	output := `Thermal stats for wifi0
  sensor temperature: 55, current level: 0
  level: 0, entry count: 0`
	celsius, ok := parseWifiTemperature(output)
	if !ok || celsius != 55 {
		t.Fatalf("parseWifiTemperature = %v, %v; want 55, true", celsius, ok)
	}
	if _, ok := parseWifiTemperature("no sensor here"); ok {
		t.Fatal("expected parse failure")
	}
}

func TestCollectWifiTemperatures(t *testing.T) {
	seen := make([]string, 0, 2)
	runner := func(name string, args []string, stdin string) (string, error) {
		if name != thermalToolPath || len(args) != 3 || args[0] != "-i" || args[2] != "-get" {
			t.Fatalf("unexpected runner call: %s %v", name, args)
		}
		seen = append(seen, args[1])
		switch args[1] {
		case "wifi0":
			return "Thermal stats for wifi0\n  sensor temperature: 55, current level: 0\n", nil
		case "wifi1":
			return "Thermal stats for wifi1\n  sensor temperature: 63, current level: 0\n", nil
		default:
			return "", fmt.Errorf("unexpected radio %s", args[1])
		}
	}

	temps := collectWifiTemperatures(runner)
	if len(temps) != 2 {
		t.Fatalf("got %d temperatures, want 2", len(temps))
	}
	if temps[0].Radio != "wifi0" || temps[0].Celsius != 55 || temps[1].Radio != "wifi1" || temps[1].Celsius != 63 {
		t.Fatalf("unexpected temperatures: %+v", temps)
	}
	if len(seen) != 2 || seen[0] != "wifi0" || seen[1] != "wifi1" {
		t.Fatalf("unexpected radio query order: %v", seen)
	}
}

func TestCollectWifiTemperaturesSkipsFailures(t *testing.T) {
	runner := func(name string, args []string, stdin string) (string, error) {
		if args[1] == "wifi0" {
			return "", fmt.Errorf("no such device")
		}
		return "Thermal stats for wifi1\n  sensor temperature: 60, current level: 0\n", nil
	}
	temps := collectWifiTemperatures(runner)
	if len(temps) != 1 || temps[0].Radio != "wifi1" || temps[0].Celsius != 60 {
		t.Fatalf("unexpected temperatures: %+v", temps)
	}
}

func TestRunCommand(t *testing.T) {
	output, err := runCommand("sh", []string{"-c", "cat"}, "hello")
	if err != nil {
		t.Fatalf("runCommand returned error: %v", err)
	}
	if output != "hello" {
		t.Fatalf("output = %q, want hello", output)
	}

	if _, err := runCommand("sh", []string{"-c", "exit 3"}, ""); err == nil {
		t.Fatal("expected error for non-zero exit")
	}
}
