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
   - Call `list_devices`, `list_ssh_profiles`, and `list_sessions` first.
   - Prefer reusing an already open session if it matches your target.
2. **Connect cleanly**:
   - Use `connect_ssh` with a saved `profileId` whenever possible — never ask the user to paste passwords into chat.
   - If `connect_ssh` reports an untrusted SSH host key, ask the user to verify and trust it in Ternterm first.
   - Use `open_serial(port, baud)` for serial ports and `open_adb_shell(serial)` for Android devices.
3. **Interact reliably with terminals**:
   - For multi-line scripts, heredocs, or exact exit codes, prefer `ssh_exec`, `adb_exec`, or `local_exec` (no PTY interference).
   - For interactive PTY sessions (including Serial), include `\r` or `\n` at the end of `send_input`. Multi-line input is automatically chunked and paced.
   - `send_input` returns a pre-write `cursor`; pass it as `sinceCursor` to `wait_for_output` or `read_output` to avoid race conditions and read only new output (or pass `waitPattern` directly to `send_input` for one-call send + wait).
   - On echoing PTYs, when using `waitPattern` or `wait_for_output`, prefer `regex: true` with line anchors (e.g. `^MARKER$`) to avoid matching the echoed command itself.
   - Check `list_sessions` fields (`altScreen`, `currentLine`, `promptHint`) before typing into an existing session so you do not append onto a half-typed command or pager.
   - Use `send_hex` only for binary serial protocols.
4. **Use specialized tools when appropriate**:
   - Use `fs_list` / `fs_read_text` / `fs_write_text` / `fs_upload` / `fs_download` / `fs_remove` instead of `cat`/`echo` hacks when managing files (`fsId`: `"local"`, `"<sshSessionId>"`, or `"adb:<serial>"`). Prefer `fs_upload` when syncing local files, binaries, or folders instead of pasting full contents into `fs_write_text`.
   - Use `sysmon_sample("local" | "<sshSessionId>")` for CPU, memory, disk, and temperature metrics.
   - Use `ssh_forward_add` / `ssh_forward_list` / `ssh_forward_remove` for SSH port forwarding.
   - Use `script_list` / `script_run` / `script_stop` to run deterministic user scripts for repetitive loops.

## Respecting User Security Controls

- Ternterm enforces the user's configured security controls on the server and communicates any approval prompts, pauses, or denials inline in tool responses.
- **Custom user instructions**: If a tool returns:
  > `User declined this action and provided alternative instructions: <text>`

  **Do not retry the declined action.** Immediately follow the user's alternative instructions.
- **Paused or denied actions**: If a tool reports that Agent control is paused or an action was denied, stop and inform the user rather than retrying.
