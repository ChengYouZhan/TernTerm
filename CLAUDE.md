# Ternterm — notes for Claude

Cross-platform terminal toolbox (SSH, SFTP, Serial, ADB, local shell) in the
spirit of MobaXterm, but its own product: never use another product's name,
logo or look in the UI or docs.

## Stack

- Go + Wails v2 backend, React + TypeScript + xterm.js frontend (`frontend/`).
- Windows and Linux are the targets that must work. macOS is later and cannot
  be tested by the owner — keep code portable but don't block on it.
- The owner knows Go, not Rust. Prefer clear, idiomatic Go over clever code;
  explain non-obvious Go/Wails behaviour in comments.
- User-facing replies are in Traditional Chinese (zh-TW). Code, comments,
  identifiers and commit messages are in English. The UI text is English.

## Commands (PowerShell)

```powershell
wails dev                  # hot-reload dev app; browser at http://localhost:34115
wails build                # release exe -> build/bin/ternterm.exe
go test ./...              # backend tests
go vet ./...
cd frontend; npx tsc --noEmit   # frontend type-check
go run ./cmd/devsshd       # local SSH+SFTP test server (see its doc comment; -shell for Git Bash)
go run ./cmd/devllm        # fake OpenAI-compatible LLM on 127.0.0.1:11435 (model devllm)
go run ./cmd/genicon       # regenerate the app icon (PNG, ICO, SVG, Android) from one shape list
go run ./cmd/gensite       # regenerate docs/zh-TW/ and sitemap.xml after editing docs/index.html or its zh-TW.json
```

Android (Git Bash, with `ANDROID_HOME` and `JAVA_HOME` set; see docs/android.md):

```bash
(cd frontend && npm run build:mobile); ./scripts/android-core.sh; (cd android && ./gradlew :app:assembleDebug)
```

`build/bin/ternterm-dev.exe` belongs to `wails dev` and is deleted when it
rebuilds or exits — never tell the user to run it.

`wails dev` / `wails build` regenerate `frontend/wailsjs/` (TS bindings for
methods on `App`). Run `wails generate module` after changing `App`'s method
signatures if you need the types before a build.

## Name

The app was called FreeXtern before; it is now Ternterm (module `ternterm`,
`ternterm.exe`, `%APPDATA%\Ternterm`, env vars `TERNTERM_*`). Keep the two
legacy fallbacks until a later major version: `internal/config/migrate.go`
copies the old `FreeXtern` folder on first run, and `secrets.Keychain` reads
the old `FreeXtern` keychain service when a key is missing.

License: Apache-2.0 (`LICENSE`, `NOTICE`). The name and icon are not
covered by it. Only add dependencies with compatible licenses (MIT, BSD,
Apache-2.0, ISC, MPL-2.0 for unmodified use); no GPL/AGPL.

## Architecture (micro-kernel)

- `internal/module`: every feature is a `module.Module` (ID/Name/DefaultEnabled/
  Start/Stop), registered in `app.go`, and can be switched off at runtime.
  A disabled module must not run anything and must close its sessions in Stop.
- `internal/terminal`: one `Backend` interface (Read/Write/Resize/Wait/Close)
  for every terminal kind. The manager wraps backends so Close runs once —
  go-pty's ConPTY crashes the whole process (0xc0000374) on a double Close.
- `internal/events`: backend -> UI events. Keep event names documented in README.
- `app.go` is a thin bridge: no logic there, only delegation to `internal/`.
- Devices: `internal/device.Registry` diffs snapshots and emits
  `devices:changed` only on real changes. Serial is polled (2s); ADB uses the
  adb server push protocol (`host:track-devices-l`), never `adb.exe` parsing.
- SSH host keys: trust-on-first-use with an explicit UI confirmation; a
  changed host key is refused unless the user explicitly confirms replacing
  it in the UI (re-flashed embedded devices get new keys); the replace must
  carry the exact new fingerprint the user saw. Never replace silently.
- Secrets (SSH passwords) live in the OS keychain (`internal/secrets`), or,
  when no keychain exists (e.g. headless Linux), in `vault.json` encrypted
  with a master password (Argon2id + XChaCha20-Poly1305). Never in
  config.json or logs. `TERNTERM_SECRETS=vault` forces the vault.
- Remote editing: built-in CodeMirror editor (`EditorTab.tsx`) or the OS
  default app with auto-upload on save (`sftpfs/external.go`). Both detect
  server-side changes (size + mtime) and ask before overwriting.
  Root-owned files go through `sftpfs/sudo.go` (`sudo -S`, content staged
  in a 0600 temp file so the password, sent only on stdin, can never land
  in the file). The sudo password is kept in memory per editor tab only.

## Android

- SSH and data stay in Go (`internal/mobilecore`, bound through `mobile/`), so
  connections survive Android destroying the page. Kotlin (`android/`) only
  does what needs the platform; the UI is `frontend/src/mobile/`.
- Nothing `mobilecore` imports may depend on Wails, or on running programs:
  Cloudflare Access is `internal/cfaccess`, not the `cloudflared` binary.
- Secrets and private keys go through `secrets.Sealed` (Android Keystore).
- Never change the application ID, and never commit a signing key.
- Test on an emulator, not on the owner's phone.

## Plugins

- Plugins are JS only (no WASM/Go plugins): a folder with plugin.json +
  script, run by the UI in `<iframe sandbox="allow-scripts">` (opaque origin)
  with a CSP that blocks all network. Never add `allow-same-origin`, never
  relax the CSP, never give plugins a raw passthrough to Wails bindings.
- Every `fx` call is checked against granted permissions in
  `frontend/src/plugins/PluginDock.tsx` (and disk-touching calls again in
  `internal/plugin`). New capabilities need a new permission + docs/plugins.md.
- LLM access goes through `internal/llm` (OpenAI-compatible, streaming).
- Bundled plugins live in `plugins/` and are embedded; `TERNTERM_PLUGINS_DIR`
  loads them from disk for development (the ⟳ in the dock reloads one).
- Plugins read the screen with `fx.terminal.read` (rendered xterm buffer), not
  by replaying raw output: shells that redraw their line garble the stream.
- LLM output is rendered as DOM nodes, never innerHTML. Plugins never press
  Enter for the user: "Insert" types a command, the user runs it.

## File transfer rules

- SFTP must use pkg/sftp's concurrent reads/writes (plain sequential SFTP is slow).
- Folders move as one tar stream over an SSH exec channel (`tar -cf -` /
  `tar -xf -`) and folder deletes use `rm -rf`, when the remote shell has
  them (probed once per connection); otherwise fall back to per-file SFTP.
  The UI shows the engine. Tar extraction must never write outside the
  target folder (`xfer.ExtractTar`). rsync is postponed.

## Conventions

- Every bug fix gets a regression test that fails without the fix.
- Tests must not need real hardware or network: use fakes (net.Pipe, in-process
  SSH server, temp dirs).
- Don't open the user's real serial ports or run state-changing ADB commands
  while verifying; read-only commands only.
- To try serial features, set `TERNTERM_DEV_SERIAL=1` (the `wails-dev` launch
  config does): it lists a fake `LOOP0` port that echoes what is sent and
  prints a tick line every second (`internal/serialconsole/devloop.go`).
- Roadmap lives in README.md — update its checkboxes when finishing a feature.
