# Ternterm (Agent Quick Rules)

Use **Ternterm** (MCP or `ternterm-cli`) for saved SSH hosts, Serial consoles, and ADB devices (reuses saved credentials, visible in GUI).

- **MCP vs CLI**: Use MCP for single-step/interactive calls; use `ternterm-cli` (`ternterm-cli.exe` on Windows, never GUI `ternterm.exe`) to batch multi-step workflows (build → `upload` → `exec` → `download`) in one shell script. Find its path via `discover`.
- **Targets**: Pass saved SSH profile names directly (e.g. `vmware`, `MAC`), `'local'`, `'adb:<serial>'`, or `<sessionId>`. Auto-connects & reconnects; never ask for passwords.
- **Run commands**: Prefer `exec` (plain text, ANSI stripped, head+tail truncated). Sync `exec` auto-detaches to a background `jobId` on timeout (continue with `exec_job` / `job follow|read|wait|kill`; CLI `job read|wait|follow` resume from last delivered offset by default, pass `--from-start` to read from byte 0). Pass `-b` for known long jobs.
- **Avoid quoting bugs**: Put CLI flags **before** `<target>` (use `--` to pass literal flags). For multi-line or complex CLI commands, wrap in single quotes, pipe via `--stdin` / `-`, or use `-f <script>` (CRLF is normalized to LF for remote targets; pass `--keep-crlf` to disable).
- **Serial / PTY**: Use `send_input`/`read_output` (`send`/`output`) with `enter: true` and `waitPattern` (anchored regex) or `idleMs`/`--idle` (when prompt is unknown).
- **Files**: Use `fs_transfer` (`upload`/`download`, pass `--overwrite` on download to replace existing files/folders) for binaries/folders; `fs_op` (`ls [-l]`/`read`/`write`/`rm`) for small text files. Local paths must be absolute in MCP (CLI resolves relative local paths against caller cwd). In Git Bash, prefix remote POSIX paths with `MSYS_NO_PATHCONV=1`.
- **Security**: If declined with alternative instructions, follow them without retrying; if paused/denied, stop and tell the user.
- **Full CLI syntax**: Run `ternterm-cli --help`.
