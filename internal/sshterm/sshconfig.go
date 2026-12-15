package sshterm

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ternterm/internal/config"
)

// ParseSSHConfig parses an OpenSSH config stream into Ternterm SSHProfiles.
// Wildcard Host patterns (*, ?, !) are skipped; ProxyJump is translated into a
// standard "ssh -W %h:%p <jump>" ProxyCommand.
func ParseSSHConfig(r io.Reader) []config.SSHProfile {
	home, _ := os.UserHomeDir()
	var out []config.SSHProfile
	// Indexes into out, not pointers: append may move out to a new array.
	var cur []int

	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val := splitSSHConfigLine(line)
		if key == "" || val == "" {
			continue
		}
		kl := strings.ToLower(key)
		if kl == "host" {
			cur = nil
			for _, pat := range strings.Fields(val) {
				if strings.ContainsAny(pat, "*?!") {
					continue
				}
				p := config.SSHProfile{
					Name: pat,
					Host: pat,
					Port: 22,
					Auth: "password",
				}
				out = append(out, p)
				cur = append(cur, len(out)-1)
			}
			continue
		}
		if kl == "match" {
			cur = nil
			continue
		}
		for _, i := range cur {
			p := &out[i]
			switch kl {
			case "hostname":
				p.Host = val
			case "user":
				p.User = val
			case "port":
				if n, err := strconv.Atoi(val); err == nil && n > 0 && n <= 65535 {
					p.Port = n
				}
			case "identityfile":
				if p.KeyPath == "" {
					p.KeyPath = expandTilde(val, home)
					p.Auth = "key"
				}
			case "proxycommand":
				if strings.ToLower(val) != "none" {
					p.ProxyCommand = val
				}
			case "proxyjump":
				if p.ProxyCommand == "" && strings.ToLower(val) != "none" {
					p.ProxyCommand = "ssh -W %h:%p " + val
				}
			}
		}
	}
	return out
}

func splitSSHConfigLine(line string) (string, string) {
	// Strip inline comments not inside quotes.
	inQuote := false
	for i := 0; i < len(line); i++ {
		if line[i] == '"' {
			inQuote = !inQuote
		} else if line[i] == '#' && !inQuote {
			line = strings.TrimSpace(line[:i])
			break
		}
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return "", ""
	}
	key := strings.TrimSpace(line[:i])
	val := strings.TrimSpace(line[i+1:])
	val = strings.TrimPrefix(val, "=")
	val = strings.TrimSpace(val)
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		val = val[1 : len(val)-1]
	}
	return key, val
}

func expandTilde(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

// ReadDefaultSSHConfig reads and parses ~/.ssh/config.
func ReadDefaultSSHConfig() ([]config.SSHProfile, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseSSHConfig(f), nil
}

// ImportProfiles saves parsed profiles into the config store, optionally
// assigning a group and either skipping or overwriting duplicates by name.
func (m *Module) ImportProfiles(profiles []config.SSHProfile, group string, overwrite bool) (int, error) {
	group = strings.TrimSpace(group)
	existing := m.store.SSHProfiles()
	byName := map[string]config.SSHProfile{}
	for _, p := range existing {
		byName[strings.ToLower(p.Name)] = p
	}
	imported := 0
	for _, p := range profiles {
		p.Name = strings.TrimSpace(p.Name)
		p.Host = strings.TrimSpace(p.Host)
		if p.Name == "" || p.Host == "" {
			continue
		}
		if p.Port <= 0 {
			p.Port = 22
		}
		if group != "" && p.Group == "" {
			p.Group = group
		}
		if old, exists := byName[strings.ToLower(p.Name)]; exists {
			if !overwrite {
				continue
			}
			p.ID = old.ID
			p.HasPassword = old.HasPassword
		} else {
			p.ID = ""
		}
		if _, err := m.store.SaveSSHProfile(p); err != nil {
			return imported, err
		}
		imported++
	}
	return imported, nil
}
