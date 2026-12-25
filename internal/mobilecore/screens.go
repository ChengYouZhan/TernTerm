package mobilecore

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"ternterm/internal/terminal"
)

// maxReplay is how much recent output is kept per session. Android may
// destroy the WebView while the connection lives on; the new one redraws
// from this.
const maxReplay = 512 << 10

// Servers often send output in tiny packets, and handing each one to the
// WebView on its own is slow. The first piece goes out at once, so typing
// feels immediate; what follows within sendEvery is sent together.
const (
	sendEvery  = 8 * time.Millisecond
	maxPending = 64 << 10 // more than this waiting slows the session down
)

const (
	dataPrefix = "term:data:"
	exitPrefix = "term:exit:"
)

// Session is one terminal tab. An ended one stays, so its last output can
// still be read, until the user closes the tab.
type Session struct {
	terminal.Info
	Exited bool   `json:"exited"`
	Reason string `json:"reason"`
}

// Output is a piece of terminal output. End counts all bytes the session has
// produced up to and including it, so the UI can skip what Replay returned.
type Output struct {
	Data string `json:"data"` // base64
	End  int64  `json:"end"`
}

type screen struct {
	Session
	buf     []byte
	end     int64
	pending []byte // recorded, not yet sent
	pumping bool
}

// screens is the core's event emitter: it records terminal output on its way
// to the UI.
type screens struct {
	send   func(name, payload string)
	onExit func(id string)
	mu     sync.Mutex
	moved  *sync.Cond // pending output was taken, or a pump or tab ended
	order  []string
	byID   map[string]*screen
}

func newScreens(send func(name, payload string), onExit func(id string)) *screens {
	s := &screens{send: send, onExit: onExit, byID: map[string]*screen{}}
	s.moved = sync.NewCond(&s.mu)
	return s
}

func (s *screens) add(i terminal.Info) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[i.ID] = &screen{Session: Session{Info: i}}
	s.order = append(s.order, i.ID)
}

func (s *screens) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
	s.moved.Broadcast()
	s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
}

func (s *screens) list() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.byID[id].Session)
	}
	return out
}

func (s *screens) replay(id string) (Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, ok := s.byID[id]
	if !ok {
		return Output{}, errors.New("this session is closed")
	}
	return Output{Data: base64.StdEncoding.EncodeToString(sc.buf), End: sc.end}, nil
}

// Emit implements events.Emitter.
func (s *screens) Emit(name string, data ...any) {
	var payload any
	if len(data) > 0 {
		payload = data[0]
	}
	if id, ok := strings.CutPrefix(name, dataPrefix); ok {
		str, _ := payload.(string)
		s.output(id, str)
		return
	}
	if id, ok := strings.CutPrefix(name, exitPrefix); ok {
		reason, _ := payload.(string)
		s.mu.Lock()
		if sc := s.byID[id]; sc != nil {
			for sc.pumping && s.byID[id] == sc {
				s.moved.Wait() // the last output comes before the exit
			}
			sc.Exited, sc.Reason = true, reason
		}
		s.mu.Unlock()
		defer s.onExit(id)
	}
	s.sendJSON(name, payload)
}

func (s *screens) sendJSON(name string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// Never called with the lock held: send may block until the UI catches up.
	s.send(name, string(b))
}

// output records a piece of output and queues it for the UI.
func (s *screens) output(id, b64 string) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := s.byID[id]
	for sc != nil && len(sc.pending) >= maxPending && s.byID[id] == sc {
		s.moved.Wait()
	}
	if sc == nil || s.byID[id] != sc {
		return // the tab was closed
	}
	sc.record(raw)
	sc.pending = append(sc.pending, raw...)
	if !sc.pumping {
		sc.pumping = true
		go s.pump(id, sc)
	}
}

// pump sends a session's pending output until there is none left.
func (s *screens) pump(id string, sc *screen) {
	for {
		s.mu.Lock()
		if len(sc.pending) == 0 || s.byID[id] != sc {
			sc.pumping = false
			s.moved.Broadcast()
			s.mu.Unlock()
			return
		}
		// Everything recorded so far is in pending, so it ends at sc.end.
		out := Output{Data: base64.StdEncoding.EncodeToString(sc.pending), End: sc.end}
		sc.pending = sc.pending[:0]
		s.moved.Broadcast()
		s.mu.Unlock()
		s.sendJSON(dataPrefix+id, out)
		time.Sleep(sendEvery)
	}
}

// record keeps output for replay. The caller holds the lock.
func (sc *screen) record(raw []byte) {
	sc.end += int64(len(raw))
	sc.buf = append(sc.buf, raw...)
	if len(sc.buf) > maxReplay {
		// Cut well below the limit so this copy is rare, and at a line start
		// so the replay doesn't begin inside an escape sequence.
		tail := sc.buf[len(sc.buf)-maxReplay*3/4:]
		if i := bytes.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		}
		sc.buf = append([]byte(nil), tail...)
	}
}
