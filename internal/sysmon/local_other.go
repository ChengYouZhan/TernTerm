//go:build !windows && !linux

package sysmon

import (
	"errors"
	"runtime"
)

func (m *Module) sampleLocal(string) (Snapshot, error) {
	return Snapshot{}, errors.New("local system monitor is not supported on " + runtime.GOOS)
}
