// Package serialconsole is the "serial" module: it lists serial ports (via
// device.SerialWatcher) and opens them as terminal sessions.
package serialconsole

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"

	"ternterm/internal/device"
	"ternterm/internal/terminal"
)

const Kind = "serial"

// Options are the settings shown in the "connect serial" dialog.
type Options struct {
	Port     string `json:"port"`
	Baud     int    `json:"baud"`
	DataBits int    `json:"dataBits"` // 5..8
	Parity   string `json:"parity"`   // none | odd | even | mark | space
	StopBits string `json:"stopBits"` // 1 | 1.5 | 2
	// Enter is what the Enter key sends: cr | lf | crlf.
	Enter string `json:"enter"`
	DTR   bool   `json:"dtr"`
	RTS   bool   `json:"rts"`
	// Reconnect keeps the tab open when the device is unplugged and reopens
	// the port when it comes back (matched by USB serial number when known).
	Reconnect bool `json:"reconnect"`
}

// PortStatus reports whether a serial port is free or already in use before
// attempting to open it.
type PortStatus struct {
	Status string `json:"status"` // available | open_here | busy | missing
	Detail string `json:"detail,omitempty"`
}

func Defaults(port string) Options {
	return Options{Port: port, Baud: 115200, DataBits: 8, Parity: "none", StopBits: "1", Enter: "cr", DTR: true, RTS: true, Reconnect: true}
}

// CheckPort reports whether port is already open in Ternterm or held by another
// application, without changing serial line settings.
func (m *Module) CheckPort(port string) PortStatus {
	if port == "" {
		return PortStatus{Status: "missing"}
	}
	// Check if Ternterm itself already holds an active session on this port.
	prefix := port + " @ "
	for _, s := range m.terms.List() {
		if s.Kind == Kind && strings.HasPrefix(s.Title, prefix) {
			return PortStatus{Status: "open_here", Detail: "Already open in Ternterm"}
		}
	}
	return probePortBusy(port)
}

// opener opens a serial port; tests replace serial.Open with a fake.
type opener func(name string, mode *serial.Mode) (serial.Port, error)

type Module struct {
	watcher *device.SerialWatcher
	reg     *device.Registry
	terms   *terminal.Manager
	mu      sync.Mutex
	on      bool

	open  opener
	retry time.Duration // how often a disconnected tab tries to reopen
	check time.Duration // how often an idle port checks it is still listed
}

func New(reg *device.Registry, terms *terminal.Manager) *Module {
	m := &Module{
		watcher: device.NewSerialWatcher(reg), reg: reg, terms: terms,
		open: serial.Open, retry: time.Second, check: time.Second,
	}
	if os.Getenv("TERNTERM_DEV_SERIAL") != "" {
		m.addLoopback()
	}
	return m
}

func (*Module) ID() string           { return "serial" }
func (*Module) Name() string         { return "Serial Console" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.on = true
	m.mu.Unlock()
	return m.watcher.Start(ctx)
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	m.mu.Unlock()
	m.terms.CloseKind(Kind)
	return m.watcher.Stop()
}

func (m *Module) Open(o Options) (terminal.Info, error) {
	m.mu.Lock()
	on := m.on
	m.mu.Unlock()
	if !on {
		return terminal.Info{}, errors.New("Serial Console module is disabled")
	}
	be, err := m.newBackend(o)
	if err != nil {
		return terminal.Info{}, err
	}
	title := fmt.Sprintf("%s @ %d", o.Port, o.Baud)
	return m.terms.Attach(Kind, title, be.machine, be), nil
}

// newBackend opens the port and remembers how to find it again after a
// re-plug: by USB VID/PID/serial number when the OS reports one (Linux may
// rename ttyUSB0 to ttyUSB1), otherwise by the port name.
func (m *Module) newBackend(o Options) (*backend, error) {
	mode, err := o.mode()
	if err != nil {
		return nil, err
	}
	p, err := m.openPort(o.Port, mode)
	if err != nil {
		return nil, err
	}
	b := &backend{
		port: p, name: o.Port, enter: enterSeq(o.Enter), done: make(chan struct{}),
		reconnect: o.Reconnect, retry: m.retry, check: m.check,
	}
	var ident map[string]string
	listed := false
	for _, d := range m.serialDevices() {
		if d.ID == o.Port {
			listed, ident = true, d.Props
		}
	}
	b.find = func() string {
		if ident["serial"] != "" {
			for _, d := range m.serialDevices() {
				if d.Props["serial"] == ident["serial"] && d.Props["vid"] == ident["vid"] && d.Props["pid"] == ident["pid"] {
					return d.ID
				}
			}
			return ""
		}
		return o.Port
	}
	// The same adapter is the same machine for command history, whatever
	// port name it gets.
	b.machine = "serial:" + o.Port
	if ident["serial"] != "" {
		b.machine = "serial:" + ident["vid"] + ":" + ident["pid"] + ":" + ident["serial"]
	}
	b.reopen = func(name string) (serial.Port, error) { return m.openPort(name, mode) }
	// Some drivers keep returning read timeouts after an unplug instead of
	// an error; the device list tells us the port is gone. Only trust it
	// when the port was listed when we opened it.
	if listed {
		b.present = func(name string) bool {
			for _, d := range m.serialDevices() {
				if d.ID == name {
					return true
				}
			}
			return false
		}
	}
	return b, nil
}

func (m *Module) openPort(name string, mode *serial.Mode) (serial.Port, error) {
	p, err := m.open(name, mode)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	// A short timeout lets Read notice Close on every platform.
	_ = p.SetReadTimeout(200 * time.Millisecond)
	return p, nil
}

func (m *Module) serialDevices() []device.Device {
	var out []device.Device
	for _, d := range m.reg.All() {
		if d.Kind == device.KindSerial {
			out = append(out, d)
		}
	}
	return out
}

func (o Options) mode() (*serial.Mode, error) {
	if o.Port == "" {
		return nil, errors.New("no port selected")
	}
	if o.Baud <= 0 {
		return nil, errors.New("invalid baud rate")
	}
	md := &serial.Mode{
		BaudRate:          o.Baud,
		DataBits:          o.DataBits,
		InitialStatusBits: &serial.ModemOutputBits{DTR: o.DTR, RTS: o.RTS},
	}
	if md.DataBits == 0 {
		md.DataBits = 8
	}
	switch o.Parity {
	case "", "none":
		md.Parity = serial.NoParity
	case "odd":
		md.Parity = serial.OddParity
	case "even":
		md.Parity = serial.EvenParity
	case "mark":
		md.Parity = serial.MarkParity
	case "space":
		md.Parity = serial.SpaceParity
	default:
		return nil, fmt.Errorf("invalid parity %q", o.Parity)
	}
	switch o.StopBits {
	case "", "1":
		md.StopBits = serial.OneStopBit
	case "1.5":
		md.StopBits = serial.OnePointFiveStopBits
	case "2":
		md.StopBits = serial.TwoStopBits
	default:
		return nil, fmt.Errorf("invalid stop bits %q", o.StopBits)
	}
	return md, nil
}

func enterSeq(s string) string {
	switch s {
	case "lf":
		return "\n"
	case "crlf":
		return "\r\n"
	default:
		return "\r"
	}
}

// backend is one serial tab. With reconnect on, losing the device does not
// end the session: Read reports "[disconnected …]" as terminal output, waits
// for the device to come back, reopens it and reports "[reconnected …]".
type backend struct {
	machine   string // history key, see terminal.Info.Machine
	enter     string
	reconnect bool
	retry     time.Duration
	check     time.Duration
	find      func() string // current port name of our device, "" if absent
	reopen    func(name string) (serial.Port, error)
	present   func(name string) bool // nil when we cannot tell
	done      chan struct{}
	closeOnce sync.Once

	mu      sync.Mutex
	port    serial.Port // nil while waiting for the device
	name    string
	err     error
	notice  []byte    // status text Read delivers before anything else
	checked time.Time // last presence check
}

func (b *backend) Read(p []byte) (int, error) {
	for {
		b.mu.Lock()
		if len(b.notice) > 0 {
			n := copy(p, b.notice)
			b.notice = b.notice[n:]
			b.mu.Unlock()
			return n, nil
		}
		port, name := b.port, b.name
		b.mu.Unlock()
		if b.closed() {
			return 0, io.EOF
		}
		if port == nil {
			b.waitAndReopen()
			continue
		}

		n, err := port.Read(p)
		if n > 0 {
			return n, nil
		}
		if b.closed() {
			return 0, io.EOF
		}
		if err == nil && b.present != nil && b.dueCheck() && !b.present(name) {
			err = errors.New("device removed")
		}
		if err == nil {
			continue // read timeout, keep waiting
		}
		if !b.reconnect {
			b.setErr(err)
			return 0, err
		}
		b.lost(port, err)
	}
}

func (b *backend) closed() bool {
	select {
	case <-b.done:
		return true
	default:
		return false
	}
}

func (b *backend) dueCheck() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.checked) < b.check {
		return false
	}
	b.checked = time.Now()
	return true
}

// lost drops the dead port and queues the "waiting" notice.
func (b *backend) lost(port serial.Port, err error) {
	_ = port.Close()
	b.mu.Lock()
	b.port = nil
	b.notice = []byte(fmt.Sprintf("\r\n\x1b[33m[disconnected: %v — waiting for %s to come back…]\x1b[0m\r\n", err, b.name))
	b.mu.Unlock()
}

// waitAndReopen sleeps one retry interval (or until Close), then tries to
// open the device again under whatever name it has now.
func (b *backend) waitAndReopen() {
	select {
	case <-b.done:
		return
	case <-time.After(b.retry):
	}
	name := b.find()
	if name == "" {
		return
	}
	p, err := b.reopen(name)
	if err != nil {
		return // not ready yet (driver still loading, port busy, …)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed() { // Close ran while we were opening
		_ = p.Close()
		return
	}
	b.port, b.name, b.checked = p, name, time.Now()
	b.notice = []byte(fmt.Sprintf("\x1b[32m[reconnected: %s]\x1b[0m\r\n", name))
}

// Write translates xterm's Enter (CR) into the configured line ending.
func (b *backend) Write(p []byte) (int, error) {
	data := p
	if b.enter != "\r" {
		data = []byte(strings.ReplaceAll(string(p), "\r", b.enter))
	}
	return b.WriteRaw(data, len(p))
}

// WriteRaw sends bytes as they are (hex send): no Enter translation.
// n is what to report as written.
func (b *backend) WriteRaw(data []byte, n int) (int, error) {
	b.mu.Lock()
	port := b.port
	b.mu.Unlock()
	if port == nil {
		return 0, errors.New("serial device is disconnected")
	}
	if _, err := port.Write(data); err != nil {
		return 0, err
	}
	return n, nil
}

func (b *backend) Resize(int, int) error { return nil }

func (b *backend) Wait() error {
	<-b.done
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

// setErr records why the port died (e.g. unplugged). Errors after a
// deliberate Close are not reported.
func (b *backend) setErr(err error) {
	if b.closed() {
		return
	}
	b.mu.Lock()
	if b.err == nil {
		b.err = err
	}
	b.mu.Unlock()
	b.Close()
}

func (b *backend) Close() error {
	var err error
	b.closeOnce.Do(func() {
		close(b.done)
		b.mu.Lock()
		port := b.port
		b.mu.Unlock()
		if port != nil {
			err = port.Close()
		}
	})
	return err
}
