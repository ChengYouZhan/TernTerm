package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"ternterm/internal/adb"
	"ternterm/internal/config"
	"ternterm/internal/device"
	"ternterm/internal/localshell"
	"ternterm/internal/scripts"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshfwd"
	"ternterm/internal/sysmon"
	"ternterm/internal/terminal"
	"ternterm/internal/textfile"
	"ternterm/internal/xfer"
)

func marshalJSONNoEscape(v any, indent bool) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// formatToolResult renders an MCP tool result as readable plain text with real
// newlines and unescaped <, >, & characters instead of JSON-escaped strings.
func formatToolResult(tool string, args map[string]any, res any) string {
	switch tool {
	case "exec":
		return formatExecResult(res)
	case "exec_job":
		return formatExecJobResult(strArg(args, "action"), res)
	case "discover":
		return formatDiscoverResult(res)
	case "open_session":
		return formatOpenSessionResult(res)
	case "close_session":
		if m, ok := res.(map[string]any); ok {
			return fmt.Sprintf("closed %v", m["closed"])
		}
	case "send_input":
		return formatSendInputResult(res)
	case "read_output":
		return formatReadOutputResult(res)
	case "fs_op":
		return formatFSOpResult(strArg(args, "action"), boolArg(args, "long", false), res)
	case "fs_transfer":
		return formatTransferResult(res)
	case "ssh_forward":
		return formatSSHForwardResult(strArg(args, "action"), res)
	case "script":
		return formatScriptResult(strArg(args, "action"), res)
	case "sysmon_sample":
		return formatSysMonResult(res)
	}
	return string(marshalJSONNoEscape(res, true))
}

func formatExecResult(res any) string {
	m, ok := res.(map[string]any)
	if !ok {
		return fmt.Sprint(res)
	}
	if boolVal(m["background"]) {
		var b strings.Builder
		fmt.Fprintf(&b, "jobId: %v\ntarget: %v\nstatus: %v", m["jobId"], m["target"], m["status"])
		if sid := strVal(m["sessionId"]); sid != "" {
			fmt.Fprintf(&b, "\nsessionId: %s", sid)
		}
		return b.String()
	}

	var b strings.Builder
	target := strVal(m["target"])
	dur := int64Val(m["durationMs"])
	if boolVal(m["detached"]) {
		fmt.Fprintf(&b, "timed out (%dms)", dur)
		if target != "" {
			fmt.Fprintf(&b, "  target=%s", target)
		}
		fmt.Fprintf(&b, "  detached=%v (still running; use exec_job read/wait/kill)", m["jobId"])
		fmt.Fprintf(&b, "\nstdout: %d..%d/%d  stderr: %d..%d/%d",
			int64Val(m["stdoutOffset"]), int64Val(m["nextStdoutOffset"]), int64Val(m["stdoutTotalBytes"]),
			int64Val(m["stderrOffset"]), int64Val(m["nextStderrOffset"]), int64Val(m["stderrTotalBytes"]),
		)
	} else {
		if boolVal(m["timedOut"]) {
			fmt.Fprintf(&b, "timed out (%dms)", dur)
		} else {
			fmt.Fprintf(&b, "exit %d (%dms)", intVal(m["exitCode"]), dur)
		}
		if target != "" {
			fmt.Fprintf(&b, "  target=%s", target)
		}
	}
	if boolVal(m["stdoutTruncated"]) {
		b.WriteString("  [stdout truncated]")
	}
	if boolVal(m["stderrTruncated"]) {
		b.WriteString("  [stderr truncated]")
	}

	stdout := strVal(m["stdout"])
	stderr := strVal(m["stderr"])
	if stdout != "" {
		b.WriteByte('\n')
		b.WriteString(strings.TrimRight(stdout, "\r\n"))
	}
	if stderr != "" {
		b.WriteString("\n--- stderr ---\n")
		b.WriteString(strings.TrimRight(stderr, "\r\n"))
	}
	return b.String()
}

func formatDurationShort(ms int64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	return fmt.Sprintf("%dms", ms)
}

func formatExecJobResult(action string, res any) string {
	m, ok := res.(map[string]any)
	if !ok {
		return fmt.Sprint(res)
	}
	switch action {
	case "list":
		jobs, _ := m["jobs"].([]map[string]any)
		if len(jobs) == 0 {
			return "No background jobs."
		}
		var b strings.Builder
		for i, j := range jobs {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%v %v", j["jobId"], j["status"])
			if _, hasExit := j["exitCode"]; hasExit {
				fmt.Fprintf(&b, " exit=%d", intVal(j["exitCode"]))
			}
			fmt.Fprintf(&b, " %s %v  %s", formatDurationShort(int64Val(j["durationMs"])), j["target"], oneLine(strVal(j["command"]), 80))
		}
		return b.String()

	case "kill":
		return fmt.Sprintf("jobId: %v  status: %v  duration: %dms", m["jobId"], m["status"], int64Val(m["durationMs"]))

	default: // read, wait
		var b strings.Builder
		fmt.Fprintf(&b, "jobId: %v  status: %v  duration: %dms", m["jobId"], m["status"], int64Val(m["durationMs"]))
		if _, hasExit := m["exitCode"]; hasExit {
			fmt.Fprintf(&b, "  exit: %d", intVal(m["exitCode"]))
		}
		fmt.Fprintf(&b, "  stdout: %d..%d/%d  stderr: %d..%d/%d",
			int64Val(m["stdoutOffset"]), int64Val(m["nextStdoutOffset"]), int64Val(m["stdoutTotalBytes"]),
			int64Val(m["stderrOffset"]), int64Val(m["nextStderrOffset"]), int64Val(m["stderrTotalBytes"]),
		)
		if boolVal(m["stdoutTruncated"]) {
			b.WriteString("  [stdout truncated]")
		}
		if boolVal(m["stderrTruncated"]) {
			b.WriteString("  [stderr truncated]")
		}
		if errMsg := strVal(m["error"]); errMsg != "" {
			fmt.Fprintf(&b, "\nerror: %s", errMsg)
		}
		if stdout := strVal(m["stdout"]); stdout != "" {
			b.WriteByte('\n')
			b.WriteString(strings.TrimRight(stdout, "\r\n"))
		}
		if stderr := strVal(m["stderr"]); stderr != "" {
			b.WriteString("\n--- stderr ---\n")
			b.WriteString(strings.TrimRight(stderr, "\r\n"))
		}
		return b.String()
	}
}

func formatDiscoverResult(res any) string {
	m, ok := res.(map[string]any)
	if !ok {
		return fmt.Sprint(res)
	}
	var sections []string

	if raw, exists := m["sessions"]; exists {
		var b strings.Builder
		b.WriteString("Sessions:")
		sessions, _ := raw.([]terminal.SessionSnapshot)
		if len(sessions) == 0 {
			b.WriteString("\n  (none)")
		} else {
			for _, s := range sessions {
				fmt.Fprintf(&b, "\n  %s %s %s %s", s.ID, s.Kind, s.State, s.Title)
				if s.Machine != "" && s.Machine != s.Title {
					fmt.Fprintf(&b, " %s", s.Machine)
				}
				if s.AltScreen {
					b.WriteString(" altScreen=true")
				}
				if s.PromptHint != "" {
					fmt.Fprintf(&b, " promptHint=%s", s.PromptHint)
				}
				if s.CurrentLine != "" {
					fmt.Fprintf(&b, " line=%q", oneLine(s.CurrentLine, 60))
				}
			}
		}
		sections = append(sections, b.String())
	}

	if raw, exists := m["profiles"]; exists {
		var b strings.Builder
		b.WriteString("Profiles:")
		profiles, _ := raw.([]config.SSHProfile)
		if len(profiles) == 0 {
			b.WriteString("\n  (none)")
		} else {
			nameCounts := make(map[string]int, len(profiles))
			for _, p := range profiles {
				if p.Name != "" {
					nameCounts[strings.ToLower(p.Name)]++
				}
			}
			for _, p := range profiles {
				name := p.Name
				if name == "" {
					name = p.Host
				}
				addr := fmt.Sprintf("%s@%s", p.User, p.Host)
				if p.Port != 0 && p.Port != 22 {
					addr = fmt.Sprintf("%s:%d", addr, p.Port)
				}
				fmt.Fprintf(&b, "\n  %s  %s", name, addr)
				if p.Name == "" || nameCounts[strings.ToLower(p.Name)] > 1 {
					fmt.Fprintf(&b, "  id=%s", p.ID)
				}
				if p.Group != "" {
					fmt.Fprintf(&b, "  group=%s", p.Group)
				}
			}
		}
		sections = append(sections, b.String())
	}

	if raw, exists := m["devices"]; exists {
		var b strings.Builder
		b.WriteString("Devices:")
		devices, _ := raw.([]device.Device)
		if len(devices) == 0 {
			b.WriteString("\n  (none)")
		} else {
			for _, d := range devices {
				fmt.Fprintf(&b, "\n  %s %s", d.ID, d.Kind)
				// Devices without a model name use their ID as the name;
				// printing it twice only costs tokens.
				if d.Name != "" && d.Name != d.ID {
					fmt.Fprintf(&b, " %s", d.Name)
				}
				if d.State != "" && d.State != "device" && d.State != "online" {
					fmt.Fprintf(&b, " state=%s", d.State)
				}
			}
		}
		sections = append(sections, b.String())
	}

	if cliPath := strVal(m["cliPath"]); cliPath != "" {
		sections = append(sections, "CLI:\n  "+cliPath)
	}

	return strings.Join(sections, "\n\n")
}

func formatOpenSessionResult(res any) string {
	switch v := res.(type) {
	case terminal.Info:
		return fmt.Sprintf("opened %s  kind=%s  title=%s  machine=%s", v.ID, v.Kind, v.Title, v.Machine)
	case *terminal.Info:
		if v != nil {
			return fmt.Sprintf("opened %s  kind=%s  title=%s  machine=%s", v.ID, v.Kind, v.Title, v.Machine)
		}
	}
	return fmt.Sprint(res)
}

func formatSendInputResult(res any) string {
	m, ok := res.(map[string]any)
	if !ok {
		return fmt.Sprint(res)
	}
	if n, hasBytes := m["bytes"]; hasBytes {
		return fmt.Sprintf("ok  bytes=%v", n)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ok  session=%v  cursor=%v", m["sessionId"], m["cursor"])
	if nc, ok := m["nextCursor"]; ok {
		fmt.Fprintf(&b, "  nextCursor=%v", nc)
	}
	if matched, ok := m["matched"]; ok {
		fmt.Fprintf(&b, "  matched=%v", matched)
	}
	if line := strVal(m["line"]); line != "" {
		fmt.Fprintf(&b, "\nline: %s", line)
	}
	if groups, ok := m["groups"].([]string); ok && len(groups) > 0 {
		fmt.Fprintf(&b, "\ngroups: %s", strings.Join(groups, " | "))
	}
	if note := strVal(m["note"]); note != "" {
		fmt.Fprintf(&b, "\nnote: %s", note)
	}
	if output := strVal(m["output"]); output != "" {
		b.WriteByte('\n')
		b.WriteString(strings.TrimRight(output, "\n"))
	}
	return b.String()
}

func formatReadOutputResult(res any) string {
	switch v := res.(type) {
	case terminal.ExpectResult:
		var b strings.Builder
		fmt.Fprintf(&b, "matched=%v  nextCursor=%d", v.Matched, v.Cursor)
		if v.Line != "" {
			fmt.Fprintf(&b, "\nline: %s", v.Line)
		}
		if len(v.Groups) > 0 {
			fmt.Fprintf(&b, "\ngroups: %s", strings.Join(v.Groups, " | "))
		}
		if v.Output != "" {
			b.WriteByte('\n')
			b.WriteString(strings.TrimRight(v.Output, "\n"))
		}
		return b.String()

	case map[string]any:
		var b strings.Builder
		fmt.Fprintf(&b, "session=%v  cursor=%v..%v", v["sessionId"], v["cursor"], v["nextCursor"])
		if boolVal(v["truncated"]) {
			b.WriteString("  [truncated]")
		}
		if lines, ok := v["lines"].([]string); ok && len(lines) > 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Join(lines, "\n"))
		}
		if cur := strVal(v["currentLine"]); cur != "" {
			fmt.Fprintf(&b, "\n[current] %s", cur)
		}
		return b.String()
	}
	return fmt.Sprint(res)
}

type fsListRow struct {
	name   string
	size   int64
	mode   string
	isDir  bool
	isLink bool
}

func formatFSListRows(rows []fsListRow, long bool) string {
	if len(rows) == 0 {
		return "(empty)"
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].isDir != rows[j].isDir {
			return rows[i].isDir
		}
		li, lj := strings.ToLower(rows[i].name), strings.ToLower(rows[j].name)
		if li != lj {
			return li < lj
		}
		return rows[i].name < rows[j].name
	})
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteByte('\n')
		}
		name := r.name
		if r.isDir {
			name += "/"
		} else if r.isLink {
			name += "@"
		}
		if long {
			mode := r.mode
			if mode == "" {
				if r.isDir {
					mode = "d"
				} else {
					mode = "f"
				}
			}
			fmt.Fprintf(&b, "%s  %10d  %s", mode, r.size, name)
		} else if r.isDir || r.isLink {
			b.WriteString(name)
		} else {
			fmt.Fprintf(&b, "%s %d", name, r.size)
		}
	}
	return b.String()
}

func formatFSOpResult(action string, long bool, res any) string {
	switch action {
	case "list":
		switch entries := res.(type) {
		case []sftpfs.Entry:
			rows := make([]fsListRow, len(entries))
			for i, e := range entries {
				rows[i] = fsListRow{name: e.Name, size: e.Size, mode: e.Mode, isDir: e.IsDir, isLink: e.IsLink}
			}
			return formatFSListRows(rows, long)
		case []localshell.Entry:
			rows := make([]fsListRow, len(entries))
			for i, e := range entries {
				rows[i] = fsListRow{name: e.Name, size: e.Size, mode: e.Mode, isDir: e.IsDir, isLink: e.IsLink}
			}
			return formatFSListRows(rows, long)
		case []adb.Entry:
			rows := make([]fsListRow, len(entries))
			for i, e := range entries {
				rows[i] = fsListRow{name: e.Name, size: e.Size, mode: e.Mode, isDir: e.IsDir, isLink: e.IsLink}
			}
			return formatFSListRows(rows, long)
		}

	case "read":
		if tf, ok := res.(textfile.TextFile); ok {
			return fmt.Sprintf("# %s (%d bytes)\n%s", tf.Path, tf.Size, tf.Content)
		}

	case "write":
		if tf, ok := res.(textfile.TextFile); ok {
			return fmt.Sprintf("wrote %s (%d bytes)", tf.Path, tf.Size)
		}

	case "remove":
		if m, ok := res.(map[string]any); ok {
			return fmt.Sprintf("removed %v", m["removed"])
		}
	}
	return string(marshalJSONNoEscape(res, true))
}

func formatTransferResult(res any) string {
	if tr, ok := res.(xfer.Transfer); ok {
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s -> %s  state=%s  bytes=%d", tr.Direction, tr.Src, tr.Dst, tr.State, tr.Bytes)
		if tr.Total > 0 {
			fmt.Fprintf(&b, "/%d", tr.Total)
		}
		if tr.Note != "" {
			fmt.Fprintf(&b, "  note=%s", tr.Note)
		}
		if tr.Error != "" {
			fmt.Fprintf(&b, "  error=%s", tr.Error)
		}
		return b.String()
	}
	return string(marshalJSONNoEscape(res, true))
}

func formatSSHForwardResult(action string, res any) string {
	switch action {
	case "list":
		if m, ok := res.(map[string]any); ok {
			if tunnels, ok := m["tunnels"].([]sshfwd.TunnelStatus); ok {
				if len(tunnels) == 0 {
					return "No active port forwards."
				}
				var b strings.Builder
				for i, t := range tunnels {
					if i > 0 {
						b.WriteByte('\n')
					}
					fmt.Fprintf(&b, "%s  %s  %s:%d -> %s:%d  state=%s  session=%s",
						t.ID, t.Rule.Kind, t.Rule.BindHost, t.Rule.BindPort, t.Rule.TargetHost, t.Rule.TargetPort, t.State, t.SessionID)
				}
				return b.String()
			}
		}
	case "remove":
		if m, ok := res.(map[string]any); ok {
			return fmt.Sprintf("removed %v", m["removed"])
		}
	}
	return string(marshalJSONNoEscape(res, true))
}

func formatScriptResult(action string, res any) string {
	switch action {
	case "list":
		if m, ok := res.(map[string]any); ok {
			if list, ok := m["scripts"].([]scripts.ScriptFile); ok {
				if len(list) == 0 {
					return "No scripts found."
				}
				var b strings.Builder
				for i, sc := range list {
					if i > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(sc.Name)
				}
				return b.String()
			}
		}
	case "stop":
		if m, ok := res.(map[string]any); ok {
			return fmt.Sprintf("stopped %v", m["stopped"])
		}
	}
	return string(marshalJSONNoEscape(res, true))
}

func formatSysMonResult(res any) string {
	if s, ok := res.(sysmon.Snapshot); ok {
		var b strings.Builder
		if s.Hostname != "" {
			fmt.Fprintf(&b, "%s  ", s.Hostname)
		}
		fmt.Fprintf(&b, "cpu=%.1f%% (%d cores)  mem=%d/%dMB (%.1f%%)",
			s.CPUPct, s.CPUCores, s.MemUsed/(1024*1024), s.MemTotal/(1024*1024), s.MemPct)
		if s.CPUTemp != nil {
			fmt.Fprintf(&b, "  cpuTemp=%.1fC", s.CPUTemp.TempC)
		}
		if s.GPUTemp != nil {
			fmt.Fprintf(&b, "  gpuTemp=%.1fC", s.GPUTemp.TempC)
		}
		return b.String()
	}
	return string(marshalJSONNoEscape(res, true))
}

func strVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func boolVal(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func intVal(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func int64Val(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func oneLine(s string, max int) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if max > 0 {
		runes := []rune(s)
		if len(runes) > max {
			return string(runes[:max-1]) + "…"
		}
	}
	return s
}

// stripANSIIfNeeded removes terminal ANSI escape sequences unless rawAnsi is true.
func stripANSIIfNeeded(s string, rawAnsi bool) string {
	if rawAnsi || s == "" {
		return s
	}
	if !strings.ContainsAny(s, "\x1b\x07\x08") {
		return s
	}
	return terminal.StripANSI(s)
}

// truncateHeadTail caps s to maxBytes by keeping ~20% head and ~80% tail (since
// compiler errors and test failures almost always appear at the end of output),
// aligned to UTF-8 rune boundaries.
func truncateHeadTail(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	const markerReserve = 48
	if maxBytes <= markerReserve+16 {
		// Very small cap: keep tail only, snapped to UTF-8 start.
		start := len(s) - maxBytes
		for start < len(s) && !utf8.RuneStart(s[start]) {
			start++
		}
		return s[start:], true
	}

	budget := maxBytes - markerReserve
	headBudget := budget / 5
	if headBudget < 32 {
		headBudget = 32
	}
	tailBudget := budget - headBudget

	headEnd := headBudget
	if headEnd > len(s) {
		headEnd = len(s)
	}
	for headEnd > 0 && !utf8.RuneStart(s[headEnd]) {
		headEnd--
	}
	if nl := strings.LastIndexByte(s[:headEnd], '\n'); nl > headEnd/2 {
		headEnd = nl + 1
	}

	tailStart := len(s) - tailBudget
	if tailStart < headEnd {
		tailStart = headEnd
	}
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	if nl := strings.IndexByte(s[tailStart:], '\n'); nl >= 0 && nl < tailBudget/4 {
		tailStart += nl + 1
	}

	omitted := tailStart - headEnd
	if omitted <= 0 {
		return s, false
	}
	marker := fmt.Sprintf("\n... [omitted %d bytes] ...\n", omitted)
	head := strings.TrimRight(s[:headEnd], "\n")
	tail := strings.TrimLeft(s[tailStart:], "\n")
	return head + marker + tail, true
}

func cleanAndTruncateHeadTail(s string, maxBytes int, rawAnsi bool) (string, bool) {
	s = stripANSIIfNeeded(s, rawAnsi)
	return truncateHeadTail(s, maxBytes)
}
