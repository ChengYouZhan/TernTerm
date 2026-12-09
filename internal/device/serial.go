package device

import (
	"context"
	"log"
	"strings"
	"time"

	"go.bug.st/serial/enumerator"
)

// SerialWatcher is the "serial" module's device side: it polls the OS port
// list. Polling every 2s is cheap and catches everything; OS hot-plug
// notifications (WM_DEVICECHANGE / udev) can be added later for lower latency.
type SerialWatcher struct {
	// Extra devices are listed after every scan (the dev loopback port).
	Extra    []Device
	reg      *Registry
	interval time.Duration
	done     chan struct{}
}

func NewSerialWatcher(reg *Registry) *SerialWatcher {
	return &SerialWatcher{reg: reg, interval: 2 * time.Second}
}

func (*SerialWatcher) ID() string           { return "serial" }
func (*SerialWatcher) Name() string         { return "Serial Console" }
func (*SerialWatcher) DefaultEnabled() bool { return true }

func (w *SerialWatcher) Start(ctx context.Context) error {
	w.done = make(chan struct{})
	go func() {
		defer close(w.done)
		t := time.NewTicker(w.interval)
		defer t.Stop()
		for {
			w.scan()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

func (w *SerialWatcher) Stop() error {
	if w.done != nil {
		<-w.done
	}
	w.reg.Replace(KindSerial, nil)
	return nil
}

func (w *SerialWatcher) scan() {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		log.Printf("serial: enumerate: %v", err)
		return
	}
	list := make([]Device, 0, len(ports))
	for _, p := range ports {
		d := Device{ID: p.Name, Kind: KindSerial, Name: p.Name, State: "available"}
		if p.IsUSB {
			d.Props = map[string]string{
				"vid": strings.ToUpper(p.VID),
				"pid": strings.ToUpper(p.PID),
			}
			if p.SerialNumber != "" {
				d.Props["serial"] = p.SerialNumber
			}
			if p.Product != "" {
				d.Name = p.Name + " — " + p.Product
			}
		}
		list = append(list, d)
	}
	list = append(list, w.Extra...)
	w.reg.Replace(KindSerial, list)
}
