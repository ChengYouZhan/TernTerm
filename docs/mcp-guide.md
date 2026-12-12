# Ternterm MCP Server — User Guide

> **English** | [繁體中文](mcp-guide.zh-TW.md) | [Agent Operating Guide](mcp-agent-instructions.md)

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
