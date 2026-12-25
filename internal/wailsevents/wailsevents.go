// Package wailsevents sends backend events to the UI through the Wails
// runtime. It is separate from package events so the Android build, which has
// no Wails, does not compile it (GOOS=android also matches Wails' Linux files).
package wailsevents

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Emitter emits through the Wails runtime once the app context is bound.
// Events emitted before Bind are dropped.
type Emitter struct {
	mu  sync.RWMutex
	ctx context.Context
}

func (w *Emitter) Bind(ctx context.Context) {
	w.mu.Lock()
	w.ctx = ctx
	w.mu.Unlock()
}

func (w *Emitter) Emit(name string, data ...any) {
	w.mu.RLock()
	ctx := w.ctx
	w.mu.RUnlock()
	if ctx != nil {
		runtime.EventsEmit(ctx, name, data...)
	}
}
