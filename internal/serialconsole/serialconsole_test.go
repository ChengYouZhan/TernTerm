package serialconsole

import (
	"testing"

	"go.bug.st/serial"

	"ternterm/internal/device"
	"ternterm/internal/events"
	"ternterm/internal/terminal"
)

func TestModeMapping(t *testing.T) {
	o := Defaults("COM3")
	o.Parity, o.StopBits, o.DataBits = "even", "2", 7
	md, err := o.mode()
	if err != nil {
		t.Fatal(err)
	}
	if md.BaudRate != 115200 || md.DataBits != 7 || md.Parity != serial.EvenParity || md.StopBits != serial.TwoStopBits {
		t.Errorf("mode = %+v", md)
	}
	if !md.InitialStatusBits.DTR || !md.InitialStatusBits.RTS {
		t.Error("DTR/RTS should default on")
	}
	for _, bad := range []Options{{Port: "", Baud: 9600}, {Port: "COM1", Baud: 0}, {Port: "COM1", Baud: 9600, Parity: "x"}} {
		if _, err := bad.mode(); err == nil {
			t.Errorf("expected error for %+v", bad)
		}
	}
}

func TestEnterSeq(t *testing.T) {
	for in, want := range map[string]string{"cr": "\r", "lf": "\n", "crlf": "\r\n", "": "\r"} {
		if got := enterSeq(in); got != want {
			t.Errorf("enterSeq(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckPortOpenHereAndLoopback(t *testing.T) {
	terms := terminal.NewManager(events.Nop{})
	reg := device.NewRegistry(events.Nop{})
	m := New(reg, terms)
	m.addLoopback()

	if st := m.CheckPort("LOOP0"); st.Status != "available" {
		t.Fatalf("expected LOOP0 available, got %+v", st)
	}
	m.mu.Lock()
	m.on = true
	m.mu.Unlock()
	info, err := m.Open(Defaults("LOOP0"))
	if err != nil {
		t.Fatal(err)
	}
	defer terms.Close(info.ID)

	if st := m.CheckPort("LOOP0"); st.Status != "open_here" {
		t.Fatalf("expected LOOP0 open_here, got %+v", st)
	}
}
