package mcp

// AgentInstructions is returned in MCP initialize.result.instructions and via
// the ternterm://instructions resource so external Agents know how to operate
// Ternterm safely and effectively.
const AgentInstructions = "# Ternterm MCP Server — Agent Operating Guide\n\n" +
	"Ternterm manages Local Shells, SSH/SFTP hosts, Serial Console devices, and ADB Android devices. Every session and command is visible live in the user's Ternterm GUI.\n\n" +
	"## Workflow\n" +
	"1. **Discover first**: Call `discover` (scope: all, sessions, profiles, or devices) to inspect connected Serial/ADB devices, saved SSH profiles (never ask for plain-text passwords), and open sessions (including altScreen, currentLine, and promptHint). Reuse existing sessions when appropriate.\n" +
	"2. **Target by profile name or session ID**: Any tool accepting an SSH target / sessionId / fsId (`exec`, `fs_op`, `fs_transfer`, `send_input`, `read_output`, `close_session`, `ssh_forward`, `script`, `sysmon_sample`) accepts a saved SSH profile name or ID (e.g. \"vmware\", \"MAC\") directly and auto-connects if not open (reusing an existing session when already open). Use `open_session` and `close_session` when you need explicit session control.\n" +
	"3. **Run & inspect**:\n" +
	"   - For multi-line scripts, heredocs, or exact exit codes (no PTY interference), prefer `exec` (target: local, adb:<serial>, SSH <sessionId>, or saved SSH profile name). For long-running commands, pass background: true to return a jobId immediately, then use `exec_job` (read, wait, list, kill) to inspect incremental output mid-run.\n" +
	"   - For interactive PTY sessions (including Serial), use `send_input` with text and enter: true to run a command (supports optional waitPattern for one-call send+wait) or hex for raw binary bytes. Pass the returned cursor as sinceCursor to `read_output` (which reads lines or waits on waitPattern).\n" +
	"   - On echoing PTYs, when using waitPattern, prefer regex: true with line anchors (e.g. ^MARKER$) to avoid matching the echoed command itself.\n" +
	"4. **Files & advanced tools** (advanced tools appear when their Ternterm module is enabled):\n" +
	"   - Files (fsId: local, <sessionId>, or adb:<serial>): `fs_op` (list, read, write, remove) and `fs_transfer` (upload or download files, binaries, or folders with live progress; prefer `fs_transfer` over inlining large files into `fs_op`).\n" +
	"   - Metrics, forwarding & scripts: `sysmon_sample`, `ssh_forward` (list, add, remove), `script` (list, run, stop).\n\n" +
	"## Safety & User Feedback\n" +
	"- If a tool returns \"User declined this action and provided alternative instructions: ...\", stop and follow them instead of retrying.\n" +
	"- If a tool reports paused or denied, stop and inform the user.\n"
