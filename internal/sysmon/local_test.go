package sysmon

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestSampleLocal(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("local sysmon test runs on Windows and Linux")
	}
	m := New(nil)
	if _, err := m.Sample(LocalSessionID); err == nil {
		t.Fatal("expected Sample to fail when module is disabled")
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	s1, err := m.Sample(LocalSessionID)
	if err != nil {
		t.Fatalf("first local sample failed: %v", err)
	}
	if s1.Hostname == "" {
		t.Error("expected non-empty hostname")
	}
	if s1.CPUCores <= 0 {
		t.Errorf("expected cpuCores > 0, got %d", s1.CPUCores)
	}
	if s1.MemTotal == 0 || s1.MemUsed == 0 || s1.MemPct <= 0 || s1.MemPct > 100 {
		t.Errorf("unexpected memory stats: used=%d total=%d pct=%.1f", s1.MemUsed, s1.MemTotal, s1.MemPct)
	}
	if s1.UptimeSec <= 0 {
		t.Errorf("expected uptimeSec > 0, got %d", s1.UptimeSec)
	}
	if runtime.GOOS == "windows" && len(s1.Disks) == 0 {
		t.Error("expected at least one disk on Windows")
	}
	for _, d := range s1.Disks {
		if d.TotBytes == 0 {
			t.Errorf("disk %q has zero total bytes", d.Mount)
		}
	}

	// Second sample after a short delay computes delta CPU% and network rates.
	time.Sleep(150 * time.Millisecond)
	s2, err := m.Sample("local:t1")
	if err != nil {
		t.Fatalf("second local sample failed: %v", err)
	}
	if s2.CPUPct < 0 || s2.CPUPct > 100 {
		t.Errorf("cpuPct out of range: %.1f", s2.CPUPct)
	}
	if s2.NetRxBps < 0 || s2.NetTxBps < 0 {
		t.Errorf("negative network rate: rx=%.1f tx=%.1f", s2.NetRxBps, s2.NetTxBps)
	}
	t.Logf("local snapshot: host=%s os=%s cores=%d cpu=%.1f%% mem=%.1f%% uptime=%ds users=%d disks=%d rx=%.0fB/s tx=%.0fB/s gpu=%v",
		s2.Hostname, s2.Distro, s2.CPUCores, s2.CPUPct, s2.MemPct, s2.UptimeSec, s2.Users, len(s2.Disks), s2.NetRxBps, s2.NetTxBps, s2.GPUTemp)
}
