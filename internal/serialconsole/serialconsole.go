// Package serialconsole is the "serial" module: it lists serial ports (via
// device.SerialWatcher) and opens them as terminal sessions.
package serialconsole

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"

	"freextern/internal/device"
	"freextern/internal/terminal"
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
}

func Defaults(port string) Options {
	return Options{Port: port, Baud: 115200, DataBits: 8, Parity: "none", StopBits: "1", Enter: "cr", DTR: true, RTS: true}
}

type Module struct {
	watcher *device.SerialWatcher
	terms   *terminal.Manager
	mu      sync.Mutex
	on      bool
}

func New(reg *device.Registry, terms *terminal.Manager) *Module {
	return &Module{watcher: device.NewSerialWatcher(reg), terms: terms}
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
	mode, err := o.mode()
	if err != nil {
		return terminal.Info{}, err
	}
	p, err := serial.Open(o.Port, mode)
	if err != nil {
		return terminal.Info{}, fmt.Errorf("open %s: %w", o.Port, err)
	}
	// A short timeout lets Read notice Close on every platform.
	_ = p.SetReadTimeout(200 * time.Millisecond)
	be := &backend{port: p, enter: enterSeq(o.Enter), done: make(chan struct{})}
	title := fmt.Sprintf("%s @ %d", o.Port, o.Baud)
	return m.terms.Attach(Kind, title, be), nil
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

type backend struct {
	port      serial.Port
	enter     string
	done      chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	err       error
}

func (b *backend) Read(p []byte) (int, error) {
	for {
		n, err := b.port.Read(p)
		if err != nil {
			b.setErr(err)
			return n, err
		}
		if n > 0 {
			return n, nil
		}
		select {
		case <-b.done:
			return 0, io.EOF
		default: // read timeout, keep waiting
		}
	}
}

// Write translates xterm's Enter (CR) into the configured line ending.
func (b *backend) Write(p []byte) (int, error) {
	data := p
	if b.enter != "\r" {
		data = []byte(strings.ReplaceAll(string(p), "\r", b.enter))
	}
	if _, err := b.port.Write(data); err != nil {
		return 0, err
	}
	return len(p), nil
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
	select {
	case <-b.done:
		return
	default:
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
		err = b.port.Close()
	})
	return err
}
