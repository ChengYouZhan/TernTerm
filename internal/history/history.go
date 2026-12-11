// Package history is the "history" module: the commands sent in terminal
// tabs, kept per machine (an SSH user@host:port, an ADB device, a serial
// adapter, or "local"), with favorites the user pins and orders. The UI
// captures a command when Enter is pressed; this package only stores it.
//
// Commands are saved in history.json next to config.json, in plain text
// like a shell's own history file. Commands typed with a leading space are
// not recorded (the same rule as bash's HISTCONTROL=ignorespace), which is
// the way to keep e.g. `mysql -pSECRET` out of it.
package history

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ternterm/internal/events"
)

// EventChanged carries the machine key whose list changed.
const EventChanged = "history:changed"

const (
	maxPerMachine = 500  // non-favorite entries kept per machine
	maxLen        = 4096 // longer "commands" are pastes, not worth keeping
)

type Entry struct {
	Cmd   string `json:"cmd"`
	Count int    `json:"count"`
	Last  int64  `json:"last"` // unix milliseconds of the last use
	// Fav is the 1-based favorite position (Ctrl+1 sends #1); 0 = not one.
	Fav int `json:"fav,omitempty"`
}

type Module struct {
	path string
	emit events.Emitter
	now  func() time.Time

	mu     sync.Mutex
	saveMu sync.Mutex // orders file writes; taken while mu is held
	on     bool
	data   map[string][]Entry // by machine key
}

func New(path string, emit events.Emitter) *Module {
	return &Module{path: path, emit: emit, now: time.Now, data: map[string][]Entry{}}
}

func (*Module) ID() string           { return "history" }
func (*Module) Name() string         { return "Command History" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	data := map[string][]Entry{}
	b, err := os.ReadFile(m.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &data); err != nil {
			// Keep the damaged file for the user instead of overwriting it.
			bad := m.path + ".bad"
			log.Printf("history: %s is damaged (%v); moved to %s", m.path, err, bad)
			_ = os.Rename(m.path, bad)
			data = map[string][]Entry{}
		}
	}
	m.data, m.on = data, true
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	m.mu.Unlock()
	return nil
}

var errOff = errors.New("Command History module is disabled")

// Add records one command run on machine. Disabled module, empty or
// space-prefixed commands are ignored without error.
func (m *Module) Add(machine, cmd string) error {
	if machine == "" || strings.HasPrefix(cmd, " ") {
		return nil
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || len(cmd) > maxLen || strings.ContainsAny(cmd, "\r\n") {
		return nil
	}
	m.mu.Lock()
	if !m.on {
		m.mu.Unlock()
		return nil
	}
	list := m.data[machine]
	now := m.now().UnixMilli()
	found := false
	for i := range list {
		if list[i].Cmd == cmd {
			list[i].Count++
			list[i].Last = now
			found = true
			break
		}
	}
	if !found {
		list = append(list, Entry{Cmd: cmd, Count: 1, Last: now})
	}
	m.data[machine] = prune(list)
	return m.saveAndNotify(machine)
}

// prune drops the least recently used non-favorites over the limit.
func prune(list []Entry) []Entry {
	plain := 0
	for _, e := range list {
		if e.Fav == 0 {
			plain++
		}
	}
	if plain <= maxPerMachine {
		return list
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Last < list[j].Last })
	out := list[:0]
	for _, e := range list {
		if e.Fav == 0 && plain > maxPerMachine {
			plain--
			continue
		}
		out = append(out, e)
	}
	return out
}

// List returns favorites in their order, then the rest, most recent first.
func (m *Module) List(machine string) ([]Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.on {
		return nil, errOff
	}
	list := append([]Entry{}, m.data[machine]...)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch {
		case a.Fav != 0 && b.Fav != 0:
			return a.Fav < b.Fav
		case a.Fav != 0 || b.Fav != 0:
			return a.Fav != 0
		default:
			return a.Last > b.Last
		}
	})
	return list, nil
}

// SetFavorite pins cmd (as the last favorite) or unpins it. Pinning a
// command that was never run adds it.
func (m *Module) SetFavorite(machine, cmd string, fav bool) error {
	cmd = strings.TrimSpace(cmd)
	return m.change(machine, func(list []Entry) ([]Entry, error) {
		i := index(list, cmd)
		if i < 0 {
			if !fav || cmd == "" {
				return list, nil
			}
			list = append(list, Entry{Cmd: cmd, Last: m.now().UnixMilli()})
			i = len(list) - 1
		}
		if fav && list[i].Fav == 0 {
			list[i].Fav = len(favorites(list)) + 1
		} else if !fav {
			list[i].Fav = 0
			renumber(favorites(list))
		}
		return list, nil
	})
}

// MoveFavorite moves a favorite to the 1-based position to.
func (m *Module) MoveFavorite(machine, cmd string, to int) error {
	return m.change(machine, func(list []Entry) ([]Entry, error) {
		i := index(list, cmd)
		if i < 0 || list[i].Fav == 0 {
			return list, errors.New("not a favorite")
		}
		favs := favorites(list)
		from := list[i].Fav - 1
		to = max(0, min(to-1, len(favs)-1))
		p := favs[from]
		favs = append(favs[:from], favs[from+1:]...)
		favs = append(favs[:to], append([]*Entry{p}, favs[to:]...)...)
		renumber(favs)
		return list, nil
	})
}

// Delete forgets one command (also a favorite).
func (m *Module) Delete(machine, cmd string) error {
	return m.change(machine, func(list []Entry) ([]Entry, error) {
		if i := index(list, cmd); i >= 0 {
			list = append(list[:i], list[i+1:]...)
			renumber(favorites(list))
		}
		return list, nil
	})
}

// Clear forgets a machine's history but keeps its favorites.
func (m *Module) Clear(machine string) error {
	return m.change(machine, func(list []Entry) ([]Entry, error) {
		out := list[:0]
		for _, e := range list {
			if e.Fav != 0 {
				out = append(out, e)
			}
		}
		return out, nil
	})
}

// ExportFavorites returns pinned favorite commands per machine (ordered by fav rank).
func (m *Module) ExportFavorites() map[string][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]string{}
	for machine, list := range m.data {
		var favs []Entry
		for _, e := range list {
			if e.Fav > 0 {
				favs = append(favs, e)
			}
		}
		if len(favs) == 0 {
			continue
		}
		sort.Slice(favs, func(i, j int) bool { return favs[i].Fav < favs[j].Fav })
		cmds := make([]string, len(favs))
		for i, e := range favs {
			cmds[i] = e.Cmd
		}
		out[machine] = cmds
	}
	return out
}

// ImportFavorites restores favorite commands per machine.
func (m *Module) ImportFavorites(favs map[string][]string, merge bool) error {
	for machine, cmds := range favs {
		if !merge {
			_ = m.change(machine, func([]Entry) ([]Entry, error) { return nil, nil })
		}
		for _, cmd := range cmds {
			_ = m.Add(machine, cmd)
			if err := m.SetFavorite(machine, cmd, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Module) change(machine string, f func([]Entry) ([]Entry, error)) error {
	m.mu.Lock()
	if !m.on {
		m.mu.Unlock()
		return errOff
	}
	list, err := f(m.data[machine])
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if len(list) == 0 {
		delete(m.data, machine)
	} else {
		m.data[machine] = list
	}
	return m.saveAndNotify(machine)
}

func index(list []Entry, cmd string) int {
	for i := range list {
		if list[i].Cmd == cmd {
			return i
		}
	}
	return -1
}

// favorites returns pointers to the favorite entries in Fav order.
func favorites(list []Entry) []*Entry {
	var out []*Entry
	for i := range list {
		if list[i].Fav != 0 {
			out = append(out, &list[i])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Fav < out[j].Fav })
	return out
}

func renumber(favs []*Entry) {
	for i, e := range favs {
		e.Fav = i + 1
	}
}

// saveAndNotify writes the file (temp file + rename, so a crash never
// leaves half a file) and tells the UI. Called with m.mu held; unlocks it.
func (m *Module) saveAndNotify(machine string) error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	b, err := json.Marshal(m.data)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.path); err != nil {
		return err
	}
	m.emit.Emit(EventChanged, machine)
	return nil
}
