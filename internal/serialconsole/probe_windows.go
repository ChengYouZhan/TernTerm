//go:build windows

package serialconsole

import (
	"errors"
	"strings"
	"syscall"
)

// probePortBusy checks whether a Windows COM port is currently held open by
// another process without configuring DCB or requesting read/write access.
// dwDesiredAccess=0 asks the driver only for a metadata handle; exclusive
// serial drivers still fail IRP_MJ_CREATE with ERROR_ACCESS_DENIED when busy.
func probePortBusy(port string) PortStatus {
	if strings.EqualFold(port, "LOOP0") {
		return PortStatus{Status: "available"}
	}
	devPath := port
	if !strings.HasPrefix(devPath, `\\.\`) {
		devPath = `\\.\` + devPath
	}
	p, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return PortStatus{Status: "available"}
	}
	h, err := syscall.CreateFile(p, 0, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = syscall.CloseHandle(h)
		return PortStatus{Status: "available"}
	}
	const (
		errSharingViolation = syscall.Errno(32)
		errBusy             = syscall.Errno(170)
	)
	switch {
	case errors.Is(err, syscall.ERROR_ACCESS_DENIED),
		errors.Is(err, errSharingViolation),
		errors.Is(err, errBusy):
		return PortStatus{Status: "busy", Detail: "In use by another application"}
	case errors.Is(err, syscall.ERROR_FILE_NOT_FOUND):
		return PortStatus{Status: "missing", Detail: "Port not found"}
	default:
		return PortStatus{Status: "available"}
	}
}
