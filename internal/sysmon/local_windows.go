//go:build windows

package sysmon

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes     = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64     = kernel32.NewProc("GetTickCount64")

	iphlpapi         = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIfTable2  = iphlpapi.NewProc("GetIfTable2")
	procFreeMibTable = iphlpapi.NewProc("FreeMibTable")

	wtsapi32              = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSEnumSessionsW  = wtsapi32.NewProc("WTSEnumerateSessionsW")
	procWTSFreeMemory     = wtsapi32.NewProc("WTSFreeMemory")

	nvidiaSmiOnce sync.Once
	nvidiaSmiPath string
)

func (m *Module) sampleLocal(key string) (Snapshot, error) {
	now := time.Now()
	snap := Snapshot{
		CPUCores:  runtime.NumCPU(),
		Distro:    windowsVersionName(),
		SampledAt: now.UnixMilli(),
	}
	if h, err := os.Hostname(); err == nil {
		snap.Hostname = h
	}

	next := &prevSample{
		at:       now,
		hostname: snap.Hostname,
		distro:   snap.Distro,
		cpuCores: snap.CPUCores,
	}

	// CPU times (GetSystemTimes)
	cpuTot, cpuIdle, cpuOK := winCPUTimes()
	if cpuOK {
		next.cpuTotal = cpuTot
		next.cpuIdle = cpuIdle
	}

	// Memory (GlobalMemoryStatusEx)
	if tot, used, ok := winMemStatus(); ok {
		snap.MemTotal = tot
		snap.MemUsed = used
		if tot > 0 {
			snap.MemPct = math.Round(clamp(float64(used)/float64(tot)*100, 0, 100)*10) / 10
		}
	}

	// Network counters (GetIfTable2, 64-bit octets)
	rx, tx := winNetOctets()
	next.netRx = rx
	next.netTx = tx

	// Uptime (GetTickCount64)
	snap.UptimeSec = winUptimeSec()

	// Active/logged-in user sessions
	snap.Users = winUserCount()

	// Fixed disks
	snap.Disks = winDisks()

	// GPU temperature (optional, via nvidia-smi if present)
	if gpu := winNvidiaTemp(); gpu != nil {
		snap.GPUTemp = gpu
	}

	m.mu.Lock()
	prev := m.prev[key]
	if prev != nil {
		if cpuOK && cpuTot > prev.cpuTotal {
			dTot := float64(cpuTot - prev.cpuTotal)
			dIdle := float64(0)
			if cpuIdle > prev.cpuIdle {
				dIdle = float64(cpuIdle - prev.cpuIdle)
			}
			snap.CPUPct = math.Round(clamp((1-dIdle/dTot)*100, 0, 100)*10) / 10
		}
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
	m.prev[key] = next
	m.mu.Unlock()

	return snap, nil
}

func windowsVersionName() string {
	v := windows.RtlGetVersion()
	if v == nil {
		return "Windows"
	}
	if v.MajorVersion == 10 {
		if v.BuildNumber >= 22000 {
			return "Windows 11"
		}
		return "Windows 10"
	}
	return fmt.Sprintf("Windows %d.%d", v.MajorVersion, v.MinorVersion)
}

func filetimeToUint64(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func winCPUTimes() (total, idle uint64, ok bool) {
	var idleFT, kernelFT, userFT windows.Filetime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleFT)),
		uintptr(unsafe.Pointer(&kernelFT)),
		uintptr(unsafe.Pointer(&userFT)),
	)
	if r1 == 0 {
		return 0, 0, false
	}
	// Note: kernelFT includes idleFT in Win32 GetSystemTimes.
	idle = filetimeToUint64(idleFT)
	total = filetimeToUint64(kernelFT) + filetimeToUint64(userFT)
	return total, idle, true
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func winMemStatus() (total, used uint64, ok bool) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 || ms.TotalPhys == 0 {
		return 0, 0, false
	}
	avail := ms.AvailPhys
	if avail > ms.TotalPhys {
		avail = ms.TotalPhys
	}
	return ms.TotalPhys, ms.TotalPhys - avail, true
}

func winUptimeSec() int64 {
	r1, _, _ := procGetTickCount64.Call()
	return int64(uint64(r1) / 1000)
}

// MIB_IF_ROW2 layout from Windows netioapi.h (for GetIfTable2).
const (
	ifMaxStringSize = 256
	ifMaxPhysAddr   = 32

	ifTypeLoopback = 24
	ifTypeTunnel   = 131
	ifOperStatusUp = 1
)

type mibIfRow2 struct {
	InterfaceLuid               uint64
	InterfaceIndex              uint32
	InterfaceGuid               windows.GUID
	Alias                       [ifMaxStringSize + 1]uint16
	Description                 [ifMaxStringSize + 1]uint16
	PhysicalAddressLength       uint32
	PhysicalAddress             [ifMaxPhysAddr]byte
	PermanentPhysicalAddress    [ifMaxPhysAddr]byte
	Mtu                         uint32
	Type                        uint32
	TunnelType                  uint32
	MediaType                   uint32
	PhysicalMediumType          uint32
	AccessType                  uint32
	DirectionType               uint32
	InterfaceAndOperStatusFlags byte
	_                           [3]byte
	OperStatus                  uint32
	AdminStatus                 uint32
	MediaConnectState           uint32
	NetworkGuid                 windows.GUID
	ConnectionType              uint32
	_                           [4]byte
	TransmitLinkSpeed           uint64
	ReceiveLinkSpeed            uint64
	InOctets                    uint64
	InUcastPkts                 uint64
	InNUcastPkts                uint64
	InDiscards                  uint64
	InErrors                    uint64
	InUnknownProtos             uint64
	InUcastOctets               uint64
	InMulticastOctets           uint64
	InBroadcastOctets           uint64
	OutOctets                   uint64
	OutUcastPkts                uint64
	OutNUcastPkts               uint64
	OutDiscards                 uint64
	OutErrors                   uint64
	OutUcastOctets              uint64
	OutMulticastOctets          uint64
	OutBroadcastOctets          uint64
	OutQLen                     uint64
}

type mibIfTable2 struct {
	NumEntries uint32
	_          uint32
	Table      [1]mibIfRow2
}

func winNetOctets() (rx, tx uint64) {
	var table *mibIfTable2
	r1, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&table)))
	if r1 != 0 || table == nil {
		return 0, 0
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))

	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	for i := range rows {
		row := &rows[i]
		// Only count active physical/hardware interfaces to avoid double-counting
		// NDIS filter/virtual layers, loopback, and tunnel adapters.
		if row.OperStatus != ifOperStatusUp {
			continue
		}
		if row.Type == ifTypeLoopback || row.Type == ifTypeTunnel {
			continue
		}
		// Bit 0 of InterfaceAndOperStatusFlags is HardwareInterface.
		if row.InterfaceAndOperStatusFlags&0x01 == 0 {
			continue
		}
		rx += row.InOctets
		tx += row.OutOctets
	}
	return rx, tx
}

type wtsSessionInfoW struct {
	SessionID       uint32
	WinStationName  *uint16
	State           uint32
}

func winUserCount() int {
	var ptr *wtsSessionInfoW
	var count uint32
	// WTS_CURRENT_SERVER_HANDLE = 0
	r1, _, _ := procWTSEnumSessionsW.Call(0, 0, 1, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&count)))
	if r1 == 0 || ptr == nil {
		return 1
	}
	defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(ptr)))

	sessions := unsafe.Slice(ptr, count)
	active := 0
	for _, s := range sessions {
		// WTSActive (0) or WTSConnected (1) or WTSDisconnected (4), skipping session 0 (Services).
		if s.SessionID == 0 {
			continue
		}
		if s.State == 0 || s.State == 1 || s.State == 4 {
			active++
		}
	}
	if active == 0 {
		return 1
	}
	return active
}

func winDisks() []DiskInfo {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []DiskInfo
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		mount := fmt.Sprintf("%c:", 'A'+i)
		root := mount + `\`
		rootPtr, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		if windows.GetDriveType(rootPtr) != windows.DRIVE_FIXED {
			continue
		}
		var freeAvail, totalBytes, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeAvail, &totalBytes, &totalFree); err != nil || totalBytes == 0 {
			continue
		}
		used := totalBytes - totalFree
		pct := math.Round(clamp(float64(used)/float64(totalBytes)*100, 0, 100)*10) / 10
		out = append(out, DiskInfo{
			Mount:     mount,
			UsedBytes: used,
			TotBytes:  totalBytes,
			Pct:       pct,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mount == "C:" {
			return true
		}
		if out[j].Mount == "C:" {
			return false
		}
		return out[i].Mount < out[j].Mount
	})
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

func winNvidiaTemp() *TempReading {
	nvidiaSmiOnce.Do(func() {
		if p, err := exec.LookPath("nvidia-smi"); err == nil {
			nvidiaSmiPath = p
		}
	})
	if nvidiaSmiPath == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, nvidiaSmiPath, "--query-gpu=name,temperature.gpu", "--format=csv,noheader,nounits")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return nil
	}
	_, gpu := parseTemps("", "", strings.TrimSpace(buf.String()))
	return gpu
}
