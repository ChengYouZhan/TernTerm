//go:build linux

package sysmon

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	linuxNvidiaOnce sync.Once
	linuxNvidiaPath string
)

func (m *Module) sampleLocal(key string) (Snapshot, error) {
	var b strings.Builder

	b.WriteString("===HOST===\n")
	if h, err := os.Hostname(); err == nil {
		b.WriteString(h)
		b.WriteByte('\n')
	}

	b.WriteString("===OS===\n")
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "ID=") {
				b.WriteString(line)
				b.WriteByte('\n')
				break
			}
		}
	}

	b.WriteString("===CPU===\n")
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		if i := bytes.IndexByte(raw, '\n'); i > 0 {
			b.Write(raw[:i+1])
		}
	}

	b.WriteString("===CORES===\n")
	fmt.Fprintf(&b, "%d\n", runtime.NumCPU())

	b.WriteString("===MEM===\n")
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		b.Write(raw)
		b.WriteByte('\n')
	}

	b.WriteString("===NET===\n")
	if raw, err := os.ReadFile("/proc/net/dev"); err == nil {
		b.Write(raw)
		b.WriteByte('\n')
	}

	b.WriteString("===UP===\n")
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		b.Write(raw)
		b.WriteByte('\n')
	}

	b.WriteString("===USERS===\n")
	if out := runQuick("who"); out != "" {
		lines := 0
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.TrimSpace(l) != "" {
				lines++
			}
		}
		fmt.Fprintf(&b, "%d\n", lines)
	} else {
		b.WriteString("1\n")
	}

	b.WriteString("===DF===\n")
	if out := runQuick("df", "-P", "-k"); out != "" {
		b.WriteString(out)
		b.WriteByte('\n')
	}

	b.WriteString("===HWMON===\n")
	if dirs, err := filepath.Glob("/sys/class/hwmon/hwmon*"); err == nil {
		for _, d := range dirs {
			nameBytes, _ := os.ReadFile(filepath.Join(d, "name"))
			name := strings.TrimSpace(string(nameBytes))
			temps, _ := filepath.Glob(filepath.Join(d, "temp*_input"))
			for _, f := range temps {
				vBytes, err := os.ReadFile(f)
				if err != nil {
					continue
				}
				lBytes, _ := os.ReadFile(strings.TrimSuffix(f, "_input") + "_label")
				fmt.Fprintf(&b, "%s\t%s\t%s\n", name, strings.TrimSpace(string(lBytes)), strings.TrimSpace(string(vBytes)))
			}
		}
	}

	b.WriteString("===THERMAL===\n")
	if dirs, err := filepath.Glob("/sys/class/thermal/thermal_zone*"); err == nil {
		for _, d := range dirs {
			tBytes, _ := os.ReadFile(filepath.Join(d, "type"))
			vBytes, err := os.ReadFile(filepath.Join(d, "temp"))
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "%s\t%s\n", strings.TrimSpace(string(tBytes)), strings.TrimSpace(string(vBytes)))
		}
	}

	b.WriteString("===GPU===\n")
	linuxNvidiaOnce.Do(func() {
		if p, err := exec.LookPath("nvidia-smi"); err == nil {
			linuxNvidiaPath = p
		}
	})
	if linuxNvidiaPath != "" {
		if out := runQuick(linuxNvidiaPath, "--query-gpu=name,temperature.gpu", "--format=csv,noheader,nounits"); out != "" {
			b.WriteString(out)
			b.WriteByte('\n')
		}
	}

	now := time.Now()
	m.mu.Lock()
	prev := m.prev[key]
	snap, nextPrev, err := parseProbe(b.String(), prev, now)
	if err == nil {
		m.prev[key] = nextPrev
	}
	m.mu.Unlock()
	return snap, err
}

func runQuick(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}
