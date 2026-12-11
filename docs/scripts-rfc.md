# RFC: Unified Script Automation (Local RPC & Stream Forwarding)

> **English** | [繁體中文](scripts-rfc.zh-TW.md)  
> Status: **Draft / Under Discussion**  
> Scope: Replacing the current block-based `macro` module and `trigger` module with a single, scriptable `scripts` automation engine.

## 1. Motivation

The current `macro` (step-based `send` / `delay` / `wait`) and `trigger` (regex -> action) modules have two structural drawbacks:

1. **Limited expressiveness**: Fixed building blocks cannot express branching (`if`/`else`), loops, regex capture extraction (e.g. parsing an IP address or error code from terminal output), retries, file/CSV logging, or external HTTP/tool integration.
2. **Conceptual overlap**: A "trigger" is simply a long-running watcher reacting to terminal output; a "macro" is a one-shot automation sequence; simple one-line snippets are already covered by Command History favorites (`Ctrl+1…9`).

Meanwhile, engineers working with embedded devices (Serial / ADB) and servers (SSH) already have their own local toolchains (Python, PowerShell, Bash, Node.js, Go binaries) and want Ternterm to **forward terminal I/O and lifecycle events to their scripts** while keeping the live terminal visible for real-time observation and manual takeover.

---

## 2. Architecture Boundary: Plugins vs. Scripts

To prevent overlap with the existing plugin system (`docs/plugins.md`), Ternterm's extensibility is split into two distinct layers:

| Dimension | **Plugins (UI Extensions)** | **Scripts (Local RPC Automation)** |
|---|---|---|
| **Purpose** | Extend Ternterm's UI and interactive workflows | Automate terminal sessions and integrate with external tools/systems |
| **Runtime** | Sandboxed `<iframe sandbox="allow-scripts">` (JS / HTML / CSS) | User's local OS process (Python, PowerShell, Bash, Node, native binary) |
| **Trust & Sandbox** | Untrusted / sandboxed (no network, no filesystem, permission consent, never presses Enter) | Trusted user script running with the user's own OS environment and packages |
| **UI Surface** | Full custom panel in the right Plugin Dock | No custom UI; emits `stderr` logs, `notify` toasts, and terminal `highlight` markers |
| **Typical Use Cases** | LLM assistant, protocol visualizers, custom dock tools | U-Boot autoboot interception, factory flashing, 100-cycle reboot stress tests, log-anomaly Slack/webhook alerts |

---

## 3. Design Trade-offs Considered

1. **Proprietary scripting DSL**: Compact, but forces users to learn a custom syntax and cannot import external libraries.
2. **Embedded interpreter (e.g. bundled Python / JS)**: Zero external dependencies, but either bloats the binary by tens of MBs (and isolates packages from the user's `venv`) or remains sandboxed away from OS/network tools.
3. **Keystroke recording/playback**: Easy for static repetition, but breaks on timing jitter or dynamic prompts.
4. **Local RPC + Stream Forwarding (Recommended)**: Keeps Ternterm a single lightweight executable, lets users write real code in any language using their own packages, and keeps the terminal tab live and interactive while the script runs.

---

## 4. Proposed `scripts` Module Architecture

### 4.1 Local RPC & Event Stream
When a script is launched against a terminal session (or attached to a machine), Ternterm starts an ephemeral loopback HTTP/NDJSON server on `127.0.0.1:0` with a per-run random bearer token, passed via environment variables:

- `TERNTERM_API=http://127.0.0.1:<port>`
- `TERNTERM_TOKEN=<random-token>`
- `TERNTERM_SESSION=<session-id>`
- `TERNTERM_MACHINE=<machine-key>`

#### Control Endpoints (RPC)
- `POST /send` — write text to the bound terminal (`{"text": "reboot\r"}`)
- `POST /send_hex` — write raw hex bytes (for Serial binary protocols)
- `POST /expect` — block until output matches substring/regex or timeout; returns matched text + capture groups
- `POST /notify` — show a toast notification in Ternterm
- `POST /highlight` — highlight the current/matched line in the terminal with a CSS color
- `POST /reconnect` — request session reconnect (where supported)
- `GET /stream` — NDJSON event stream (`data`, `line`, `disconnected`, `reconnected`, `stopping`)

#### Optional Stdio Pipe Mode
For quick zero-boilerplate scripts, an optional "Stdio forward" mode pipes ANSI-stripped terminal lines directly to the script's `stdin` and forwards `stdout` back to the terminal, while `stderr` is displayed in the script run log.

### 4.2 Zero-Dependency Helper (`ternterm.py`)
Ternterm can provide a tiny (~50-line, stdlib-only) `ternterm.py` helper in the user's scripts folder so Python scripts stay concise for both one-shot and watcher patterns:

```python
import ternterm as tt

# One-shot automation (replaces Macros)
tt.send("ifconfig eth0\r")
m = tt.expect(r"inet (\d+\.\d+\.\d+\.\d+)", timeout=5)
tt.notify(f"Device IP: {m.group(1)}")

# Long-running watcher (replaces Triggers)
for line in tt.lines():
    if "Kernel panic" in line:
        tt.highlight("#f85149")
        tt.notify("Kernel panic detected!")
```

---

## 5. Device Disconnect & Reconnect Handling

In embedded and server workflows, disconnects (USB CDC reset during reboot, ADB entering bootloader, SSH reboot) are often expected parts of the test loop rather than fatal crashes.

### 5.1 Lifecycle Events
Instead of silently killing the script on disconnect, the event stream emits explicit lifecycle events while keeping the RPC server alive:

- `disconnected` (`reason`: e.g. `eof`, `unplugged`, `closed`) — device dropped
- `reconnected` (`sessionId`) — same `machine` (same COM port / ADB serial / SSH host) came back online; RPC automatically rebinds subsequent `send` / `expect` calls to the new session
- `stopping` — user clicked **Stop** or closed Ternterm (grace period before force termination)

### 5.2 Fail-Fast Default vs. Explicit Reconnect
- **Default (Fail-Fast)**: If a script calls `send()` or `expect()` while disconnected, the RPC returns `410 Gone` (`DisconnectedError` in Python), so scripts that do not handle disconnects fail cleanly instead of hanging.
- **Explicit Reconnect**: Scripts testing reboots or hot-plugs can opt in:
  ```python
  for i in range(1, 101):
      tt.send("reboot\r")
      tt.wait_disconnect(timeout=15)
      tt.wait_reconnect(timeout=60)
      tt.expect(r"login:", timeout=30)
      tt.log(f"Cycle {i} passed")
  ```
- **Per-transport reconnect behavior**:
  - **Serial**: leverages Ternterm's existing hot-plug auto-reconnect; emits `reconnected` when the port returns.
  - **ADB**: watches `devices:changed` for the same serial returning to `device` state and re-attaches.
  - **SSH**: script can invoke `tt.reconnect()` or wait for the user to reconnect to the same host.

### 5.3 Process Cleanup (No Zombie Scripts)
Clicking **Stop**, closing the app, or disabling the `scripts` module closes the RPC server and terminates the entire child process tree (Windows Job Object / Linux process group `SIGTERM` -> `SIGKILL`).

---

## 6. Collaborating with AI Agents (Scripts + LLM / MCP)

Once Ternterm exposes a clean **Local RPC + Event Stream** layer, deterministic **Scripts** and **AI Agents** become complementary rather than competing:

- **Scripts** excel at **determinism, speed, and zero token cost** (millisecond U-Boot autoboot interception, 100-cycle reboot stress tests, exact binary Hex frames).
- **Agents** excel at **handling the unexpected, authoring/fixing scripts, and high-level debugging** (diagnosing unfamiliar kernel panics, parsing novel boot logs, driving edit-build-flash-verify loops).

Three practical collaboration patterns emerge on top of the exact same RPC foundation:

### 6.1 Pattern 1: Agent as Script Author & Maintainer
- The user describes a workflow in natural language; the Agent generates a `ternterm.py` script using the RPC API.
- The user reviews and runs it — execution stays 100% deterministic, fast, and free of LLM latency or token spend.
- If a script fails (e.g. `expect` timeout after a firmware prompt change), the failure + trailing terminal lines are fed back to the Agent to patch the script.

### 6.2 Pattern 2: Script-First with Agent Escalation
- Deterministic script logic handles 99% of the normal loop.
- Only when an unexpected error or timeout occurs does the script escalate to the built-in LLM via RPC (e.g. `POST /ask_agent`):
  ```python
  try:
      tt.expect(r"login:", timeout=30)
  except tt.TimeoutError:
      report = tt.ask_agent(
          "Board failed to reach login within 30s; diagnose where boot stalled",
          context=tt.tail(80),
      )
      tt.notify(report)
  ```

### 6.3 Pattern 3: Exposing Ternterm RPC as an MCP Server
- The local RPC primitives (`sessions`, `send`, `send_hex`, `expect`, `read_screen`, `wait_reconnect`) map directly to **Model Context Protocol (MCP)** tools.
- Wrapping the local RPC with a thin MCP adapter lets external coding agents in the user's IDE drive physical hardware (Serial / ADB) and remote SSH hosts through Ternterm — closing the **code -> build -> flash/deploy -> observe real hardware log -> debug** loop.
- **Safety stays inside Ternterm**: access is opt-in per session, with configurable modes (off by default, read-only observation, or require user confirmation before sending input).

```text
                   ┌──► User scripts (Python / PS1 / Bash — fast deterministic automation)
Ternterm Local RPC ┼──► Built-in LLM escalation (diagnose unexpected failures, fix scripts)
                   └──► MCP bridge for external coding agents (IDE <-> real hardware loop)
```

---

## 7. Open Questions to Decide Before Implementation

1. **Migration / Removal**: Should `internal/trigger` and `internal/macro` be removed completely once `scripts` lands, or kept temporarily as legacy modules?
2. **Auto-Attach Rules**: Should scripts support a lightweight metadata header/manifest (e.g. auto-attach when connecting to `serial:*` or a specific SSH profile)?
3. **Script Storage & Editing**: Store user scripts in `<UserConfigDir>/Ternterm/scripts/` and allow one-click editing in Ternterm's built-in `EditorTab`?
4. **Cross-Language Helpers**: Start with `ternterm.py` (Python stdlib only) plus raw HTTP/curl docs, and add PowerShell/Node helpers later if needed?
5. **Agent / MCP Security Model**: Should MCP exposure be a separate toggleable module (`mcp`) on top of `scripts`, with per-tab read-only vs. approval-gated write permissions?
