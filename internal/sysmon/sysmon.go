// Package sysmon is the "sysmon" module: lightweight, agentless remote Linux
// system resource monitoring over an existing SSH session (*ssh.Client).
// Polling is driven on-demand by the UI while the monitor panel is expanded,
// so a collapsed panel generates zero network traffic.
package sysmon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// ClientProvider abstracts sshterm.Module so sysmon is decoupled and testable.
type ClientProvider interface {
	Client(sessionID string) (*ssh.Client, error)
}

type DiskInfo struct {
	Mount     string  `json:"mount"`
	UsedBytes uint64  `json:"usedBytes"`
	TotBytes  uint64  `json:"totalBytes"`
	Pct       float64 `json:"pct"`
}

type TempReading struct {
	Label string  `json:"label"`
	TempC float64 `json:"tempC"`
}

type Snapshot struct {
	Hostname  string       `json:"hostname"`
	Distro    string       `json:"distro,omitempty"`
	CPUCores  int          `json:"cpuCores"`
	CPUPct    float64      `json:"cpuPct"`
	CPUTemp   *TempReading `json:"cpuTemp,omitempty"`
	GPUTemp   *TempReading `json:"gpuTemp,omitempty"`
	MemUsed   uint64       `json:"memUsed"`
	MemTotal  uint64       `json:"memTotal"`
	MemPct    float64      `json:"memPct"`
	NetRxBps  float64      `json:"netRxBps"` // bytes/sec
	NetTxBps  float64      `json:"netTxBps"` // bytes/sec
	UptimeSec int64        `json:"uptimeSec"`
	Users     int          `json:"users"`
	Disks     []DiskInfo   `json:"disks,omitempty"`
	SampledAt int64        `json:"sampledAt"` // unix ms
}

type prevSample struct {
	at        time.Time
	cpuTotal  uint64
	cpuIdle   uint64
	netRx     uint64
	netTx     uint64
	hostname  string
	distro    string
	cpuCores  int
}

type Module struct {
	ssh  ClientProvider
	mu   sync.Mutex
	on   bool
	prev map[string]*prevSample // sessionID -> previous counters for delta rates
}

func New(sshMod ClientProvider) *Module {
	return &Module{
		ssh:  sshMod,
		prev: map[string]*prevSample{},
	}
}

func (*Module) ID() string           { return "sysmon" }
func (*Module) Name() string         { return "System Monitor" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	m.on = true
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	m.prev = map[string]*prevSample{}
	m.mu.Unlock()
	return nil
}

// ForgetSession drops cached delta counters when an SSH session closes.
func (m *Module) ForgetSession(sessionID string) {
	m.mu.Lock()
	delete(m.prev, sessionID)
	m.mu.Unlock()
}

// Single lightweight POSIX shell probe reading /proc + df + who + thermal sensors in one exec.
const probeCmd = `printf '===HOST===\n'; hostname 2>/dev/null || true; ` +
	`printf '===OS===\n'; grep -m1 '^ID=' /etc/os-release 2>/dev/null || true; ` +
	`printf '===CPU===\n'; head -n1 /proc/stat 2>/dev/null || true; ` +
	`printf '===CORES===\n'; grep -c '^processor' /proc/cpuinfo 2>/dev/null || nproc 2>/dev/null || echo 1; ` +
	`printf '===MEM===\n'; grep -E '^(MemTotal|MemAvailable|MemFree|Buffers|Cached):' /proc/meminfo 2>/dev/null || true; ` +
	`printf '===NET===\n'; cat /proc/net/dev 2>/dev/null || true; ` +
	`printf '===UP===\n'; cat /proc/uptime 2>/dev/null || true; ` +
	`printf '===USERS===\n'; who 2>/dev/null | wc -l || echo 0; ` +
	`printf '===DF===\n'; df -P -k 2>/dev/null || true; ` +
	`printf '===HWMON===\n'; for d in /sys/class/hwmon/hwmon*; do [ -d "$d" ] || continue; n=$(cat "$d/name" 2>/dev/null || true); for f in "$d"/temp*_input; do [ -r "$f" ] || continue; v=$(cat "$f" 2>/dev/null || true); l=$(cat "${f%_input}_label" 2>/dev/null || true); printf '%s\t%s\t%s\n' "$n" "$l" "$v"; done; done 2>/dev/null || true; ` +
	`printf '===THERMAL===\n'; for d in /sys/class/thermal/thermal_zone*; do [ -d "$d" ] || continue; t=$(cat "$d/type" 2>/dev/null || true); v=$(cat "$d/temp" 2>/dev/null || true); printf '%s\t%s\n' "$t" "$v"; done 2>/dev/null || true; ` +
	`printf '===GPU===\n'; command -v nvidia-smi >/dev/null 2>&1 && nvidia-smi --query-gpu=name,temperature.gpu --format=csv,noheader,nounits 2>/dev/null || true`

// LocalSessionID is the session ID used to sample the local machine.
const LocalSessionID = "local"

// Sample collects a fresh resource snapshot for an open SSH session or the
// local machine (when sessionID is "local" or "local:<termID>").
func (m *Module) Sample(sessionID string) (Snapshot, error) {
	m.mu.Lock()
	on := m.on
	m.mu.Unlock()
	if !on {
		return Snapshot{}, errors.New("System Monitor module is disabled")
	}
	if sessionID == LocalSessionID || strings.HasPrefix(sessionID, "local:") {
		return m.sampleLocal(LocalSessionID)
	}
	client, err := m.ssh.Client(sessionID)
	if err != nil {
		return Snapshot{}, err
	}
	sess, err := client.NewSession()
	if err != nil {
		return Snapshot{}, err
	}
	defer sess.Close()

	var stdout bytes.Buffer
	sess.Stdout = &stdout
	done := make(chan error, 1)
	go func() { done <- sess.Run(probeCmd) }()

	select {
	case err = <-done:
		if err != nil && stdout.Len() == 0 {
			return Snapshot{}, fmt.Errorf("sysmon probe: %w", err)
		}
	case <-time.After(5 * time.Second):
		_ = sess.Close()
		return Snapshot{}, errors.New("sysmon probe timed out")
	}

	now := time.Now()
	m.mu.Lock()
	prev := m.prev[sessionID]
	snap, nextPrev, err := parseProbe(stdout.String(), prev, now)
	if err == nil {
		m.prev[sessionID] = nextPrev
	}
	m.mu.Unlock()
	return snap, err
}

func parseProbe(out string, prev *prevSample, now time.Time) (Snapshot, *prevSample, error) {
	sec := splitSections(out)
	if sec["CPU"] == "" && sec["MEM"] == "" {
		return Snapshot{}, prev, errors.New("remote host does not expose /proc stats")
	}

	snap := Snapshot{SampledAt: now.UnixMilli()}
	next := &prevSample{at: now}

	// Hostname & distro
	if h := strings.TrimSpace(sec["HOST"]); h != "" {
		snap.Hostname = h
	} else if prev != nil {
		snap.Hostname = prev.hostname
	}
	next.hostname = snap.Hostname

	if osLine := strings.TrimSpace(sec["OS"]); strings.HasPrefix(osLine, "ID=") {
		snap.Distro = strings.Trim(strings.TrimPrefix(osLine, "ID="), `"' `)
	} else if prev != nil {
		snap.Distro = prev.distro
	}
	next.distro = snap.Distro

	if c, err := strconv.Atoi(strings.TrimSpace(sec["CORES"])); err == nil && c > 0 {
		snap.CPUCores = c
	} else if prev != nil && prev.cpuCores > 0 {
		snap.CPUCores = prev.cpuCores
	} else {
		snap.CPUCores = 1
	}
	next.cpuCores = snap.CPUCores

	// CPU (/proc/stat first line: cpu user nice system idle iowait irq softirq steal ...)
	if tot, idle, ok := parseCPUStat(sec["CPU"]); ok {
		next.cpuTotal = tot
		next.cpuIdle = idle
		if prev != nil && tot > prev.cpuTotal {
			dTot := float64(tot - prev.cpuTotal)
			dIdle := float64(0)
			if idle > prev.cpuIdle {
				dIdle = float64(idle - prev.cpuIdle)
			}
			pct := (1 - dIdle/dTot) * 100
			snap.CPUPct = math.Round(clamp(pct, 0, 100)*10) / 10
		}
	}

	// Memory (/proc/meminfo in kB)
	memTot, memUsed := parseMemInfo(sec["MEM"])
	snap.MemTotal = memTot
	snap.MemUsed = memUsed
	if memTot > 0 {
		snap.MemPct = math.Round(clamp(float64(memUsed)/float64(memTot)*100, 0, 100)*10) / 10
	}

	// Network (/proc/net/dev, summing all non-loopback interfaces)
	rx, tx := parseNetDev(sec["NET"])
	next.netRx = rx
	next.netTx = tx
	if prev != nil {
		dt := now.Sub(prev.at).Seconds()
		if dt > 0.1 {
			if rx >= prev.netRx {
				snap.NetRxBps = float64(rx-prev.netRx) / dt
			}
			if tx >= prev.netTx {
				snap.NetTxBps = float64(tx-prev.netTx) / dt
			}
		}
	}

	// Uptime
	if fields := strings.Fields(sec["UP"]); len(fields) > 0 {
		if f, err := strconv.ParseFloat(fields[0], 64); err == nil && f >= 0 {
			snap.UptimeSec = int64(f)
		}
	}

	// Logged-in users
	if u, err := strconv.Atoi(strings.TrimSpace(sec["USERS"])); err == nil && u >= 0 {
		snap.Users = u
	}

	// Disks (df -P -k)
	snap.Disks = parseDF(sec["DF"])

	// Temperatures (hwmon + thermal_zone + nvidia-smi)
	snap.CPUTemp, snap.GPUTemp = parseTemps(sec["HWMON"], sec["THERMAL"], sec["GPU"])

	return snap, next, nil
}

func splitSections(s string) map[string]string {
	out := map[string]string{}
	cur := ""
	var buf strings.Builder
	flush := func() {
		if cur != "" {
			out[cur] = buf.String()
		}
		buf.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "===") && strings.HasSuffix(line, "===") && len(line) > 6 {
			flush()
			cur = line[3 : len(line)-3]
			continue
		}
		if cur != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	flush()
	return out
}

func parseCPUStat(s string) (total, idle uint64, ok bool) {
	fields := strings.Fields(s)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	var vals []uint64
	for _, f := range fields[1:] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			break
		}
		vals = append(vals, v)
		total += v
	}
	if len(vals) < 4 {
		return 0, 0, false
	}
	idle = vals[3]
	if len(vals) > 4 {
		idle += vals[4] // iowait
	}
	return total, idle, true
}

func parseMemInfo(s string) (total, used uint64) {
	kv := map[string]uint64{}
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		if v, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			kv[key] = v * 1024
		}
	}
	total = kv["MemTotal"]
	if total == 0 {
		return 0, 0
	}
	avail, hasAvail := kv["MemAvailable"]
	if !hasAvail {
		avail = kv["MemFree"] + kv["Buffers"] + kv["Cached"]
	}
	if avail > total {
		avail = total
	}
	return total, total - avail
}

func parseNetDev(s string) (rx, tx uint64) {
	for _, line := range strings.Split(s, "\n") {
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		if iface == "" || iface == "lo" || strings.HasPrefix(iface, "docker") || strings.HasPrefix(iface, "veth") || strings.HasPrefix(iface, "br-") {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 9 {
			continue
		}
		r, err1 := strconv.ParseUint(fields[0], 10, 64)
		t, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 == nil && err2 == nil {
			rx += r
			tx += t
		}
	}
	return rx, tx
}

func parseDF(s string) []DiskInfo {
	var out []DiskInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "Filesystem" {
			continue
		}
		fs := fields[0]
		// Only keep real block/network mounts; skip tmpfs, overlay, devtmpfs, squashfs, etc.
		if !strings.HasPrefix(fs, "/dev/") && !strings.Contains(fs, ":/") {
			continue
		}
		mount := strings.Join(fields[5:], " ")
		if seen[mount] || strings.HasPrefix(mount, "/snap/") || strings.HasPrefix(mount, "/var/lib/docker") {
			continue
		}
		seen[mount] = true
		totK, err1 := strconv.ParseUint(fields[1], 10, 64)
		usedK, err2 := strconv.ParseUint(fields[2], 10, 64)
		if err1 != nil || err2 != nil || totK == 0 {
			continue
		}
		pct := math.Round(clamp(float64(usedK)/float64(totK)*100, 0, 100)*10) / 10
		out = append(out, DiskInfo{
			Mount:     mount,
			UsedBytes: usedK * 1024,
			TotBytes:  totK * 1024,
			Pct:       pct,
		})
	}
	// Put "/" first, then sort alphabetically, cap to 5 mounts for clean UI.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mount == "/" {
			return true
		}
		if out[j].Mount == "/" {
			return false
		}
		return out[i].Mount < out[j].Mount
	})
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type tempCandidate struct {
	prio  int
	label string
	tempC float64
}

func pickBetterTemp(cur *tempCandidate, prio int, label string, tempC float64) *tempCandidate {
	if prio <= 0 {
		return cur
	}
	if cur == nil || prio > cur.prio || (prio == cur.prio && tempC > cur.tempC) {
		return &tempCandidate{prio: prio, label: label, tempC: tempC}
	}
	return cur
}

func parseSysfsTemp(raw string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0, false
	}
	if v >= 1000 || v <= -1000 {
		v /= 1000.0
	}
	if v <= 0 || v >= 150 {
		return 0, false
	}
	return math.Round(v*10) / 10, true
}

func parseTemps(hwmonSec, thermalSec, gpuSec string) (cpu, gpu *TempReading) {
	var bestCPU, bestGPU *tempCandidate

	// 1. /sys/class/hwmon/hwmon* (tab-separated: name \t label \t millidegrees)
	for _, line := range strings.Split(hwmonSec, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		label := strings.TrimSpace(parts[1])
		tempC, ok := parseSysfsTemp(parts[2])
		if !ok {
			continue
		}
		nl := strings.ToLower(name)
		ll := strings.ToLower(label)
		disp := name
		if label != "" {
			disp = name + " · " + label
		}

		// CPU sensors
		switch {
		case nl == "coretemp":
			if strings.Contains(ll, "package") {
				bestCPU = pickBetterTemp(bestCPU, 4, disp, tempC)
			} else {
				bestCPU = pickBetterTemp(bestCPU, 3, disp, tempC)
			}
		case nl == "k10temp" || nl == "zenpower" || nl == "fam15h_power":
			if ll == "" || strings.Contains(ll, "tctl") || strings.Contains(ll, "tdie") {
				bestCPU = pickBetterTemp(bestCPU, 4, disp, tempC)
			} else {
				bestCPU = pickBetterTemp(bestCPU, 3, disp, tempC)
			}
		case nl == "cpu_thermal" || nl == "cputemp" || nl == "soc_thermal" || nl == "bcm2835_thermal":
			bestCPU = pickBetterTemp(bestCPU, 4, disp, tempC)
		case strings.Contains(ll, "cpu") || strings.Contains(ll, "package") || strings.Contains(ll, "tctl"):
			bestCPU = pickBetterTemp(bestCPU, 3, disp, tempC)
		case nl == "acpitz":
			bestCPU = pickBetterTemp(bestCPU, 1, disp, tempC)
		}

		// GPU sensors
		switch nl {
		case "amdgpu", "nouveau", "radeon", "i915", "xe", "nvidia":
			switch {
			case ll == "" || strings.Contains(ll, "edge"):
				bestGPU = pickBetterTemp(bestGPU, 3, disp, tempC)
			case strings.Contains(ll, "junction") || strings.Contains(ll, "hotspot") || strings.Contains(ll, "gpu"):
				bestGPU = pickBetterTemp(bestGPU, 2, disp, tempC)
			default:
				bestGPU = pickBetterTemp(bestGPU, 1, disp, tempC)
			}
		}
	}

	// 2. /sys/class/thermal/thermal_zone* (tab-separated: type \t millidegrees)
	for _, line := range strings.Split(thermalSec, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		ztype := strings.TrimSpace(parts[0])
		tempC, ok := parseSysfsTemp(parts[1])
		if !ok {
			continue
		}
		zl := strings.ToLower(ztype)
		switch {
		case zl == "x86_pkg_temp" || strings.Contains(zl, "cpu") || strings.Contains(zl, "soc") || strings.Contains(zl, "bcm2835"):
			bestCPU = pickBetterTemp(bestCPU, 2, ztype, tempC)
		case zl == "acpitz":
			bestCPU = pickBetterTemp(bestCPU, 1, ztype, tempC)
		}
		if strings.Contains(zl, "gpu") {
			bestGPU = pickBetterTemp(bestGPU, 2, ztype, tempC)
		}
	}

	// 3. nvidia-smi (CSV: name, temperature.gpu)
	for _, line := range strings.Split(gpuSec, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		idx := strings.LastIndex(line, ",")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		tempC, ok := parseSysfsTemp(line[idx+1:])
		if !ok {
			continue
		}
		if name == "" {
			name = "NVIDIA GPU"
		}
		bestGPU = pickBetterTemp(bestGPU, 4, name, tempC)
	}

	if bestCPU != nil {
		cpu = &TempReading{Label: bestCPU.label, TempC: bestCPU.tempC}
	}
	if bestGPU != nil {
		gpu = &TempReading{Label: bestGPU.label, TempC: bestGPU.tempC}
	}
	return cpu, gpu
}
