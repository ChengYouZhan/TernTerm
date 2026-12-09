//go:build linux

package serialconsole

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// probePortBusy passively scans /proc/<pid>/fd symlinks to see if another
// process has the serial device open, without ever opening the port itself.
func probePortBusy(port string) PortStatus {
	if strings.EqualFold(port, "LOOP0") {
		return PortStatus{Status: "available"}
	}
	target, err := filepath.EvalSymlinks(port)
	if err != nil {
		target = port
	}
	if _, err := os.Stat(target); err != nil {
		if os.IsNotExist(err) {
			return PortStatus{Status: "missing", Detail: "Port not found"}
		}
		return PortStatus{Status: "available"}
	}

	myPID := os.Getpid()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return PortStatus{Status: "available"}
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == myPID {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", e.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join("/proc", e.Name(), "fd", fd.Name()))
			if err != nil {
				continue
			}
			resolved, err := filepath.EvalSymlinks(link)
			if err != nil {
				resolved = link
			}
			if resolved == target {
				comm := "another process"
				if b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm")); err == nil {
					if s := strings.TrimSpace(string(b)); s != "" {
						comm = s
					}
				}
				return PortStatus{
					Status: "busy",
					Detail: fmt.Sprintf("In use by %s (PID %d)", comm, pid),
				}
			}
		}
	}
	return PortStatus{Status: "available"}
}
