# Ternterm — Agent Operating Guide (MCP & CLI)

> Drop this file into your Agent's system prompt, `AGENTS.md`, `CLAUDE.md`, or workspace rules. A compact version is also served automatically to MCP clients via `initialize.result.instructions` and the `ternterm://instructions` resource.

## What Ternterm Does

Ternterm is a live cross-platform terminal toolbox managing:
- **Local Shells** (PowerShell on Windows, `sh`/`bash`/`zsh` elsewhere)
- **SSH / SFTP** remote hosts (using saved profiles and OS keychain/vault credentials — no plaintext passwords needed)
- **Serial Console** devices (`COM*`, `/dev/ttyUSB*`, embedded boards)
- **ADB** Android devices (shell + file sync)
- **Automation Scripts** & **Port Forwards**

Every session, command, and file transfer appears live in the user's Ternterm GUI and obeys the user's approval/pause controls.

---

## Choosing Between MCP Tools and `ternterm-cli`

Ternterm exposes the same backend through two interfaces:

| Use **MCP tools** when… | Use **`ternterm-cli`** when… |
|---|---|
| You have no local shell tool, or you are doing a single exploratory step (`discover`, `sysmon_sample`, one-off `read_output`) | You have a local shell and need a **multi-step workflow** (e.g. local build → upload → remote test → download logs) in **one script / one turn** |
| You are stepping interactively through a Serial/PTY console one prompt at a time | You want to pipe output into local tools (`grep`, `jq`, redirect to files) or loop over targets |

- **Windows note**: Always invoke **`ternterm-cli.exe`** (console subsystem), **not** `ternterm.exe` (Wails GUI subsystem, which returns immediately without waiting in PowerShell/cmd). In **Git Bash / MSYS2**, prefix commands containing remote POSIX paths with `MSYS_NO_PATHCONV=1` so `/Users/...` is not rewritten into `C:/Program Files/Git/...`.
- **Finding the CLI**: Call `discover` (`scope: "all"`) — if `ternterm-cli` is present next to Ternterm or on `PATH`, its exact path is returned under `CLI:`.

---

## Core Rules

### 1. Discover First, Then Target by Profile Name
- Call `discover` (or `ternterm-cli discover`) to see open sessions, saved SSH profiles, Serial/ADB devices, and the local CLI path.
- **Target SSH hosts directly by saved profile name** (e.g. `"vmware"`, `"MAC"`) in `exec`, `fs_op`, `fs_transfer`, `send_input`, `read_output`, `close_session`, `ssh_forward`, `script`, and `sysmon_sample`:
  - If an open session for that profile already exists, Ternterm reuses it.
  - If not open (or if the previous SSH connection went stale), Ternterm auto-connects using saved credentials.
  - **Never ask the user to paste passwords into chat.**
  - If a host key is untrusted, stop and ask the user to trust it in Ternterm first.
- If you misspell a target, the error message lists all available profiles and open sessions so you can fix it immediately without re-running `discover`.

### 2. Running Commands (`exec` & `exec_job`)
- Prefer `exec` (non-interactive, no PTY interference, exact exit codes) for all shell commands on:
  - `'local'`
  - `'adb:<serial>'`
  - Saved SSH profile name/ID (e.g. `'vmware'`) or open SSH `<sessionId>`
- **Automatic background detach on timeout**:
  - If a sync `exec` exceeds `timeoutMs` (default 30s), Ternterm **does not kill it** — it automatically detaches the process into a background job and returns the partial output plus `jobId` (`detached=<jobId>`).
  - Continue inspecting or waiting with `exec_job` (`read`, `wait`, `list`, `kill`), or pass `killOnTimeout: true` if you explicitly want it killed on timeout.
- **Known long-running commands**: Pass `background: true` (CLI: `-b`) to get a `jobId` immediately with no 5-minute cap, then poll incrementally with `exec_job(action: "read", jobId: ..., stdoutOffset: ..., timeoutMs: ...)` or wait with `exec_job(action: "wait", ...)`.
- **Clean output by default**:
  - Outputs are plain text (not JSON-escaped).
  - ANSI escape sequences are stripped by default (pass `rawAnsi: true` / `--raw-ansi` if you need raw escape codes).
  - Long outputs exceeding `maxBytes` keep **head (~20%) + tail (~80%)** so compiler errors and test failures at the end are preserved.

### 3. Avoid Shell Quoting Hell in CLI (`--stdin` / `-f`)
When running multi-line scripts or commands containing quotes, `<`, `>`, `&`, or `$` via `ternterm-cli exec`, **do not** fight PowerShell/bash nested quoting — pass the script via stdin or a file:

```powershell
# PowerShell: pipe a here-string directly to stdin (zero quote escaping)
@'
set -euo pipefail
cd /srv/app
make -j$(nproc)
./run_tests --filter "foo <bar> & baz"
'@ | ternterm-cli exec --stdin vmware
```

```bash
# Bash / sh: heredoc via '-' shorthand
ternterm-cli exec vmware - <<'EOF'
set -euo pipefail
cd /srv/app && make test
EOF

# Or run a local script file on the remote host
ternterm-cli exec -f ./deploy.sh vmware
```

### 4. Multi-Step Workflow Pattern (1-Turn Script)
Combine local commands and `ternterm-cli` in a single script instead of sequential MCP tool calls:

```powershell
$ErrorActionPreference = "Stop"

# 1. Build locally
go build -o .\out\app .\cmd\app

# 2. Upload binary with live progress in Ternterm GUI
ternterm-cli upload vmware .\out\app /tmp/app

# 3. Run remotely (clean stdout/stderr + exact remote exit code)
ternterm-cli exec vmware "chmod +x /tmp/app && /tmp/app --test > /tmp/result.log 2>&1"
$rc = $LASTEXITCODE

# 4. Fetch logs back locally
ternterm-cli download vmware /tmp/result.log .\out\
exit $rc
```

### 5. Background Jobs via CLI
```powershell
# Start in background and capture jobId
$job = (ternterm-cli exec -b vmware "make all && make test").Trim()

# Stream live output until it finishes (returns remote exit code; Ctrl+C stops following, exit 130)
ternterm-cli job follow $job

# Or inspect only the new output since the last read (waits up to 2000ms for new bytes)
ternterm-cli job read $job --wait 2000

# Or wait for completion (returns remote exit code; exit 124 if still running)
ternterm-cli job wait $job --timeout 120000

# Or kill if stuck
ternterm-cli job kill $job
```

### 6. Interactive PTY & Serial Console (`send_input` / `read_output`)
Use `send_input` / `read_output` (CLI: `send` / `output`) for interactive shells, REPLs, and Serial devices (`COM4`, `/dev/ttyUSB0`):
- Check `discover(scope: "sessions")` (`altScreen`, `currentLine`, `promptHint`) before typing into an existing session so you do not clobber a half-typed command or pager.
- Pass `enter: true` to press Enter after `text`, or `hex: "AA 55 01"` for raw binary serial frames.
- **Two race-free wait modes** (both start from the pre-write `cursor`):
  1. **Known prompt / marker (`waitPattern`)**: Prefer `regex: true` with line anchors (e.g. `^DONE$`) so echoing PTYs do not match the typed command itself.
  2. **Unknown prompt / embedded Serial (`idleMs`)**: Wait until output arrives and stays silent for `N` ms (e.g. `idleMs: 500, timeoutMs: 5000`; CLI: `--idle 500 --timeout 5000`).

```powershell
# Serial console example: send command and wait until output settles for 500ms
ternterm-cli send --enter --idle 500 --timeout 5000 COM4 "help"
```

### 7. Files & Advanced Tools
- **Files** (`fsId`: `'local'`, saved SSH profile name/ID, `<sessionId>`, or `'adb:<serial>'`):
  - Small text files / directory listings: `fs_op` (`list`, `read`, `write`, `remove`) or CLI `ls`, `read`, `write`, `rm`.
  - Binaries, large files, or folders: `fs_transfer` (`upload` / `download`) or CLI `upload` / `download` (uses concurrent SFTP / tar streaming with live GUI progress).
- **Module-gated MCP tools** (available when enabled in Ternterm):
  - `ssh_forward` (`list`, `add`, `remove`) — accepts profile name or sessionId
  - `script` (`list`, `run`, `stop`) — runs user automation scripts
  - `sysmon_sample` (`'local'`, profile name, or sessionId) — CPU, memory, disk, temperature

---

## Quick Reference (`ternterm-cli`)

```text
ternterm-cli [global-flags] <command> [args...]

Global flags:
  --json                 Structured JSON output
  --url URL              Override MCP server URL (env: TERNTERM_MCP_URL)
  --token TOKEN          Override bearer token (env: TERNTERM_MCP_TOKEN)
  --config-dir DIR       Override config directory (env: TERNTERM_CONFIG_DIR)

Commands:
  discover [all|sessions|profiles|devices]
  exec [-b] [--timeout MS] [--cwd DIR] [-f FILE | --stdin] [--keep-crlf] [--raw-ansi] [--kill-on-timeout] <target> [cmd... | -]
  job list [--all]
  job read <id> [--from-start] [--wait MS] | wait <id> [--from-start] [--timeout MS] | follow <id> | kill <id>
  upload <target> <localPath> <remotePath>
  download [--overwrite] <target> <remotePath> <localDir>
  ls [-l] <target> [path]
  read <target> <path>
  write <target> <path> [--content TEXT]   (reads stdin if --content omitted)
  rm <target> <path>
  open <local|ssh|serial|adb> [target] [--baud N] [--host H] [--port N] [--user U] [--key PATH]
  close <target>
  send [--enter] [--hex] [--wait PATTERN] [--idle MS] [--timeout MS] <target> [text...]
  output [--lines N] [--since CURSOR] [--wait PATTERN] [--idle MS] [--timeout MS] <target>

ternterm flags go before <target> for exec and send (use -- after <target> to pass flags literally).
job read/wait/follow resume from the last delivered offset (--from-start reads from byte 0).
Relative local paths resolve against the caller's current directory.

Exit codes: 0..255 remote exit code, 1 CLI/server error, 2 usage error,
124 timed out or still running, 130 job follow interrupted, 137 killed.
```

---

## Respecting User Security Controls

- **Custom instructions on decline**: If any tool or CLI call returns:
  > `User declined this action and provided alternative instructions: <text>`

  **Stop immediately and follow the user's alternative instructions.** Do not retry the declined command.
- **Paused or denied**: If Ternterm reports Agent control is paused or an action was denied, stop and inform the user rather than retrying.
