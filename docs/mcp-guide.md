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
Most MCP clients (Claude Desktop, Cursor, Antigravity, Claude Code) support stdio servers. Click **Copy Stdio Config** in the **Agent** tab and paste it into your client's MCP configuration:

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
| **Semi-auto** *(Default)* | Read-only and normal operations run automatically. **Sensitive commands** (`rm -rf`, `sudo`, `reboot`, `shutdown`, `dd`, `mkfs`, `fastboot`, `flash`, `kill -9`, `send_hex`, file deletion, system path edits) pause and prompt you in the UI. |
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

## 5. Reliable Terminal Interaction & Non-Interactive Execution

- **Race-free cursors (`cursor` / `sinceCursor`)**: `send_input` captures and returns a pre-write `cursor`. Pass it as `sinceCursor` to `wait_for_output` or `read_output` for race-free waiting and incremental reads, or pass `waitPattern` directly to `send_input` to send, wait, and capture new output in one call.
- **Paced multi-line input & stateful VT cleaning**: Multi-line `send_input` payloads are normalized and chunk-paced automatically. `read_output` is backed by a stateful VT/ANSI cleaner handling colon-delimited SGR, keypad escapes, `\r` overwrites, `\b` backspaces, BEL, and split escape sequences.
- **Enhanced `list_sessions`**: Reports `state`, `cols`/`rows`, `cursor`, `idleMs`, `altScreen`, `currentLine`, and `promptHint` (`idle` / `busy` / `password_prompt` / `pager` / `alt_screen`).
- **Non-interactive exec tools**: `ssh_exec`, `adb_exec`, and `local_exec` bypass interactive PTYs and return separate `stdout`, `stderr`, `exitCode`, `timedOut`, and `durationMs` (still gated by the same security approval modes and logged in the Agent panel).
