package mcp

// AgentInstructions is returned in MCP initialize.result.instructions and via
// the ternterm://instructions resource so external Agents know how to operate
// Ternterm safely and effectively.
const AgentInstructions = "# Ternterm MCP Server — Agent Operating Guide\n\n" +
	"Ternterm manages Local Shells, SSH/SFTP hosts, Serial Console devices, and ADB Android devices. Every session and command is visible live in the user's Ternterm GUI.\n\n" +
	"## Workflow\n" +
	"1. **Discover first**: Call `list_devices`, `list_ssh_profiles`, and `list_sessions`; reuse existing sessions when appropriate.\n" +
	"2. **Open sessions**: Use `open_local_shell`, `connect_ssh` (prefer saved `profileId`; never ask for plain-text passwords), `open_serial`, or `open_adb_shell`.\n" +
	"3. **Run & inspect**:\n" +
	"   - For multi-line scripts, heredocs, or exact exit codes, prefer `ssh_exec`, `adb_exec`, or `local_exec` (no PTY interference).\n" +
	"   - For interactive PTY sessions (including Serial), send via `send_input` (supports optional waitPattern for one-call send+wait) or `send_hex`; pass the returned cursor as sinceCursor to `wait_for_output` or `read_output` to avoid race conditions.\n" +
	"   - On echoing PTYs, when using waitPattern or `wait_for_output`, prefer `regex: true` with line anchors (e.g. `^MARKER$`) to avoid matching the echoed command itself.\n" +
	"4. **Specialized tools**:\n" +
	"   - Files (`fsId`: `\"local\"`, `\"<sessionId>\"` for SSH, or `\"adb:<serial>\"`): `fs_list`, `fs_read_text`, `fs_write_text`, `fs_upload`, `fs_download`, `fs_remove`. Prefer `fs_upload` when syncing local files, binaries, or folders instead of pasting full contents into `fs_write_text`.\n" +
	"   - Metrics, forwarding & scripts: `sysmon_sample`, `ssh_forward_list`/`ssh_forward_add`/`ssh_forward_remove`, `script_list`/`script_run`/`script_stop`.\n\n" +
	"## Safety & User Feedback\n" +
	"- If a tool returns `User declined this action and provided alternative instructions: ...`, stop and follow them instead of retrying.\n" +
	"- If a tool reports paused or denied, stop and inform the user.\n"
