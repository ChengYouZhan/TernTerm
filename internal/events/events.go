// Package events decouples backend services from the UI runtime (Wails on
// the desktop, a WebView bridge on Android) so they can push data to the UI
// and be unit-tested without a window.
package events

// Emitter sends a named event with a payload to the frontend.
type Emitter interface {
	Emit(name string, data ...any)
}

// Nop discards events (for tests).
type Nop struct{}

func (Nop) Emit(string, ...any) {}
