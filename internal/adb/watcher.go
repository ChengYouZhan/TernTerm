package adb

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"

	"ternterm/internal/device"
	"ternterm/internal/osutil"
)

// Watcher keeps the registry's ADB device list current using the
// "host:track-devices-l" service: the server pushes a new list on every
// plug/unplug/state change, so no polling is needed.
//
// If no server is listening and `adb` is on PATH, it runs `adb start-server` once.
type Watcher struct {
	reg    *device.Registry
	addr   string
	done   chan struct{}
	cancel context.CancelFunc
}

func NewWatcher(reg *device.Registry, addr string) *Watcher {
	return &Watcher{reg: reg, addr: addr}
}

func (w *Watcher) Start(ctx context.Context) error {
	ctx, w.cancel = context.WithCancel(ctx)
	w.done = make(chan struct{})
	go w.loop(ctx)
	return nil
}

func (w *Watcher) Stop() error {
	if w.cancel != nil {
		w.cancel()
		<-w.done
	}
	w.reg.Replace(device.KindADB, nil)
	return nil
}

func (w *Watcher) loop(ctx context.Context) {
	defer close(w.done)
	triedStart := false
	for {
		err := w.track(ctx)
		if ctx.Err() != nil {
			return
		}
		w.reg.Replace(device.KindADB, nil)
		if !triedStart {
			triedStart = true
			if p, lerr := osutil.LookPath("adb"); lerr == nil {
				log.Printf("adb: %v; running %s start-server", err, p)
				_ = exec.CommandContext(ctx, p, "start-server").Run()
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (w *Watcher) track(ctx context.Context) error {
	c, err := dial(ctx, w.addr)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	defer c.Close()

	if err := c.call("host:track-devices-l"); err != nil {
		return err
	}
	for {
		payload, err := adbReadMsg(c.r)
		if err != nil {
			return err
		}
		w.reg.Replace(device.KindADB, parseDevicesL(payload))
	}
}

// parseDevicesL parses `adb devices -l` style lines:
//
//	R58M12345  device usb:1-1 product:x model:Pixel_7 device:panther transport_id:3
func parseDevicesL(s string) []device.Device {
	var out []device.Device
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		d := device.Device{ID: f[0], Kind: device.KindADB, Name: f[0], State: f[1], Props: map[string]string{}}
		for _, kv := range f[2:] {
			if k, v, ok := strings.Cut(kv, ":"); ok {
				d.Props[k] = v
			}
		}
		if m := d.Props["model"]; m != "" {
			d.Name = strings.ReplaceAll(m, "_", " ") + " (" + f[0] + ")"
		}
		out = append(out, d)
	}
	return out
}
