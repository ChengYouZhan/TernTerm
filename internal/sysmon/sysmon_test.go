package sysmon

import (
	"testing"
	"time"
)

const sample1 = `===HOST===
ict-llm-service
===OS===
ID=ubuntu
===CPU===
cpu  1000 0 500 8500 0 0 0 0 0 0
===CORES===
16
===MEM===
MemTotal:       104857600 kB
MemFree:        50000000 kB
MemAvailable:   88857600 kB
===NET===
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999999   100    0    0    0     0          0         0  9999999   100    0    0    0     0       0          0
  eth0: 1000000   100    0    0    0     0          0         0   200000    50    0    0    0     0       0          0
===UP===
518400.42 999999.00
===USERS===
3
===DF===
Filesystem     1024-blocks      Used Available Capacity Mounted on
tmpfs              1048576      1024   1047552       1% /run
/dev/nvme0n1p2   500000000  45000000 455000000       9% /
/dev/sda1        100000000   2000000  98000000       2% /mnt/usb_backup
`

const sample2 = `===HOST===
ict-llm-service
===OS===
ID=ubuntu
===CPU===
cpu  1200 0 550 9250 0 0 0 0 0 0
===CORES===
16
===MEM===
MemTotal:       104857600 kB
MemFree:        50000000 kB
MemAvailable:   88857600 kB
===NET===
  eth0: 3000000   200    0    0    0     0          0         0   600000    80    0    0    0     0       0          0
===UP===
518402.42 999999.00
===USERS===
3
===DF===
Filesystem     1024-blocks      Used Available Capacity Mounted on
/dev/nvme0n1p2   500000000  45000000 455000000       9% /
/dev/sda1        100000000   2000000  98000000       2% /mnt/usb_backup
`

func TestParseProbeDeltas(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s1, prev, err := parseProbe(sample1, nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if s1.Hostname != "ict-llm-service" || s1.Distro != "ubuntu" || s1.CPUCores != 16 || s1.Users != 3 {
		t.Fatalf("unexpected metadata: %+v", s1)
	}
	if s1.UptimeSec != 518400 {
		t.Fatalf("uptime = %d, want 518400", s1.UptimeSec)
	}
	if len(s1.Disks) != 2 || s1.Disks[0].Mount != "/" || s1.Disks[0].Pct != 9 {
		t.Fatalf("unexpected disks: %+v", s1.Disks)
	}

	// Second sample 2 seconds later:
	// CPU delta: total +1000 (200+50+750), idle +750 -> 25.0%
	// Net delta: rx +2,000,000 / 2s = 1,000,000 B/s; tx +400,000 / 2s = 200,000 B/s
	s2, _, err := parseProbe(sample2, prev, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if s2.CPUPct != 25.0 {
		t.Fatalf("CPUPct = %.1f, want 25.0", s2.CPUPct)
	}
	if s2.NetRxBps != 1000000 || s2.NetTxBps != 200000 {
		t.Fatalf("Net rx=%.0f tx=%.0f, want 1000000 / 200000", s2.NetRxBps, s2.NetTxBps)
	}
}
