package mcp

import (
	"sync"
	"time"
)

const maxActivityEntries = 300

// AgentSession records a device/terminal session opened or operated by an Agent.
type AgentSession struct {
	SessionID     string `json:"sessionId"`
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	Machine       string `json:"machine"`
	AgentName     string `json:"agentName"`
	OpenedByAgent bool   `json:"openedByAgent"`
	ConnectedAt   int64  `json:"connectedAt"`
	ClosedAt      int64  `json:"closedAt,omitempty"`
	Active        bool   `json:"active"`
	CommandCount  int    `json:"commandCount"`
	LastCommand   string `json:"lastCommand,omitempty"`
}

// ActivityEntry is one auditable action performed (or attempted) by an Agent.
type ActivityEntry struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	AgentName string `json:"agentName"`
	Tool      string `json:"tool"`
	SessionID string `json:"sessionId,omitempty"`
	Target    string `json:"target,omitempty"`
	Command   string `json:"command,omitempty"`
	Sensitive bool   `json:"sensitive"`
	Status    string `json:"status"` // "pending" | "ok" | "error" | "denied" | "custom"
	Detail    string `json:"detail,omitempty"`
	UserNote  string `json:"userNote,omitempty"`
}

// ActivitySnapshot is pushed to the UI on "mcp:activity".
type ActivitySnapshot struct {
	Sessions []AgentSession    `json:"sessions"`
	Entries  []ActivityEntry   `json:"entries"`
	Pending  []ApprovalRequest `json:"pending"`
}

// StatusSnapshot is pushed to the UI on "mcp:status".
type StatusSnapshot struct {
	Running      bool     `json:"running"`
	ListenAddr   string   `json:"listenAddr"`
	Mode         string   `json:"mode"`
	Paused       bool     `json:"paused"`
	Token        string   `json:"token"`
	Port         int      `json:"port"`
	PendingCount int      `json:"pendingCount"`
	ActiveCount  int      `json:"activeCount"`
	Sensitive    []string `json:"sensitivePatterns"`
}

type activityStore struct {
	mu       sync.Mutex
	sessions map[string]*AgentSession
	sessOrd  []string
	entries  []ActivityEntry
}

func newActivityStore() *activityStore {
	return &activityStore{sessions: map[string]*AgentSession{}}
}

func (a *activityStore) touchSession(sessionID, kind, title, machine, agentName string, openedByAgent bool, cmd string) {
	if sessionID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[sessionID]
	if !ok {
		s = &AgentSession{
			SessionID:     sessionID,
			Kind:          kind,
			Title:         title,
			Machine:       machine,
			AgentName:     agentName,
			OpenedByAgent: openedByAgent,
			ConnectedAt:   time.Now().Unix(),
			Active:        true,
		}
		a.sessions[sessionID] = s
		a.sessOrd = append(a.sessOrd, sessionID)
	}
	if agentName != "" && s.AgentName == "" {
		s.AgentName = agentName
	}
	if cmd != "" {
		s.CommandCount++
		s.LastCommand = cmd
	}
}

func (a *activityStore) markClosed(sessionID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.sessions[sessionID]; ok && s.Active {
		s.Active = false
		s.ClosedAt = time.Now().Unix()
	}
}

func (a *activityStore) addEntry(e ActivityEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	if len(a.entries) > maxActivityEntries {
		a.entries = a.entries[len(a.entries)-maxActivityEntries:]
	}
}

func (a *activityStore) updateEntry(id, status, detail, userNote string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.entries) - 1; i >= 0; i-- {
		if a.entries[i].ID == id {
			a.entries[i].Status = status
			if detail != "" {
				a.entries[i].Detail = detail
			}
			if userNote != "" {
				a.entries[i].UserNote = userNote
			}
			return
		}
	}
}

func (a *activityStore) setEntrySessionID(id, sessionID string) {
	if id == "" || sessionID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.entries) - 1; i >= 0; i-- {
		if a.entries[i].ID == id {
			a.entries[i].SessionID = sessionID
			return
		}
	}
}

func (a *activityStore) clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = nil
	var keep []string
	for _, id := range a.sessOrd {
		if s := a.sessions[id]; s != nil && s.Active {
			keep = append(keep, id)
		} else {
			delete(a.sessions, id)
		}
	}
	a.sessOrd = keep
}

func (a *activityStore) snapshot(pending []ApprovalRequest) ActivitySnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	sessions := make([]AgentSession, 0, len(a.sessOrd))
	for i := len(a.sessOrd) - 1; i >= 0; i-- {
		if s := a.sessions[a.sessOrd[i]]; s != nil {
			sessions = append(sessions, *s)
		}
	}
	entries := make([]ActivityEntry, len(a.entries))
	// Return newest first for UI display.
	for i := range a.entries {
		entries[len(a.entries)-1-i] = a.entries[i]
	}
	return ActivitySnapshot{
		Sessions: sessions,
		Entries:  entries,
		Pending:  pending,
	}
}

func (a *activityStore) activeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, s := range a.sessions {
		if s.Active {
			n++
		}
	}
	return n
}
