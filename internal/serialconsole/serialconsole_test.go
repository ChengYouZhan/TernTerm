package serialconsole

import (
	"testing"

	"go.bug.st/serial"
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
