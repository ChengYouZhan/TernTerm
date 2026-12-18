# Ternterm MCP Server — User Guide

> **English** | [繁體中文](mcp-guide.zh-TW.md) | [Agent Operating Guide](mcp-agent-instructions.md) | [Known Issues & Improvement RFC (zh-TW)](mcp-improvements-rfc.zh-TW.md)

Ternterm includes a built-in **Model Context Protocol (MCP)** server so external AI Agents (Claude Desktop, Cursor, Antigravity, Claude Code, etc.) can operate the entire Ternterm application — discovering Serial/ADB devices, opening SSH/Serial/ADB/Local sessions, running commands, reading output, editing files, managing port forwards, and running automation scripts — while **you see every connected device and every command live in the UI**.

## 1. Enabling MCP Server (Off by Default)

For safety, the `mcp` module is **disabled by default**. To turn it on manually:

1. Open Ternterm and click the **Agent** tab in the left sidebar (or go to **Settings → Modules**).
2. Click **Enable MCP Server**.
3. Ternterm starts a loopback-only server on `127.0.0.1:24680` with a random Bearer token stored in `<UserConfigDir>/Ternterm/mcp.json`.

## 2. Connecting Your AI Agent Client

### Option A: Stdio Mode (Recommended — Zero Token Setup)
Most MCP clients (Claude Desktop, Cursor, Antigravity, Claude Code) support stdio servers. Click **Copy MCP Config** in the **Agent** tab and paste it into your client's MCP configuration:

```json
{
  "mcpServers": {
    "ternterm": {
      "command": "C:\\path\\to\\ternterm.exe",
      "args": ["--mcp-stdio"]
    }
  }
}
```

`ternterm --mcp-stdio` does not open a second window; it reads your local port and token from `mcp.json` and bridges stdin/stdout JSON-RPC directly to the running Ternterm GUI.

### Option B: Streamable HTTP / SSE
For clients that connect directly over HTTP:
- **Streamable HTTP endpoint**: `POST http://127.0.0.1:24680/mcp`
- **SSE endpoint**: `GET http://127.0.0.1:24680/sse`
- **Header**: `Authorization: Bearer <token>` (click **Setup Guide & Config** in the Agent tab to copy or rotate the token).

## 3. Security Control Modes

Choose your preferred control mode anytime in the **Agent** tab:

| Mode | Behavior |
|---|---|
| **Semi-auto** *(Default)* | Read-only operations (`discover`, `read_output`, `sysmon_sample`, `fs_op` `list`/`read`, `ssh_forward` `list`, `script` `list`) and normal commands run automatically. **Sensitive actions** (`rm -rf`, `sudo`, `reboot`, `shutdown`, `dd`, `mkfs`, `fastboot`, `flash`, `kill -9`, `send_input` with `hex`, `fs_op` `remove`, writing/uploading to system paths via `fs_op` `write` or `fs_transfer` `upload`) pause and prompt you in the UI. |
| **Manual** | Every state-changing operation (opening sessions, sending input, writing files, starting scripts) pauses for your decision. |
| **Full-auto** | All operations run automatically without prompting. |

### Responding to a Prompt
When an action pauses for confirmation, you have three choices:
1. **Allow** — execute the action immediately.
2. **Deny** — block the action.
3. **Other…** — type an alternative instruction or different method (e.g. *"Don't reboot yet; check `dmesg | tail -n 50` first"*). Ternterm declines the original command and returns your instructions directly to the Agent so it adapts.

### Emergency Kill Switch
Click **Pause** at the top of the **Agent** tab at any time to immediately block all Agent write actions while keeping read-only inspection working.

## 4. Real-Time Visibility

- **AI Tab Badge**: Any terminal tab opened by an Agent displays an **`AI`** badge in the tab bar so you can watch its live output and take over manually anytime.
- **Agent Connected Devices**: Lists every device/session the Agent opened or interacted with, command count, and quick click-to-focus or close buttons.
- **Agent Command Log**: Real-time searchable audit timeline showing timestamp, target device, tool name, exact command sent, and status (`ok`, `denied`, `custom`, `error`).

## 5. Consolidated 11-Tool Schema & Reliable Interaction

Ternterm exposes **8 core tools** plus **3 module-gated advanced tools** (dynamically filtered by enabled modules, emitting `notifications/tools/list_changed` when modules are toggled):

- **Core tools (8)**:
  - `discover` (`scope`: `all` | `sessions` | `profiles` | `devices`) — inspects open sessions (including `state`, `cols`/`rows`, `cursor`, `idleMs`, `altScreen`, `currentLine`, and `promptHint`: `idle` / `busy` / `password_prompt` / `pager` / `alt_screen`), saved SSH profiles (never returns passwords), and connected Serial/ADB devices.
  - `open_session` (`kind`: `local` | `ssh` | `serial` | `adb`) & `close_session` — open and close terminal tabs.
  - `exec` (`target`: `"local"`, `"adb:<serial>"`, or SSH `"<sessionId>"`) — bypasses interactive PTYs and returns separate `stdout`, `stderr`, `exitCode`, `timedOut`, and `durationMs` (still gated by security approval modes and streamed live to an `AI Exec` tab).
  - `send_input` — sends paced/newline-normalized `text`, with `enter: true` to press Enter (returning a pre-write `cursor`, with optional one-call `waitPattern`) or raw `hex` bytes to a session.
  - `read_output` — stateful VT/ANSI-cleaned output reader supporting `sinceCursor` incremental reads and `waitPattern` matching.
  - `fs_op` (`action`: `list` | `read` | `write` | `remove`) & `fs_transfer` (`direction`: `upload` | `download`) — filesystem operations and live-progress file/folder transfers across `local`, SFTP, and ADB.
- **Module-gated advanced tools (3)**:
  - `ssh_forward` (`action`: `list` | `add` | `remove`) — available when `sshfwd` module is enabled.
  - `script` (`action`: `list` | `run` | `stop`) — available when `scripts` module is enabled.
  - `sysmon_sample` (`sessionId`) — available when `sysmon` module is enabled.

## 6. CLI Client (`ternterm-cli`) & Advanced Parameters

For multi-step local+remote workflows (build → upload → remote exec → download), use the lightweight `ternterm-cli` console binary. It ships next to `ternterm.exe` in every release (from source: `go build ./cmd/ternterm-cli`) and talks to the running Ternterm GUI's local MCP server (`/api/call`) with the same Bearer token and security policy.

- **Getting it on PATH**: the Windows installer offers "Add ternterm-cli to PATH" (it adds the install folder). With the zip, use **Settings → Command-line tool**: Ternterm copies the CLI to a fixed folder (`%LOCALAPPDATA%\Ternterm\bin`, or `~/.local/bin` on Linux/macOS) and puts only that folder on PATH, so moving the unzipped folder later does not break the command. Every start refreshes the copy. Linux and macOS do not edit shell start-up files; the dialog shows the line to add if `~/.local/bin` is not on PATH.
- **Updates**: the in-app updater replaces `ternterm.exe` and `ternterm-cli` together. When the CLI and the running Ternterm differ in version, the CLI prints one warning to stderr.

- **Flags before `<target>`**: For `exec` and `send`, put ternterm flags before `<target>` (use `--` after `<target>` to pass literal flags).
- **Scripts & line endings**: Use `-f <file>`, `--stdin`, or `-` for multi-line scripts. CRLF is normalized to LF for non-local targets (`--keep-crlf` disables this). In Git Bash, wrap remote commands in single quotes or set `MSYS_NO_PATHCONV=1`.
- **Local paths**: CLI resolves relative `local` paths (and `exec local` working directory) against the caller's current directory. Direct MCP calls require absolute paths for `local` (`exec local` defaults to the user's home directory).
- **Background jobs**: `exec -b` returns a `jobId`; `job follow <id>` streams live output, including prompts or progress without a newline once output pauses for ~200ms, and prints everything a finished job left buffered (Ctrl+C detaches without killing); `job read`/`job wait` resume from the last delivered offset by default (`--from-start` reads from byte 0; note the delivered offset is shared per job across readers); `job list` hides completed sync commands (`--all` shows all).
- **CLI exit codes**: `0..255` remote command exit code, `1` CLI/server error, `2` usage/flag error, `124` timed out or still running, `130` `job follow` interrupted (the job keeps running), `137` killed. Same exit codes apply in `--json` mode.
- **Hidden advanced MCP parameters** (omitted from `tools/list` to save tokens, still accepted by the server): `exec` (`maxBytes`, `rawAnsi`, `killOnTimeout`), `exec_job` (`maxBytes`, `rawAnsi`), `send_input` (`normalizeNewlines`), `read_output` (`maxBytes`).
- **Old Android devices (< 7, no shell protocol v2)**: `exec` on `adb:<serial>` falls back to the legacy `exec:` (Android 5-6) or pty-backed `shell:` (Android 4) service. stderr is merged into stdout, stdin is closed, and the exit code comes from a marker line that is removed from the output. Commands are limited to about 4 KB; upload a script and run it for anything longer.
- **Windows local PowerShell**: The command is saved unchanged as `script.ps1` (UTF-8 with BOM) in a private temp folder and run from a short `-Command` prelude, so there is no 32 KB limit, error positions match your own line numbers, and `using namespace` / `param` work. Exit code: a terminating error prints only its message and exits 1; otherwise it is `$LASTEXITCODE`, i.e. the **last native program's** exit code or the value of `exit N`. A native command that fails early still fails the run even if later cmdlets succeed; end with `exit 0` to override. Non-terminating `Write-Error` keeps standard PowerShell semantics (exit 0) unless `$ErrorActionPreference = 'Stop'` is set.
