package mcp

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"ternterm/internal/config"
	"ternterm/internal/sshterm"
)

// findSSHProfile looks up a saved SSH profile by exact ID, exact Name, or
// unambiguous case-insensitive Name.
func (m *Module) findSSHProfile(ref string) (config.SSHProfile, bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || m.deps.Store == nil {
		return config.SSHProfile{}, false, nil
	}
	profiles := m.deps.Store.SSHProfiles()

	// 1. Exact profile ID match.
	for _, p := range profiles {
		if p.ID == ref {
			return p, true, nil
		}
	}

	// 2. Exact profile Name match.
	var exact []config.SSHProfile
	for _, p := range profiles {
		if p.Name == ref {
			exact = append(exact, p)
		}
	}
	if len(exact) == 1 {
		return exact[0], true, nil
	}
	if len(exact) > 1 {
		return config.SSHProfile{}, false, fmt.Errorf("ambiguous SSH profile name %q (matches multiple profiles; use profile ID)", ref)
	}

	// 3. Unambiguous case-insensitive Name match.
	var fold []config.SSHProfile
	for _, p := range profiles {
		if strings.EqualFold(p.Name, ref) {
			fold = append(fold, p)
		}
	}
	if len(fold) == 1 {
		return fold[0], true, nil
	}
	if len(fold) > 1 {
		return config.SSHProfile{}, false, fmt.Errorf("ambiguous SSH profile name %q (matches multiple profiles; use exact name or profile ID)", ref)
	}

	return config.SSHProfile{}, false, nil
}

func profileMachine(p config.SSHProfile) string {
	port := p.Port
	if port == 0 {
		port = 22
	}
	return fmt.Sprintf("%s@%s:%d", p.User, p.Host, port)
}

func (m *Module) isLiveSSHSession(sid string) bool {
	if sid == "" || m.deps.Terms == nil || m.deps.SSH == nil {
		return false
	}
	if _, ok := m.deps.Terms.Get(sid); !ok {
		return false
	}
	_, err := m.deps.SSH.Client(sid)
	return err == nil
}

func (m *Module) findOpenProfileSession(p config.SSHProfile) (string, bool) {
	m.mu.Lock()
	cached := m.profileSessions[p.ID]
	m.mu.Unlock()
	if cached != "" {
		if m.isLiveSSHSession(cached) {
			return cached, true
		}
		m.mu.Lock()
		if m.profileSessions[p.ID] == cached {
			delete(m.profileSessions, p.ID)
		}
		m.mu.Unlock()
	}

	if m.deps.Terms == nil || m.deps.SSH == nil {
		return "", false
	}
	wantMachine := profileMachine(p)
	fallback := ""
	for _, s := range m.deps.Terms.ListDetailed() {
		if s.Kind != sshterm.Kind {
			continue
		}
		if _, err := m.deps.SSH.Client(s.ID); err != nil {
			continue
		}
		if s.Machine != wantMachine {
			continue
		}
		if p.Name != "" && s.Title == p.Name {
			m.recordProfileSession(p.ID, s.ID)
			return s.ID, true
		}
		if fallback == "" {
			fallback = s.ID
		}
	}
	if fallback != "" {
		m.recordProfileSession(p.ID, fallback)
		return fallback, true
	}
	return "", false
}

func (m *Module) recordProfileSession(profileID, sessionID string) {
	if profileID == "" || sessionID == "" {
		return
	}
	m.mu.Lock()
	if m.profileSessions == nil {
		m.profileSessions = map[string]string{}
	}
	m.profileSessions[profileID] = sessionID
	m.mu.Unlock()
}

func (m *Module) forgetSessionProfile(sessionID string) {
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	for pid, sid := range m.profileSessions {
		if sid == sessionID {
			delete(m.profileSessions, pid)
		}
	}
	m.mu.Unlock()
}

func (m *Module) profileConnectLock(profileID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profileLocks == nil {
		m.profileLocks = map[string]*sync.Mutex{}
	}
	lk, ok := m.profileLocks[profileID]
	if !ok {
		lk = &sync.Mutex{}
		m.profileLocks[profileID] = lk
	}
	return lk
}

// resolveSessionTarget resolves a sessionId or saved SSH profile name/ID to a
// live terminal session ID. Live session IDs always win immediately. When ref
// matches a saved SSH profile, an existing open session for that profile is
// reused; otherwise, if autoConnect is true, the profile is connected
// automatically and announced to the UI.
//
// If ref is neither a live session ID nor a saved SSH profile, ref is returned
// unchanged so callers produce their usual "session not found" errors.
func (m *Module) resolveSessionTarget(ref, agentName string, autoConnect bool) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	if m.deps.Terms != nil {
		if _, ok := m.deps.Terms.Get(ref); ok {
			return ref, nil
		}
	}
	p, ok, err := m.findSSHProfile(ref)
	if err != nil {
		return "", err
	}
	if !ok {
		if hint := m.availableTargetsHint(); hint != "" {
			return "", fmt.Errorf("unknown target %q not found (%s)", ref, hint)
		}
		return ref, nil
	}
	if sid, alive := m.findOpenProfileSession(p); alive {
		return sid, nil
	}
	if !autoConnect {
		name := p.Name
		if name == "" {
			name = p.ID
		}
		return "", fmt.Errorf("SSH profile %q is not connected", name)
	}
	return m.autoConnectProfile(p, agentName)
}

func (m *Module) autoConnectProfile(p config.SSHProfile, agentName string) (string, error) {
	if m.deps.SSH == nil {
		return "", errors.New("SSH module unavailable")
	}
	lk := m.profileConnectLock(p.ID)
	lk.Lock()
	defer lk.Unlock()

	if sid, alive := m.findOpenProfileSession(p); alive {
		return sid, nil
	}
	port := p.Port
	if port == 0 {
		port = 22
	}
	opts := sshterm.Options{
		ProfileID:    p.ID,
		Name:         p.Name,
		Host:         p.Host,
		Port:         port,
		User:         p.User,
		Auth:         p.Auth,
		KeyPath:      p.KeyPath,
		ProxyCommand: p.ProxyCommand,
		Cols:         100,
		Rows:         30,
	}
	res, err := m.deps.SSH.Connect(opts)
	if err != nil {
		return "", fmt.Errorf("auto-connect SSH profile %q: %w", p.Name, err)
	}
	if res.HostKey != nil {
		return "", fmt.Errorf("SSH host key verification required for %s (fingerprint %s); please trust this host manually in Ternterm first", res.HostKey.Host, res.HostKey.Fingerprint)
	}
	if res.Session == nil {
		return "", fmt.Errorf("auto-connect SSH profile %q: no session returned", p.Name)
	}
	m.recordProfileSession(p.ID, res.Session.ID)
	m.announceOpened(*res.Session, res.Session.ID, "", "", agentName)
	return res.Session.ID, nil
}

func (m *Module) availableTargetsHint() string {
	var parts []string
	if m.deps.Store != nil {
		profiles := m.deps.Store.SSHProfiles()
		if len(profiles) > 0 {
			names := make([]string, 0, len(profiles))
			for _, p := range profiles {
				n := p.Name
				if n == "" {
					n = p.Host
				}
				if n != "" {
					names = append(names, n)
				}
			}
			if len(names) > 0 {
				parts = append(parts, "available profiles: "+strings.Join(names, ", "))
			}
		}
	}
	if m.deps.Terms != nil {
		sessions := m.deps.Terms.ListDetailed()
		if len(sessions) > 0 {
			ids := make([]string, 0, len(sessions))
			for _, s := range sessions {
				ids = append(ids, s.ID)
			}
			parts = append(parts, "open sessions: "+strings.Join(ids, ", "))
		}
	}
	return strings.Join(parts, "; ")
}
