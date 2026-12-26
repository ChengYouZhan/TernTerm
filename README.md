<p align="center"><img src="docs/ternterm.svg" width="128" alt="Ternterm icon: a tern as the terminal prompt, followed by a cursor"></p>

<p align="center"><b>English</b> | <a href="README.zh-TW.md">繁體中文</a></p>

# Ternterm

**A desktop terminal for SSH/SFTP, serial consoles, ADB and local shells, with a built-in MCP server:
AI agents work in your terminals while you watch every command and approve the risky ones.**

[![Latest release](https://img.shields.io/github/v/release/ChengYouZhan/TernTerm)](https://github.com/ChengYouZhan/TernTerm/releases/latest)
[![License: Apache-2.0](https://img.shields.io/github/license/ChengYouZhan/TernTerm)](LICENSE)
[![M8ven Score](https://m8ven.ai/badge/mcp/chengyouzhan-ternterm-kdhcq7?v=7d72a596db2af5338b11a10a6d272e21&variant=verified)](https://m8ven.ai/mcp/chengyouzhan-ternterm-kdhcq7?s=readme)

**[Download for Windows](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe)** · [Linux (x64)](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-linux-x64.tar.gz) · [Android (test release)](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-android.apk)
· [All releases](https://github.com/ChengYouZhan/TernTerm/releases) · [Website](https://chengyouzhan.github.io/TernTerm/)
· [MCP guide](docs/mcp-guide.md) · [Glama listing](https://glama.ai/mcp/servers/ChengYouZhan/TernTerm)

![Demo: an agent fixes a config file over SSH and waits for approval before deleting a folder](docs/images/demo-mcp.gif)

An AI agent (here a local Qwen3.5 35B) works through the built-in MCP server. It finds and fixes a wrong
database port on a demo server, and its `rm -rf` waits for approval.

## Features

- **One window for every connection:** local shell, SSH with an SFTP file panel, serial console with a hex view,
  and ADB shell and files. Plugged-in serial ports and Android devices show up on their own.
- **Built-in MCP server:** Claude Desktop, Cursor, Claude Code and other MCP clients can open sessions, run
  commands, read output and move files. It is off by default and listens on `127.0.0.1` only.
- **You stay in control:** tabs an agent opens carry an `AI` badge and stream live, commands like `rm -rf`,
  `sudo` or `reboot` wait for your approval, and **Pause** blocks every agent write at once.
- **Edit remote files:** built-in editor or your own app with upload on save; root-owned files open with sudo.
- **Reach anything:** ProxyCommand and Cloudflare Access, SSH port forwarding (`-L` / `-R` / `-D`), and serial
  ports that reconnect when re-plugged.
- **SSH on your phone:** the Android app takes its sessions from a desktop backup, with command history,
  terminal keys above your keyboard and built-in Cloudflare Access ([guide](docs/android.md)).
- **Light by design:** a micro-kernel with modules; anything you switch off in Settings does not start.

Windows and Linux first; macOS builds exist but are untested. The Android app is a first test release.

## Install

**Windows:** [download the installer (x64)](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe), or run it from PowerShell:

```powershell
irm https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe -OutFile $env:TEMP\ternterm-setup.exe; & $env:TEMP\ternterm-setup.exe
```

**Linux (x64):**

```sh
mkdir -p ternterm && curl -L https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-linux-x64.tar.gz | tar xz -C ternterm && ./ternterm/ternterm
```

**Android 8.0+ (arm64, test release):** open [Ternterm-android.apk](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-android.apk)
on the phone and allow your browser to install apps when Android asks. It is not in the Play Store yet.
The [Android guide](docs/android.md) shows how to bring your sessions along.

These links always point to the latest release. The Windows installer needs no admin rights, installs to
`%LOCALAPPDATA%\Programs\Ternterm` and can put `ternterm-cli` on your PATH. There is also a
[portable zip](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-portable.zip): unzip anywhere and run `ternterm.exe`;
**Settings → Command-line tool** puts `ternterm-cli` on PATH.
Windows 10/11 needs the WebView2 runtime, which Windows 11 already has.
The exe is not code-signed yet, so SmartScreen may warn on first launch: choose **More info → Run anyway**.
Untested macOS builds are on the [releases page](https://github.com/ChengYouZhan/TernTerm/releases);
you can also build from source (see [Development](#development)). [What's new](https://github.com/ChengYouZhan/TernTerm/releases/latest)

## Connect an MCP client

1. In Ternterm, open the **Agent** tab in the left sidebar and click **Enable MCP Server**.
2. Click **Copy MCP Config** and paste it into your client's MCP settings (Claude Desktop, Cursor, Claude Code, …).
   It already holds the path to your Ternterm:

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

3. Keep Ternterm open and ask your agent to connect to a server or device. In the default **Semi-auto** mode,
   reads and normal commands run on their own and risky ones wait for you in the Agent tab.

`ternterm --mcp-stdio` opens no second window; it bridges to the running app. HTTP/SSE, the control modes,
the full tool list and `ternterm-cli` are in the [MCP guide](docs/mcp-guide.md).

## Screenshots

| SSH terminal + SFTP file panel | Built-in editor (remote file) |
|---|---|
| ![SSH session with the file panel](docs/images/ssh-session.jpg) | ![Editing config.yaml on the server](docs/images/editor.jpg) |
| **New SSH session (Cloudflare Access)** | **Serial console, hex view** |
| ![SSH dialog with the Cloudflare Access proxy](docs/images/ssh-dialog.jpg) | ![Serial port in hex view](docs/images/serial-hex.jpg) |

## Quick start

**SSH to a server**

1. Click **+ SSH…**, fill in *Host*, *Port* and *User*, choose *Password* or *Private key*.
2. Click **Connect** (or **Save** to keep it in the sidebar for later without connecting).
3. The first time, check the host key fingerprint and click **Trust and connect**.
4. The file panel on the left follows the session: double-click to open folders, drag files in to upload,
   double-click a file to edit it in the built-in editor.

**Through Cloudflare Access** (e.g. a Raspberry Pi behind a Cloudflare Tunnel)

1. Install `cloudflared` (`brew install cloudflared`, `winget install Cloudflare.cloudflared`, …).
2. In the SSH dialog set *Proxy / Tunnel* to **Cloudflare Access (cloudflared)** and use the Access hostname
   (e.g. `ssh.example.com`) as *Host*. Ternterm runs `cloudflared access ssh --hostname %h` for you;
   the first connection opens a browser for the Access login.

**Serial / ADB**

Plugged-in serial ports and Android devices appear in the sidebar on their own. Click one, pick the baud
rate and connect; switch the view to **Hex** for binary protocols.

Closed the SSH dialog halfway? Your settings are kept as a draft and come back next time (passwords are never
kept). A failed connection still saves the session, so you only fix what was wrong.

## Development

Stack: **Go + [Wails v2](https://wails.io)** (backend), **React + TypeScript + xterm.js** (frontend).

Requires Go 1.22+, Node.js 20+, and the Wails CLI:

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

> `build/bin/ternterm-dev.exe` is a temporary binary owned by `wails dev` and is automatically deleted on
> rebuild or exit — do not run it directly. For a standalone executable, run `wails build` and use `ternterm.exe`.

```powershell
wails dev      # hot-reload dev mode (also accessible at http://localhost:34115)
wails build    # release binary -> build/bin/ternterm(.exe)
go test ./...  # backend unit tests
go run ./cmd/devsshd   # local SSH+SFTP test server on 127.0.0.1:2222 (user/pass: dev / dev)
go run ./cmd/devllm    # fake OpenAI-compatible LLM on 127.0.0.1:11435 (model: devllm) for testing plugins
$env:TERNTERM_DEV_SERIAL = '1'   # lists a fake LOOP0 serial port (echo + tick lines) for trying serial features
go run ./cmd/genicon   # regenerate icons (build/appicon.png, build/windows/icon.ico, docs/ternterm.svg)
```

On Linux, install `libgtk-3-dev libwebkit2gtk-4.1-dev` (and build with `-tags webkit2_41`).

## Architecture

```
main.go / app.go          Wails entry point; App is a thin bridge exposed to the frontend
internal/
  module/                 Micro-kernel: Module interface + Manager (start/stop/runtime toggle)
  config/                 User configuration (<UserConfigDir>/Ternterm/config.json)
  events/                 Emitter: backend -> frontend events (decoupled from Wails runtime)
  wailsevents/            The desktop's Emitter (Wails runtime)
  terminal/               Terminal session manager; shared Backend interface (PTY/SSH/Serial/ADB)
  localshell/             Module: local shell (Windows ConPTY / Unix PTY) + local file manager (drive listing, copy queue, editor)
  sshterm/                Module: SSH (password/key, ProxyCommand/Cloudflare Access, TOFU known_hosts, saved profiles, ~/.ssh/config import)
  sshfwd/                 Module: SSH port forwarding (Local -L, Remote -R, Dynamic SOCKS5 -D; reuses SSH conn)
  sysmon/                 Module: system monitor over SSH (/proc + df + who + temps) and locally on Windows (Win32 APIs) & Linux
  sessionlog/             Module: live terminal log recording (optional ANSI stripping & timestamps)
  scripts/                Module: programmatic script automation (local HTTP/NDJSON RPC + stdio pipe + ternterm.py)
  mcp/                    Module: built-in MCP Server (off by default; HTTP/SSE + --mcp-stdio, semi-auto/manual/full-auto)
  backup/                 Export & import settings, SSH profiles (no passwords) & favorite commands as JSON
  updater/                Manual GitHub Release update checker (SHA-256 verify, 403 web-redirect fallback, extract & restart)
  xfer/                   Shared transfer queue + tar pack/unpack (used by SFTP & ADB panels)
  sftpfs/                 Module: SFTP file panel (reuses SSH conn, concurrent R/W, tar over SSH for folders)
                          + remote editing (edit.go built-in editor, external.go auto-upload on save,
                            sudo.go read/save as root via sudo)
  secrets/                OS keychain; falls back to master-password encrypted vault.json
  osutil/                 Open files with OS default app, open folders, reveal in file manager
  testsshd/               In-process SSH+SFTP test server (shared by unit tests and cmd/devsshd)
  serialconsole/          Module: Serial Console (baud/parity/stop bits/Enter newline, auto-reconnect on re-plug)
  history/                Module: per-machine command history & favorites (history.json, plain text;
                          commands typed with a leading space are not recorded)
  adb/                    Module: ADB (adb server protocol: track-devices, shell v2, sync file transfers)
  textfile/               Shared text handling for the built-in editor (newlines, BOM, conflict checks)
  plugin/                 Module: plugin discovery (bundled + user folder), permissions, plugin storage
  llm/                    Local LLM client (OpenAI-compatible streaming API)
  fakesh/                 Test helper: fake remote shell commands (tar/rm/mkdir/mv/du)
  device/                 Device registry + serial port polling (2s interval, emits only on real changes)
  cfaccess/               Cloudflare Access client for the phone (browser login + WebSocket, no cloudflared)
  mobilecore/             Backend of the Android app: JSON calls around sshterm, history & backup
mobile/                   gomobile binding of mobilecore
android/                  Android app (Kotlin shell; see docs/android.md). Its UI is frontend/src/mobile/
frontend/src/
  App.tsx                 Home tab + sidebar (switches to active pane's file panel) + split-view tabs
  MenuBar.tsx             Frameless custom titlebar & menus (File / Edit / View / Settings)
  SettingsDialog.tsx      Unified Settings modal (Appearance & Language, Modules, Plugins)
  Dialogs.tsx             Serial / ADB / SSH connection dialogs (ProxyCommand, host key prompt, vault unlock)
  FilePanel.tsx           File browser (shared by Local, SFTP & ADB; icons, sorting, filter, drag-drop, mouse side buttons & keyboard shortcuts)
  fileApi.ts              File panel backend router (Local / SFTP / ADB by fsId)
  ImageTab.tsx            Built-in image preview tab (zoom, fit, checkerboard transparency)
  ScriptsPanel.tsx        Programmatic automation scripts sidebar panel (run/stop/edit/live logs)
  AgentPanel.tsx          MCP Server control, security mode, connected Agent devices, command log & approvals
  Transfers.tsx           Transfer progress list (engine, progress, status)
  i18n.tsx                Internationalization (English / Traditional Chinese)
  HistoryPanel.tsx        Command history of the current terminal's machine (favorites, Ctrl+1…9)
  cmdcapture.ts           Reads the command from the screen when Enter is pressed
  shellstate.ts           Terminal folder tracking (OSC 7) for the file panel's cd / follow buttons
  rxformat.ts             Received-data formatting: line timestamps, serial hex dump, hex parsing
  plugins/                Plugin host: PluginDock (sandboxed iframe + permission bridge), sdk.ts (fx API), settings
plugins/                  Bundled plugins (embedded into the binary)
docs/plugins.md           Plugin developer guide
  EditorTab.tsx           Built-in CodeMirror editor tab (toolbar, Ctrl+S remote save, conflict handling)
  TerminalView.tsx        xterm.js <-> backend session (copy/paste, search bar, dark/light themes,
                          timestamp gutter, serial Text/Hex bar)
```

### Events

| Event | Payload |
|---|---|
| `term:data:<id>` | base64-encoded terminal output |
| `term:exit:<id>` | exit reason |
| `devices:changed` | full device snapshot (emitted only on changes) |
| `transfer:update` | single transfer snapshot (throttled to at most once per 150ms) |
| `llm:chunk` / `llm:done` | LLM streamed chunks / completion (keyed by request id) |
| `edit:update` | external edit state (`watching` / `uploading` / `synced` / `conflict` / `error` / `stopped`) |
| `history:changed` | machine key whose command history changed |
| `sshfwd:changed` | active SSH port-forward list (`[]sshfwd.TunnelStatus`) |
| `sessionlog:changed` | active terminal log recordings (`[]sessionlog.Status`) |
| `scripts:changed` | active and recent script runs (`[]scripts.RunStatus`) |
| `scripts:notify` | toast notification triggered by a running script |
| `scripts:highlight` | terminal line highlight marker triggered by a running script |
| `mcp:status` | MCP server state, control mode, pause flag & pending approval count (`mcp.StatusSnapshot`) |
| `mcp:activity` | Agent connected devices, command audit log & pending approvals (`mcp.ActivitySnapshot`) |
| `term:opened` | terminal session opened from backend (e.g. by an MCP Agent) |
| `updater:progress` | update download/verify/extract/restart progress (`updater.Progress`) |

### Adding a Module

1. Implement `module.Module` (`ID / Name / DefaultEnabled / Start / Stop`).
2. Register it in `app.go` via `mods.Register(...)`.
3. Expose any frontend-callable methods on `App` (`wails dev` automatically generates the TypeScript bindings).

## Roadmap

- [x] P1: Core skeleton, runtime module toggles, local shell, live Serial/ADB device detection
- [x] P1: SSH sessions (password/key, ProxyCommand/Cloudflare Access, host key confirmation) & saved profiles (saved even when connecting fails; an unfinished new session is kept as a draft)
- [x] P3 (early): Serial Console & ADB shell
- [x] P1: SFTP sidebar (concurrent transfers, drag-and-drop upload, transfer queue, sorting/filtering, file icons)
- [x] P2 (partial): SSH passwords in OS keychain, falling back to master-password encrypted vault
- [x] P2: Explicit confirmation prompt when an SSH host key changes
- [x] P2: Remote file editing (built-in CodeMirror editor + external editor auto-upload on save)
- [x] Edit root-owned files over SSH with sudo (offered when a save is denied, or "Edit with sudo"; the password is never stored)
- [x] P2: Home tab, automatic SFTP sidebar switching, split-pane view & draggable tabs
- [x] P2: Single tar-stream folder transfers & `rm -rf` folder delete (falls back to per-file SFTP when unavailable)
- [ ] Later: rsync over SSH (postponed)
- [x] P3: ADB file panel (sync protocol; tar for folders, shell v2 for mkdir/rename/delete; built-in editor support)
- [x] P3: Serial hot-plug auto-reconnect & Hex view (hex dump, hex send)
- [x] P4: Plugin API (sandboxed JS iframes, permission consent, per-plugin i18n, local LLM proxy; see `docs/plugins.md`)
- [x] P4: Bundled plugins — LLM Recorder (turn terminal sessions into scripts) & LLM Assistant (logs/errors/command help, collapsible thinking)
- [x] P3: Command history per machine with favorites (click types a command, Ctrl+1…9 types favorite 1–9; Enter is up to you)
- [x] P3: File panel ↔ terminal folder sync (cd the terminal here / go to the terminal's folder, via OSC 7)
- [x] P3: View → timestamp received lines
- [x] P4: SSH Port forwarding (-L / -R / -D)
- [x] P4: Programmatic Scripts engine (`docs/scripts-rfc.md`) & MCP Server with live Agent visibility (`docs/mcp-guide.md`)
- [x] P4: Local Shell file manager, mouse side-button history & keyboard shortcuts, built-in image preview (Local / SSH / ADB)
- [x] P4: System Monitor for remote SSH & local Windows/Linux (with CPU/GPU temperatures)
- [x] P4: Live terminal session logging (`.log` with ANSI stripping & timestamps) & scrollback export
- [x] P4: `~/.ssh/config` import, collapsible Saved SSH folders/tags & search
- [x] P4: Settings & profiles JSON backup/import (passwords excluded) & manual GitHub Release updater
- [x] Android app, phase 1: SSH terminal, command history, Cloudflare Access, import of the desktop backup (`docs/android.md`)
- [ ] Android app, phase 2: encrypted export file with secrets, fingerprint unlock, SFTP

## About the name

> **Tern + terminal.** A tern flies fast and migrates far — the Arctic tern travels from pole to pole every year.
> Ternterm aims to be that kind of terminal: fast, lightweight, and able to reach anywhere — remote servers,
> embedded boards over serial, and Android devices over USB — all in one window.
>
> The icon is a terminal prompt `>_`, with `>` replaced by a gliding tern: white body, light-blue wings,
> black cap, and open beak, followed by the cursor `_`. The tern stands for speed, while the terminal backdrop
> and cursor make it immediately recognizable on the taskbar. Icons are generated via `go run ./cmd/genicon`
> (outputs SVG, PNG, and ICO in one go).

## License

[Apache License 2.0](LICENSE). The Ternterm name and logo are excluded from the license grant (Section 6);
if you distribute a modified version, please use a different name and icon. See [NOTICE](NOTICE) for details.
