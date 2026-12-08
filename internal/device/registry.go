// Package device keeps the live list of attached devices (serial ports,
// ADB devices). Watchers report full snapshots per source; the registry
// diffs them and pushes "devices:changed" to the UI only on real changes.
package device

import (
	"reflect"
	"sort"
	"sync"

	"freextern/internal/events"
)

type Kind string

const (
	KindSerial Kind = "serial"
	KindADB    Kind = "adb"
)

type Device struct {
	// ID is unique within Kind: COM3, /dev/ttyUSB0, or an ADB serial.
	ID    string            `json:"id"`
	Kind  Kind              `json:"kind"`
	Name  string            `json:"name"`
	State string            `json:"state,omitempty"`
	Props map[string]string `json:"props,omitempty"`
}

// EventChanged carries the full device list ([]Device).
const EventChanged = "devices:changed"

type Registry struct {
	emit events.Emitter
	mu   sync.Mutex
	by   map[Kind][]Device
}

func NewRegistry(emit events.Emitter) *Registry {
	return &Registry{emit: emit, by: map[Kind][]Device{}}
}

// Replace sets the full snapshot for one kind. nil clears it.
func (r *Registry) Replace(kind Kind, list []Device) {
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	r.mu.Lock()
	old := r.by[kind]
	if len(old) == 0 && len(list) == 0 || reflect.DeepEqual(old, list) {
		r.mu.Unlock()
		return
	}
	if len(list) == 0 {
		delete(r.by, kind)
	} else {
		r.by[kind] = list
	}
	all := r.allLocked()
	r.mu.Unlock()
	r.emit.Emit(EventChanged, all)
}

func (r *Registry) All() []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allLocked()
}

func (r *Registry) allLocked() []Device {
	out := []Device{}
	for _, k := range []Kind{KindSerial, KindADB} {
		out = append(out, r.by[k]...)
	}
	return out
}
