package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	ModeSemiAuto = "semi-auto"
	ModeManual   = "manual"
	ModeFullAuto = "full-auto"

	DecisionApprove = "approve"
	DecisionDeny    = "deny"
	DecisionCustom  = "custom"

	DefaultPort = 24680
)

// Settings holds persistent MCP configuration saved to <configDir>/mcp.json.
type Settings struct {
	Port              int      `json:"port"`
	Token             string   `json:"token"`
	Mode              string   `json:"mode"` // "semi-auto" (default) | "manual" | "full-auto"
	SensitivePatterns []string `json:"sensitivePatterns,omitempty"`
}

// ApprovalRequest represents a pending action awaiting user decision in the UI.
type ApprovalRequest struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	AgentName string `json:"agentName"`
	Tool      string `json:"tool"`
	SessionID string `json:"sessionId,omitempty"`
	Target    string `json:"target,omitempty"`
	Command   string `json:"command,omitempty"`
	Reason    string `json:"reason"`
	Sensitive bool   `json:"sensitive"`
}

// ApprovalDecision is the user's answer to an ApprovalRequest.
type ApprovalDecision struct {
	Decision string `json:"decision"` // "approve" | "deny" | "custom"
	Note     string `json:"note,omitempty"`
}

// builtinSensitivePatterns match destructive, privileged, or hardware-altering
// commands that always prompt in semi-auto mode.
var builtinSensitivePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*[rf]`),
	regexp.MustCompile(`(?i)\bsudo\b`),
	regexp.MustCompile(`(?i)(^|[;&|\s])su(\s|$)`),
	regexp.MustCompile(`(?i)\b(reboot|shutdown|poweroff|halt)\b`),
	regexp.MustCompile(`(?i)\binit\s+[06]\b`),
	regexp.MustCompile(`(?i)\b(mkfs|fdisk|parted|wipefs|format)\b`),
	regexp.MustCompile(`(?i)\bdd\s+if=`),
	regexp.MustCompile(`(?i)\b(del|erase)\s+/[sqf]`),
	regexp.MustCompile(`(?i)\b(rmdir|rd)\s+/[sq]`),
	regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?777\b`),
	regexp.MustCompile(`(?i)\bchown\s+-R\b`),
	regexp.MustCompile(`(?i)\b(iptables|nft|ufw|firewall-cmd)\b`),
	regexp.MustCompile(`(?i)\b(fastboot|flash_erase|nandwrite|fw_setenv|uboot)\b`),
	regexp.MustCompile(`(?i)\b(kill\s+-9|killall|pkill)\b`),
	regexp.MustCompile(`(?i)\bsystemctl\s+(stop|disable|restart|mask)\b`),
	regexp.MustCompile(`(?i)(curl|wget)\b.*\|\s*(ba)?sh\b`),
}

// devRedirect captures what a command redirects to below /dev/.
var devRedirect = regexp.MustCompile(`(?i)>\s*/dev/([^\s;&|<>()]*)`)

// writesToDevice reports whether a command redirects output to a device.
// /dev/null and the standard streams are harmless; any other target, or one
// that is not exactly those names, counts as a device.
func writesToDevice(command string) bool {
	for _, m := range devRedirect.FindAllStringSubmatch(command, -1) {
		// Allow the closing quote of e.g. sh -c "ls 2>/dev/null".
		target := m[1]
		if n := len(target); n > 0 && strings.IndexByte("\"'`", target[n-1]) >= 0 {
			target = target[:n-1]
		}
		switch target {
		case "null", "stdout", "stderr":
		default:
			return true
		}
	}
	return false
}

var sensitivePathPrefixes = []string{
	"/etc/", "/boot/", "/sys/", "/proc/", "/dev/",
	`c:\windows`, `c:/windows`,
}

// loadOrInitSettings reads mcp.json or creates defaults with a fresh bearer token.
func loadOrInitSettings(path string) (Settings, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		var s Settings
		if json.Unmarshal(raw, &s) == nil {
			changed := false
			if s.Port <= 0 || s.Port > 65535 {
				s.Port = DefaultPort
				changed = true
			}
			if s.Token == "" {
				s.Token = newRandomHex(24)
				changed = true
			}
			if !validMode(s.Mode) {
				s.Mode = ModeSemiAuto
				changed = true
			}
			if changed {
				_ = saveSettings(path, s)
			}
			return s, nil
		}
	}
	s := Settings{
		Port:  DefaultPort,
		Token: newRandomHex(24),
		Mode:  ModeSemiAuto,
	}
	_ = saveSettings(path, s)
	return s, nil
}

func saveSettings(path string, s Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func validMode(mode string) bool {
	return mode == ModeSemiAuto || mode == ModeManual || mode == ModeFullAuto
}

func newRandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// isMutatingTool returns true for tools that change session/device/filesystem state.
func isMutatingTool(tool string, args map[string]any) bool {
	switch tool {
	case "discover", "read_output", "sysmon_sample":
		return false
	case "fs_op":
		action := strArg(args, "action")
		return action != "list" && action != "read"
	case "ssh_forward", "script":
		return strArg(args, "action") != "list"
	case "exec_job":
		action := strArg(args, "action")
		return action != "list" && action != "read" && action != "wait"
	default:
		return true
	}
}

func matchesSensitivePath(p string) (bool, string) {
	low := strings.ToLower(strings.TrimSpace(p))
	for _, pfx := range sensitivePathPrefixes {
		if strings.HasPrefix(low, pfx) {
			return true, "Writing to system path: " + p
		}
	}
	return false, ""
}

func matchesSensitiveCommand(command string, customPatterns []string) (bool, string) {
	trimmed := strings.TrimSpace(command)
	for _, re := range builtinSensitivePatterns {
		if re.MatchString(trimmed) {
			return true, "Matches sensitive command pattern: " + re.String()
		}
	}
	if writesToDevice(trimmed) {
		return true, "Writes directly to a device under /dev/"
	}
	for _, pat := range customPatterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if re, err := regexp.Compile(pat); err == nil {
			if re.MatchString(trimmed) {
				return true, "Matches custom sensitive pattern: " + pat
			}
		} else if strings.Contains(strings.ToLower(trimmed), strings.ToLower(pat)) {
			return true, "Matches custom sensitive keyword: " + pat
		}
	}
	return false, ""
}

// classifySensitive returns (sensitive, reason) for a tool call.
func classifySensitive(tool string, args map[string]any, command string, customPatterns []string) (bool, string) {
	switch tool {
	case "send_input":
		if strArg(args, "hex") != "" {
			return true, "Raw binary/hex write to device"
		}
		return matchesSensitiveCommand(command, customPatterns)
	case "exec":
		return matchesSensitiveCommand(command, customPatterns)
	case "fs_op":
		action := strArg(args, "action")
		path := strArg(args, "path")
		switch action {
		case "remove":
			return true, "File or directory deletion: " + path
		case "write":
			return matchesSensitivePath(path)
		default:
			return false, ""
		}
	case "fs_transfer":
		if strArg(args, "direction") == "upload" {
			return matchesSensitivePath(strArg(args, "remotePath"))
		}
		return false, ""
	default:
		return false, ""
	}
}
