package serialconsole

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"go.bug.st/serial"

	"ternterm/internal/device"
)

// loopName is a fake port for trying the serial UI without hardware:
// TERNTERM_DEV_SERIAL=1 lists it next to the real ports. It echoes what is
// sent, prints a "tick" line every second and some binary bytes every five.
const loopName = "LOOP0"

func (m *Module) addLoopback() {
	m.watcher.Extra = []device.Device{{
		ID: loopName, Kind: device.KindSerial, Name: loopName + " — dev loopback", State: "available",
		Props: map[string]string{"vid": "0000", "pid": "0000", "serial": "DEVLOOP"},
	}}
	real := m.open
	m.open = func(name string, mode *serial.Mode) (serial.Port, error) {
		if name == loopName {
			return newLoopPort(), nil
		}
		return real(name, mode)
	}
}

type loopPort struct {
	serial.Port // methods the backend never calls
	mu          sync.Mutex
	buf         []byte
	closed      bool
	start       time.Time
	ticks       int
}

func newLoopPort() *loopPort { return &loopPort{start: time.Now()} }

func (l *loopPort) Read(p []byte) (int, error) {
	for i := 0; i < 20; i++ { // ~200ms, like the real read timeout
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return 0, errors.New("port closed")
		}
		if due := int(time.Since(l.start) / time.Second); due > l.ticks {
			l.ticks = due
			l.buf = append(l.buf, fmt.Sprintf("tick %d\r\n", due)...)
			if due%5 == 0 {
				l.buf = append(l.buf, 0xAA, 0x55, 0x00, 0x7F, 0xFF, '\r', '\n')
			}
		}
		if len(l.buf) > 0 {
			n := copy(p, l.buf)
			l.buf = l.buf[n:]
			l.mu.Unlock()
			return n, nil
		}
		l.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	return 0, nil
}

func (l *loopPort) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	return len(p), nil
}

func (l *loopPort) SetReadTimeout(time.Duration) error { return nil }

func (l *loopPort) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	return nil
}
