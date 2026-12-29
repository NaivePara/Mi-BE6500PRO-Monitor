package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ssdkShellPath    = "/usr/sbin/ssdk_sh"
	thermalToolPath  = "/usr/sbin/thermaltool"
	commandTimeout   = 5 * time.Second
	portNameTemplate = "网口%d"
)

var (
	monitorPortIDs = []int{1, 2, 3, 4}
	wifiRadios     = []string{"wifi0", "wifi1"}

	linkStatusRe  = regexp.MustCompile(`\[Status\]:(ENABLE|DISABLE)`)
	linkSpeedRe   = regexp.MustCompile(`\[speed\]:(\d+)\(Mbps\)`)
	rxGoodByteRe  = regexp.MustCompile(`RxGoodByte\s+<0x([0-9a-fA-F]+)>`)
	txByteRe      = regexp.MustCompile(`TxByte\s+<0x([0-9a-fA-F]+)>`)
	wifiTempValue = regexp.MustCompile(`sensor temperature:\s*(-?\d+(?:\.\d+)?)`)
)

// commandRunner abstracts command execution so collection logic can be tested
// without ssdk_sh or the Wi-Fi thermal tool present.
type commandRunner func(name string, args []string, stdin string) (string, error)

func runCommand(name string, args []string, stdin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return string(output), fmt.Errorf("%s: %w", name, ctx.Err())
		}
		return string(output), fmt.Errorf("%s: %w", name, err)
	}
	return string(output), nil
}

// NetworkInfo is the per-port link state and throughput snapshot exposed via
// /metrics.json.
type NetworkInfo struct {
	Ports       []PortTraffic `json:"ports"`
	TotalRxMbps float64       `json:"total_rx_mbps"`
	TotalTxMbps float64       `json:"total_tx_mbps"`
}

// PortTraffic holds one physical switch port's state. Speeds are in Mbps.
type PortTraffic struct {
	ID            int     `json:"id"`
	Name          string  `json:"name"`
	Link          bool    `json:"link"`
	LinkSpeedMbps int     `json:"link_speed_mbps"`
	RxMbps        float64 `json:"rx_mbps"`
	TxMbps        float64 `json:"tx_mbps"`
}

// WifiTemperature is the current Tj temperature reported by one Wi-Fi radio.
type WifiTemperature struct {
	Radio   string  `json:"radio"`
	Celsius float64 `json:"celsius"`
}

// portReading is raw, unparsed SSDK output for one port.
type portReading struct {
	ID        int
	Link      bool
	SpeedMbps int
	RxBytes   uint64
	TxBytes   uint64
}

type portCounterValue struct {
	Rx uint64
	Tx uint64
}

// networkSample keeps the previous counters so rates can be derived from deltas.
type networkSample struct {
	Time     time.Time
	Counters map[int]portCounterValue
}

// ssdkQuery builds the interactive script fed to ssdk_sh. Only read-only
// commands are used: link state, negotiated speed and hardware MIB counters.
func ssdkQuery(ports []int) string {
	var b strings.Builder
	for _, id := range ports {
		fmt.Fprintf(&b, "port linkstatus get %d\n", id)
		fmt.Fprintf(&b, "port speed get %d\n", id)
		fmt.Fprintf(&b, "mib counter get %d\n", id)
	}
	b.WriteString("quit\n")
	return b.String()
}

// parseSSDKPorts extracts one reading per requested port, in request order.
func parseSSDKPorts(output string, ports []int) ([]portReading, error) {
	statusMatches := linkStatusRe.FindAllStringSubmatch(output, -1)
	speedMatches := linkSpeedRe.FindAllStringSubmatch(output, -1)
	rxMatches := rxGoodByteRe.FindAllStringSubmatch(output, -1)
	txMatches := txByteRe.FindAllStringSubmatch(output, -1)

	n := len(ports)
	if len(statusMatches) < n || len(speedMatches) < n || len(rxMatches) < n || len(txMatches) < n {
		return nil, fmt.Errorf(
			"ssdk output incomplete: status=%d speed=%d rx=%d tx=%d, need %d",
			len(statusMatches), len(speedMatches), len(rxMatches), len(txMatches), n,
		)
	}

	readings := make([]portReading, 0, n)
	for i, id := range ports {
		speed, err := strconv.Atoi(speedMatches[i][1])
		if err != nil {
			return nil, fmt.Errorf("parse speed for port %d: %w", id, err)
		}
		rx, err := strconv.ParseUint(rxMatches[i][1], 16, 64)
		if err != nil {
			return nil, fmt.Errorf("parse rx bytes for port %d: %w", id, err)
		}
		tx, err := strconv.ParseUint(txMatches[i][1], 16, 64)
		if err != nil {
			return nil, fmt.Errorf("parse tx bytes for port %d: %w", id, err)
		}
		readings = append(readings, portReading{
			ID:        id,
			Link:      statusMatches[i][1] == "ENABLE",
			SpeedMbps: speed,
			RxBytes:   rx,
			TxBytes:   tx,
		})
	}
	return readings, nil
}

// collectNetwork reads the four switch ports and converts counter deltas into
// Mbps. Collection failures are logged and leave the previous counters intact,
// so the next successful sample still reports the average over the gap.
func collectNetwork(previous networkSample, now time.Time, run commandRunner) (NetworkInfo, networkSample) {
	output, err := run(ssdkShellPath, nil, ssdkQuery(monitorPortIDs))
	if err != nil {
		log.Printf("network metrics: %v", err)
		return NetworkInfo{Ports: []PortTraffic{}}, previous
	}
	readings, err := parseSSDKPorts(output, monitorPortIDs)
	if err != nil {
		log.Printf("network metrics: %v", err)
		return NetworkInfo{Ports: []PortTraffic{}}, previous
	}
	return buildNetworkInfo(readings, previous, now)
}

// buildNetworkInfo is pure so throughput math can be unit tested.
func buildNetworkInfo(readings []portReading, previous networkSample, now time.Time) (NetworkInfo, networkSample) {
	next := networkSample{
		Time:     now,
		Counters: make(map[int]portCounterValue, len(readings)),
	}
	elapsed := 0.0
	if !previous.Time.IsZero() && now.After(previous.Time) {
		elapsed = now.Sub(previous.Time).Seconds()
	}

	info := NetworkInfo{Ports: make([]PortTraffic, 0, len(readings))}
	for _, r := range readings {
		next.Counters[r.ID] = portCounterValue{Rx: r.RxBytes, Tx: r.TxBytes}
		port := PortTraffic{
			ID:            r.ID,
			Name:          fmt.Sprintf(portNameTemplate, r.ID),
			Link:          r.Link,
			LinkSpeedMbps: r.SpeedMbps,
		}
		if elapsed > 0 {
			if prev, ok := previous.Counters[r.ID]; ok {
				if r.RxBytes >= prev.Rx {
					port.RxMbps = float64(r.RxBytes-prev.Rx) * 8 / 1e6 / elapsed
				}
				if r.TxBytes >= prev.Tx {
					port.TxMbps = float64(r.TxBytes-prev.Tx) * 8 / 1e6 / elapsed
				}
			}
		}
		port.RxMbps = roundTo(port.RxMbps, 2)
		port.TxMbps = roundTo(port.TxMbps, 2)
		info.Ports = append(info.Ports, port)
		info.TotalRxMbps += port.RxMbps
		info.TotalTxMbps += port.TxMbps
	}
	info.TotalRxMbps = roundTo(info.TotalRxMbps, 2)
	info.TotalTxMbps = roundTo(info.TotalTxMbps, 2)
	return info, next
}

func roundTo(value float64, digits int) float64 {
	scale := math.Pow(10, float64(digits))
	return math.Round(value*scale) / scale
}

// collectWifiTemperatures reads the two radio temperatures from thermaltool.
func collectWifiTemperatures(run commandRunner) []WifiTemperature {
	temperatures := make([]WifiTemperature, 0, len(wifiRadios))
	for _, radio := range wifiRadios {
		output, err := run(thermalToolPath, []string{"-i", radio, "-get"}, "")
		if err != nil {
			log.Printf("wifi temperature %s: %v", radio, err)
			continue
		}
		celsius, ok := parseWifiTemperature(output)
		if !ok {
			log.Printf("wifi temperature %s: sensor temperature not found", radio)
			continue
		}
		temperatures = append(temperatures, WifiTemperature{Radio: radio, Celsius: celsius})
	}
	return temperatures
}

func parseWifiTemperature(output string) (float64, bool) {
	match := wifiTempValue.FindStringSubmatch(output)
	if match == nil {
		return 0, false
	}
	celsius, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	return celsius, true
}
