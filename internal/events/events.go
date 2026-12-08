// Package events decouples backend services from the Wails runtime so they
// can push data to the UI (and be unit-tested without a window).
package events

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Emitter sends a named event with a payload to the frontend.
type Emitter interface {
	Emit(name string, data ...any)
}

// Wails emits through the Wails runtime once the app context is bound.
// Events emitted before Bind are dropped.
type Wails struct {
	mu  sync.RWMutex
	ctx context.Context
}

func (w *Wails) Bind(ctx context.Context) {
	w.mu.Lock()
	w.ctx = ctx
	w.mu.Unlock()
}

func (w *Wails) Emit(name string, data ...any) {
	w.mu.RLock()
	ctx := w.ctx
	w.mu.RUnlock()
	if ctx != nil {
		runtime.EventsEmit(ctx, name, data...)
	}
}

// Nop discards events (for tests).
type Nop struct{}

func (Nop) Emit(string, ...any) {}
