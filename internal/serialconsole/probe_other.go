//go:build !windows && !linux

package serialconsole

func probePortBusy(string) PortStatus {
	return PortStatus{Status: "available"}
}
