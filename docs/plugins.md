# Writing FreeXtern plugins

A plugin is a folder with a manifest, a script and (optionally) a style
sheet. It runs in its own sandboxed panel in the plugin dock (🧩 Plugins, top
right) and talks to the app only through the global `fx` object.

```
my-plugin/
  plugin.json
  main.js
  style.css      (optional)
```

Put your own plugins in `%APPDATA%\FreeXtern\plugins\` (Windows) or
`~/.config/FreeXtern/plugins/` (Linux); **Home → Plugins → My plugins folder**
opens it. Bundled plugins live in the repo's [`plugins/`](../plugins) folder.

## plugin.json

```json
{
  "id": "my-plugin",
  "name": "My plugin",
  "version": "1.0.0",
  "description": "One line shown in the plugin list.",
  "icon": "🔧",
  "main": "main.js",
  "style": "style.css",
  "permissions": ["terminal.read", "llm", "storage"]
}
```

`id` is lowercase letters, digits and `-`. A plugin starts switched off; when
the user enables it they see the permissions it asks for. If a new version
asks for more, it stays off until the user agrees again.

| Permission | Allows |
| --- | --- |
| `terminal.read` | `fx.terminal.list/active/read/readText`, and the output/input/active/sessions events |
| `terminal.write` | `fx.terminal.write` (type text into a terminal) |
| `llm` | `fx.llm.chat`, `fx.llm.settings` |
| `storage` | `fx.storage.*` (the plugin's own JSON data, max 2 MB) |
| `clipboard` | `fx.clipboard.write` |
| `files.save` | `fx.files.save` (the user picks where in a save dialog) |

## The sandbox

The panel is an `<iframe sandbox="allow-scripts">` with an opaque origin and a
Content-Security-Policy that blocks all network access. So a plugin:

- cannot `fetch`, load remote scripts/images/fonts, or open windows;
- cannot reach the app's window, its bindings or `localStorage`;
- cannot submit `<form>`s (handle Enter / button clicks in JS instead);
- gets everything else through `fx`, which checks the permissions above.

The page already has a dark theme matching the app: CSS variables (`--bg`,
`--panel`, `--fg`, `--muted`, `--accent`, `--border`, `--danger`, `--ok`) and
styled `button`, `button.primary`, `input`, `select`, `textarea`.

## API

All calls return Promises.

### Terminals

```js
const sessions = await fx.terminal.list()   // [{id, kind, title, active}]
const s = await fx.terminal.active()        // current terminal or null
await fx.terminal.write(s.id, 'ls -la')     // types it; add '\r' to press Enter

// What the screen shows now (the rendered buffer, colors removed):
const text = await fx.terminal.readText(s.id, 200)   // last 200 lines as one string
const r = await fx.terminal.read(s.id, {from: 120, maxLines: 500})
// r = {start, rows, wrapped, cursor}: rows[0] is buffer row `start`,
// wrapped[i] is true when row i continues row i-1, cursor is the cursor's row.
fx.terminal.joinRows(r.rows, r.wrapped)     // rows -> text, soft wraps joined

fx.terminal.onOutput(({id, data}) => {})    // text printed (raw, with ANSI codes)
fx.terminal.onInput(({id, data, cursor}) => {}) // what the user typed (raw keys) + cursor row
fx.terminal.onActive(session => {})         // the current terminal changed
fx.terminal.onSessions(list => {})          // terminals opened/closed

fx.text.stripAnsi(data)                     // remove colors/cursor codes
```

`kind` is `local`, `ssh`, `serial` or `adb`. Output arrives in batches of up
to 100 ms. Prefer `read`/`readText` over rebuilding the screen from
`onOutput`: shells that redraw their line (PowerShell, zsh) send cursor moves
that plain text can't follow, while `read` returns what is actually on screen.
Row numbers are buffer rows, so they stay valid until the scrollback drops them
(then `read` returns a later `start` than you asked for).

### Local LLM

The user sets the server and model in **Home → Plugins → LLM settings**
(any OpenAI-compatible server: Ollama, LM Studio, llama.cpp, vLLM).

```js
const ctl = new AbortController()
const text = await fx.llm.chat(
  [{role: 'system', content: 'You are terse.'}, {role: 'user', content: 'hi'}],
  {onDelta: (delta, full) => render(full), json: false, temperature: 0.2, signal: ctl.signal},
)
ctl.abort()                    // cancels a running reply

fx.llm.stripThinking(text)     // drops <think>…</think> from reasoning models
fx.llm.splitThinking(text, {streaming: true})
                               // {thinking, body, thinkingOpen}; also handles a lone
                               // "</think>" and untagged "Thinking Process:" while streaming
fx.llm.parseJSON(text)         // first JSON object/array in a reply
await fx.llm.settings()        // {baseUrl, model}
```

### Other

```js
await fx.storage.set('history', [...])   // any JSON value; null deletes
await fx.storage.get('history')
await fx.storage.all()
await fx.clipboard.write(text)
await fx.files.save('script.sh', text)   // returns the chosen path, '' if canceled
await fx.ui.notify('Saved')              // small message in the app
await fx.ui.openLLMSettings()
await fx.ui.focusTerminal()
fx.ui.isVisible()                        // is the plugin's panel shown?
fx.ui.onVisibility(visible => {})        // pause background work while hidden
fx.plugin                                // {id, name, version, permissions}
```

## Developing

Edit the files, then press ⟳ in the dock to reload the plugin. For bundled
plugins, start the app with `FREEXTERN_PLUGINS_DIR=<repo>\plugins` so it reads
them from disk instead of the copy embedded in the exe. `console.log` output
shows in the web inspector (right-click → Inspect in `wails dev`).
