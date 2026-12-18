package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// AgentInstructions is returned in MCP initialize.result.instructions and via
// the ternterm://instructions resource so external Agents know how to operate
// Ternterm safely and effectively.
const AgentInstructions = "# Ternterm MCP Server\n" +
	"Sessions and commands show live in the user's Ternterm GUI.\n" +
	"- Prefer `ternterm-cli` when on PATH (or Local CLI Path below) for multi-step workflows: exec, -f/--stdin, upload/download, job follow, ls/read/write/rm. Put CLI flags before <target>.\n" +
	"- Targets: local | adb:<serial> | sessionId | saved SSH profile name/ID (auto-connects, reuses open session). Never ask for passwords.\n" +
	"- Start with `discover`.\n" +
	"- `exec`: scripts and exit codes. Sync timeout auto-detaches to a job; use `exec_job` (read/wait/list/kill, fromLast or offsets) or background:true.\n" +
	"- PTY/Serial: `send_input` (enter:true, waitPattern/idleMs) then `read_output` (sinceCursor). Anchor patterns: ^MARKER$.\n" +
	"- Files: `fs_op` for small text; `fs_transfer` for binaries/folders. Local paths must be absolute.\n" +
	"- \"User declined ... instructions: X\" -> stop, do X. Paused/denied -> stop, tell the user.\n"

// detectCLIPath locates the ternterm-cli console binary next to the running
// executable or on PATH so Agents can invoke it directly without guessing.
func detectCLIPath() string {
	cliName := "ternterm-cli"
	if runtime.GOOS == "windows" {
		cliName = "ternterm-cli.exe"
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		cand := filepath.Join(filepath.Dir(exe), cliName)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath(cliName); err == nil && p != "" {
		return p
	}
	return ""
}

// agentInstructions returns AgentInstructions enriched with the local
// ternterm-cli path when detected.
func agentInstructions() string {
	cliPath := detectCLIPath()
	if cliPath == "" {
		return AgentInstructions
	}
	return strings.TrimRight(AgentInstructions, "\n") + "\n\n## Local CLI Path\n- " + cliPath + "\n"
}
