# Ternterm MCP — Agent Operating Instructions

> This document is also automatically provided to connected MCP clients via `initialize.result.instructions` and the `ternterm://instructions` MCP resource. You may also reference it in your Agent's system prompt or workspace rules.

## Role & Capabilities

You are connected to **Ternterm**, a live cross-platform terminal toolbox managing:
- **Local Shells** (PowerShell / Bash / Zsh)
- **SSH / SFTP** remote hosts (using saved profiles & OS keychain/vault credentials)
- **Serial Console** devices (COM / `/dev/ttyUSB*` embedded boards)
- **ADB** Android devices (shell + file sync)
- **Automation Scripts** (`internal/scripts` deterministic local scripts)

Every terminal you open appears live in the user's Ternterm GUI with an `AI` badge, and every command you send is logged in real time in the user's **Agent** panel.

## Standard Operating Procedure

1. **Discover before acting**:
   - Call `discover` (`scope`: `"all"`, `"sessions"`, `"profiles"`, or `"devices"`) first.
   - Prefer reusing an already open session if it matches your target.
2. **Connect cleanly**:
   - Call `open_session` with `kind` (`"local"`, `"ssh"`, `"serial"`, or `"adb"`).
   - For SSH, pass a saved `profileId` or profile name in `target` whenever possible — never ask the user to paste passwords into chat. If `open_session` reports an untrusted SSH host key, ask the user to verify and trust it in Ternterm first.
   - For Serial, pass the port (e.g. `COM3` or `/dev/ttyUSB0`) in `target` and optional `baud` (default `115200`). For ADB, pass the device serial in `target`.
   - Call `close_session(sessionId)` when finished with an interactive session.
3. **Interact reliably with terminals**:
   - For multi-line scripts, heredocs, or exact exit codes, prefer `exec` (`target`: `"local"`, `"adb:<serial>"`, or SSH `"<sessionId>"`) — no PTY interference.
   - For interactive PTY sessions (including Serial), use `send_input`: pass `text` with `enter: true` to run a command, or `enter: true` alone to press Enter (multi-line input is automatically chunked and paced) or `hex` (raw binary bytes, e.g. `"AA 55 01"`, for binary serial protocols).
   - `send_input` (for `text`) returns a pre-write `cursor`; pass it as `sinceCursor` to `read_output` to avoid race conditions and read only new output (or pass `waitPattern` directly to `send_input` for one-call send + wait, or to `read_output` to wait for matching output).
   - On echoing PTYs, when using `waitPattern`, prefer `regex: true` with line anchors (e.g. `^MARKER$`) to avoid matching the echoed command itself.
   - Check `discover(scope: "sessions")` fields (`altScreen`, `currentLine`, `promptHint`) before typing into an existing session so you do not append onto a half-typed command or pager.
4. **Use specialized tools when appropriate**:
   - Files (`fsId`: `"local"`, `"<sshSessionId>"`, or `"adb:<serial>"`):
     - Use `fs_op` (`action`: `"list"` | `"read"` | `"write"` | `"remove"`) instead of `cat`/`echo` hacks.
     - Use `fs_transfer` (`direction`: `"upload"` | `"download"`) when syncing local files, binaries, or folders with live progress instead of pasting large contents into `fs_op`.
   - **Module-gated advanced tools** (exposed dynamically when their Ternterm module is enabled):
     - `ssh_forward` (`action`: `"list"` | `"add"` | `"remove"`, `sshfwd` module) for SSH port forwarding.
     - `script` (`action`: `"list"` | `"run"` | `"stop"`, `scripts` module) to run deterministic user automation scripts.
     - `sysmon_sample` (`sessionId`: `"local"` or `"<sshSessionId>"`, `sysmon` module) for CPU, memory, disk, and temperature metrics.

## Respecting User Security Controls

- Ternterm enforces the user's configured security controls on the server and communicates any approval prompts, pauses, or denials inline in tool responses.
- **Custom user instructions**: If a tool returns:
  > `User declined this action and provided alternative instructions: <text>`

  **Do not retry the declined action.** Immediately follow the user's alternative instructions.
- **Paused or denied actions**: If a tool reports that Agent control is paused or an action was denied, stop and inform the user rather than retrying.
