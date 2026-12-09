package serialconsole

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"

	"ternterm/internal/device"
	"ternterm/internal/events"
)

// fakePort is a serial.Port fed from a channel. Closing unplug makes Read
// fail the way a removed USB adapter does. Methods the backend never calls
// are left to the embedded nil interface (they would panic).
type fakePort struct {
	serial.Port
	in      chan []byte
	unplug  chan struct{}
	mu      sync.Mutex
	written bytes.Buffer
	closed  bool
	silent  bool // after unplug, keep timing out instead of failing
}

func newFakePort() *fakePort {
	return &fakePort{in: make(chan []byte, 8), unplug: make(chan struct{})}
}

func (f *fakePort) Read(p []byte) (int, error) {
	select {
	case b := <-f.in:
		return copy(p, b), nil
	case <-f.unplug:
		if f.silent {
			time.Sleep(5 * time.Millisecond)
			return 0, nil
		}
		return 0, errors.New("device not functioning")
	case <-time.After(5 * time.Millisecond):
		return 0, nil
	}
}

func (f *fakePort) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written.Write(p)
}

func (f *fakePort) SetReadTimeout(time.Duration) error { return nil }

func (f *fakePort) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakePort) wrote() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written.String()
}

// rig is a module whose ports are fakes: ports[name] is what opening name
// returns (missing = "not found").
type rig struct {
	m     *Module
	reg   *device.Registry
	mu    sync.Mutex
	ports map[string]*fakePort
}

func newRig() *rig {
	r := &rig{reg: device.NewRegistry(events.Nop{}), ports: map[string]*fakePort{}}
	r.m = New(r.reg, nil)
	r.m.retry, r.m.check = 5*time.Millisecond, 5*time.Millisecond
	r.m.open = func(name string, _ *serial.Mode) (serial.Port, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		p := r.ports[name]
		if p == nil {
			return nil, errors.New("not found")
		}
		delete(r.ports, name) // one open per plug-in
		return p, nil
	}
	return r
}

func (r *rig) plug(name, serialNo string, p *fakePort) {
	r.mu.Lock()
	r.ports[name] = p
	r.mu.Unlock()
	props := map[string]string{"vid": "0403", "pid": "6001"}
	if serialNo != "" {
		props["serial"] = serialNo
	}
	r.reg.Replace(device.KindSerial, []device.Device{{ID: name, Kind: device.KindSerial, Name: name, Props: props}})
}

func (r *rig) unplugAll() { r.reg.Replace(device.KindSerial, nil) }

// readUntil reads from b until the collected output contains want.
func readUntil(t *testing.T, b *backend, want string) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		var all strings.Builder
		buf := make([]byte, 256)
		for {
			n, err := b.Read(buf)
			all.Write(buf[:n])
			if strings.Contains(all.String(), want) || err != nil {
				got <- all.String()
				return
			}
		}
	}()
	select {
	case s := <-got:
		if !strings.Contains(s, want) {
			t.Fatalf("output %q does not contain %q", s, want)
		}
		return s
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
		return ""
	}
}

func TestReconnectAfterUnplugByUSBSerial(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("/dev/ttyUSB0", "A123", p1)
	o := Defaults("/dev/ttyUSB0")
	o.Enter = "crlf"
	b, err := r.m.newBackend(o)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	p1.in <- []byte("boot ok")
	readUntil(t, b, "boot ok")

	// Unplug: the tab must stay open and say it is waiting.
	r.unplugAll()
	close(p1.unplug)
	readUntil(t, b, "disconnected")
	if _, err := b.Write([]byte("x")); err == nil {
		t.Error("write while disconnected should fail")
	}

	// The same adapter comes back under a new name (Linux renumbering).
	p2 := newFakePort()
	r.plug("/dev/ttyUSB1", "A123", p2)
	readUntil(t, b, "reconnected: /dev/ttyUSB1")
	p2.in <- []byte("login:")
	readUntil(t, b, "login:")

	if _, err := b.Write([]byte("root\r")); err != nil {
		t.Fatal(err)
	}
	if got := p2.wrote(); got != "root\r\n" {
		t.Errorf("wrote %q, want Enter translated to CRLF", got)
	}
	if !p1.closed {
		t.Error("the dead port was not closed")
	}
}

func TestReconnectOtherAdapterIsIgnored(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("COM4", "A123", p1)
	b, err := r.m.newBackend(Defaults("COM4"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r.unplugAll()
	close(p1.unplug)
	readUntil(t, b, "disconnected")

	// A different adapter takes the same name: not ours.
	r.plug("COM4", "B999", newFakePort())
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	port := b.port
	b.mu.Unlock()
	if port != nil {
		t.Fatal("reconnected to a different adapter")
	}
}

func TestReconnectByNameWithoutSerialNumber(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("COM3", "", p1)
	b, err := r.m.newBackend(Defaults("COM3"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r.unplugAll()
	close(p1.unplug)
	readUntil(t, b, "disconnected")
	r.plug("COM3", "", newFakePort())
	readUntil(t, b, "reconnected: COM3")
}

// Some drivers only time out after an unplug; the device list is the hint.
func TestRemovalDetectedFromDeviceList(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	p1.silent = true
	r.plug("COM5", "S1", p1)
	b, err := r.m.newBackend(Defaults("COM5"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	close(p1.unplug)
	r.unplugAll()
	readUntil(t, b, "device removed")
}

func TestCloseWhileWaitingEndsCleanly(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("COM4", "A123", p1)
	b, err := r.m.newBackend(Defaults("COM4"))
	if err != nil {
		t.Fatal(err)
	}
	r.unplugAll()
	close(p1.unplug)
	readUntil(t, b, "disconnected")

	b.Close()
	done := make(chan error, 1)
	go func() {
		_, err := b.Read(make([]byte, 16))
		done <- err
	}()
	select {
	case err := <-done:
		if err != io.EOF {
			t.Errorf("Read after Close = %v, want EOF", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Read did not return after Close")
	}
	if err := b.Wait(); err != nil {
		t.Errorf("Wait = %v, want nil after a deliberate close", err)
	}
}

func TestNoReconnectEndsSession(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("COM4", "A123", p1)
	o := Defaults("COM4")
	o.Reconnect = false
	b, err := r.m.newBackend(o)
	if err != nil {
		t.Fatal(err)
	}
	close(p1.unplug)
	if _, err := b.Read(make([]byte, 16)); err == nil {
		t.Fatal("Read should fail when reconnect is off")
	}
	if err := b.Wait(); err == nil {
		t.Error("Wait should report why the port died")
	}
}

func TestWriteRawSkipsEnterTranslation(t *testing.T) {
	r := newRig()
	p1 := newFakePort()
	r.plug("COM4", "", p1)
	o := Defaults("COM4")
	o.Enter = "crlf"
	b, err := r.m.newBackend(o)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.WriteRaw([]byte{0xAA, '\r', 0xFF}, 3); err != nil {
		t.Fatal(err)
	}
	if got := p1.wrote(); got != "\xaa\r\xff" {
		t.Errorf("wrote %q", got)
	}
}
