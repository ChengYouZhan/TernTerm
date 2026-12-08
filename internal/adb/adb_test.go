package adb

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"strings"
	"testing"

	"freextern/internal/device"
)

func TestParseDevicesL(t *testing.T) {
	in := "R58M12345\tdevice usb:1-1 product:panther model:Pixel_7 device:panther transport_id:3\n" +
		"emulator-5554\toffline transport_id:4\n"
	got := parseDevicesL(in)
	if len(got) != 2 {
		t.Fatalf("got %d devices, want 2", len(got))
	}
	if got[0].Name != "Pixel 7 (R58M12345)" || got[0].State != "device" || got[0].Props["transport_id"] != "3" {
		t.Errorf("first device = %+v", got[0])
	}
	if got[1].ID != "emulator-5554" || got[1].State != "offline" || got[1].Kind != device.KindADB {
		t.Errorf("second device = %+v", got[1])
	}
}

func TestADBFraming(t *testing.T) {
	var buf bytes.Buffer
	if err := adbRequest(&buf, "host:track-devices-l"); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "0014host:track-devices-l" {
		t.Errorf("request = %q", buf.String())
	}
	r := bufio.NewReader(strings.NewReader("OKAY0005hello"))
	if err := adbStatus(r); err != nil {
		t.Fatal(err)
	}
	if msg, err := adbReadMsg(r); err != nil || msg != "hello" {
		t.Errorf("msg = %q, %v", msg, err)
	}
	r = bufio.NewReader(strings.NewReader("FAIL0004nope"))
	if err := adbStatus(r); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("FAIL status err = %v", err)
	}
}

// A fake device side of a shell v2 stream: stdout, stderr, then exit 3.
func TestShellV2Demux(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	gotStdin := make(chan string, 1)
	go func() {
		defer server.Close()
		// Device first receives the typed command, then answers.
		id, data, err := readPacket(server)
		if err != nil || id != idStdin {
			gotStdin <- "bad packet"
			return
		}
		gotStdin <- string(data)
		writePacket(server, idStdout, []byte("hello "))
		writePacket(server, idStderr, []byte("world"))
		writePacket(server, idExit, []byte{3})
	}()
	sh := &shell{c: &conn{Conn: client, r: bufio.NewReader(client)}, v2: true}
	if _, err := sh.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	if got := <-gotStdin; got != "ls\r" {
		t.Errorf("stdin = %q", got)
	}
	out, err := io.ReadAll(sh)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "hello world" {
		t.Errorf("output = %q", out)
	}
	if err := sh.Wait(); err == nil || !strings.Contains(err.Error(), "3") {
		t.Errorf("Wait = %v, want exit status 3", err)
	}
}
