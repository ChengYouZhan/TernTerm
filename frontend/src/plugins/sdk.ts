// The script every plugin iframe gets before its own code: it defines the
// global `fx` object (the plugin API) on top of postMessage. The iframe is
// sandboxed (scripts only, opaque origin, no network by CSP), so `fx` is the
// plugin's only way to reach the app. API reference: docs/plugins.md.
//
// Kept as a string: it runs inside the iframe, not in the app.

// Vite's ?raw import gives the file's text, so the function is both inlined
// here and unit-tested under node (thinking.test.mjs).
import THINKING_JS from './thinking.js?raw'

export const SDK_SOURCE = String.raw`
(() => {
  'use strict'
  const pending = new Map()      // call id -> {resolve, reject}
  const listeners = new Map()    // event name -> Set<fn>
  const chats = new Map()        // chat key -> {resolve, reject, onDelta, text}
  let seq = 0
  let visible = false
  let currentLang = (window.__FX_PLUGIN__ && window.__FX_PLUGIN__.lang) || 'en'
  const applyTheme = t => { document.documentElement.dataset.theme = t === 'light' ? 'light' : 'dark' }
  applyTheme(window.__FX_PLUGIN__ && window.__FX_PLUGIN__.theme)
  on('ui.visibility', d => { visible = !!(d && d.visible) })
  on('ui.lang', d => { if (d && typeof d.lang === 'string') currentLang = d.lang })
  on('ui.theme', d => { if (d && typeof d.theme === 'string') applyTheme(d.theme) })
  on('ui.fontSize', d => {
    if (d && typeof d.fontSize === 'number') {
      document.documentElement.style.setProperty('--plugin-font-size', d.fontSize + 'px')
    }
  })
  window.addEventListener('wheel', e => {
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault()
      call('ui.wheelZoom', e.deltaY < 0 ? 1 : -1).catch(() => {})
    }
  }, {passive: false})

  window.addEventListener('message', ev => {
    if (ev.source !== window.parent) return
    const m = ev.data
    if (!m || typeof m !== 'object') return
    if (m.fx === 'reply') {
      const p = pending.get(m.id)
      if (!p) return
      pending.delete(m.id)
      m.ok ? p.resolve(m.value) : p.reject(new Error(m.error))
    } else if (m.fx === 'event') {
      if (m.name === 'llm.chunk' || m.name === 'llm.done') return chatEvent(m.name, m.data)
      for (const fn of listeners.get(m.name) || []) {
        try { fn(m.data) } catch (e) { console.error(e) }
      }
    }
  })

  function call(method, ...args) {
    return new Promise((resolve, reject) => {
      const id = ++seq
      pending.set(id, {resolve, reject})
      window.parent.postMessage({fx: 'call', id, method, args}, '*')
    })
  }

  function on(name, fn) {
    if (!listeners.has(name)) listeners.set(name, new Set())
    listeners.get(name).add(fn)
    return () => listeners.get(name).delete(fn)
  }

  function chatEvent(name, d) {
    const c = chats.get(d.key)
    if (!c) return
    if (name === 'llm.chunk') {
      c.text += d.delta
      if (c.onDelta) try { c.onDelta(d.delta, c.text) } catch (e) { console.error(e) }
      return
    }
    chats.delete(d.key)
    d.error ? c.reject(new Error(d.error)) : c.resolve(d.text)
  }

  // splitThinking(text, {streaming}) -> {thinking, body, thinkingOpen}
  // (source: thinking.js, shared with its node tests)
  ${THINKING_JS}

  // Drop <think>...</think> blocks some reasoning models put in replies.
  function stripThinking(s) {
    return splitThinking(s).body
  }

  // Pull the first JSON object/array out of a reply (models like to wrap it
  // in prose or code fences).
  function parseJSON(s) {
    s = stripThinking(s)
    const fence = s.match(/` + "```" + String.raw`(?:json)?\s*([\s\S]*?)` + "```" + String.raw`/)
    if (fence) s = fence[1]
    const start = s.search(/[\[{]/)
    if (start < 0) throw new Error('no JSON in reply')
    const open = s[start], close = open === '{' ? '}' : ']'
    let depth = 0, inStr = false, esc = false
    for (let i = start; i < s.length; i++) {
      const ch = s[i]
      if (inStr) { if (esc) esc = false; else if (ch === '\\') esc = true; else if (ch === '"') inStr = false; continue }
      if (ch === '"') inStr = true
      else if (ch === open) depth++
      else if (ch === close && --depth === 0) return JSON.parse(s.slice(start, i + 1))
    }
    throw new Error('incomplete JSON in reply')
  }

  function joinRows(rows, wrapped) {
    let out = ''
    rows.forEach((r, i) => { out += (i && !wrapped[i] ? '\n' : '') + r })
    return out
  }

  // Remove ANSI escape sequences (colors, cursor moves) from terminal output.
  function stripAnsi(s) {
    return String(s)
      .replace(/\x1b\][^\x07\x1b]*(\x07|\x1b\\)/g, '')
      .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
      .replace(/\x1b[()][0-9A-Za-z]/g, '')
      .replace(/\x1b[=>78DEHM]/g, '')
  }

  // Per-plugin i18n helper: uses the app's current language when the plugin
  // provides it, otherwise falls back to the plugin's own defaultLang.
  function createI18n(messages, defaultLang = 'en') {
    const dict = messages || {}
    const pick = () => {
      if (dict[currentLang]) return dict[currentLang]
      const base = String(currentLang || '').split('-')[0]
      if (base && dict[base]) return dict[base]
      if (dict[defaultLang]) return dict[defaultLang]
      const keys = Object.keys(dict)
      return keys.length ? dict[keys[0]] : {}
    }
    return (key, vars) => {
      const active = pick()
      const fallback = dict[defaultLang] || {}
      let out = active[key] ?? fallback[key] ?? key
      if (vars && typeof out === 'string') {
        for (const [k, v] of Object.entries(vars)) out = out.replace('{' + k + '}', String(v))
      }
      return out
    }
  }

  const fx = {
    plugin: window.__FX_PLUGIN__,
    terminal: {
      list: () => call('terminal.list'),
      active: () => call('terminal.active'),
      write: (id, text) => call('terminal.write', id, text),
      // Rendered screen rows: {start, rows, wrapped, cursor}. opts: {from, maxLines}
      read: (id, opts) => call('terminal.read', id, opts || {}),
      // The last maxLines of rendered text, soft-wrapped rows joined.
      async readText(id, maxLines = 200) {
        const r = await call('terminal.read', id, {maxLines})
        return joinRows(r.rows, r.wrapped).replace(/\s+$/, '')
      },
      joinRows: (rows, wrapped) => joinRows(rows, wrapped),
      onOutput: fn => on('terminal.output', fn),   // {id, data}
      onInput: fn => on('terminal.input', fn),     // {id, data}
      onActive: fn => on('terminal.active', fn),   // session or null
      onSessions: fn => on('terminal.sessions', fn),
    },
    llm: {
      // chat(messages, {onDelta, json, temperature, maxTokens, think, signal}) -> Promise<string>
      chat(messages, opts = {}) {
        const key = 'c' + (++seq)
        let rejectFn = null
        const p = new Promise((resolve, reject) => {
          rejectFn = reject
          chats.set(key, {resolve, reject, onDelta: opts.onDelta, text: ''})
        })
        if (opts.signal) {
          const onAbort = () => {
            call('llm.cancel', key).catch(() => {})
            if (chats.delete(key) && rejectFn) rejectFn(new Error('canceled'))
          }
          if (opts.signal.aborted) {
            onAbort()
            return p
          }
          opts.signal.addEventListener('abort', onAbort, {once: true})
        }
        call('llm.chat', key, {
          messages, json: !!opts.json, temperature: opts.temperature, maxTokens: opts.maxTokens, think: opts.think || '',
        }).catch(e => chatEvent('llm.done', {key, error: e.message}))
        return p
      },
      settings: () => call('llm.settings'),
      stripThinking,
      splitThinking,
      parseJSON,
    },
    storage: {
      get: async key => (await call('storage.all'))[key],
      all: () => call('storage.all'),
      set: (key, value) => call('storage.set', key, value),
    },
    clipboard: { write: text => call('clipboard.write', text) },
    files: { save: (name, content) => call('files.save', name, content) },
    ui: {
      notify: text => call('ui.notify', text),
      openLLMSettings: () => call('ui.openLLMSettings'),
      focusTerminal: () => call('ui.focusTerminal'),
      // Whether this plugin's panel is on screen (dock open and its tab shown).
      isVisible: () => visible,
      onVisibility: fn => on('ui.visibility', d => fn(!!(d && d.visible))),
      lang: () => currentLang,
      onLang: fn => on('ui.lang', d => { if (d && typeof d.lang === 'string') fn(d.lang) }),
    },
    i18n: { create: createI18n },
    text: { stripAnsi },
    on,
  }
  Object.freeze(fx.terminal); Object.freeze(fx.llm); Object.freeze(fx.ui); Object.freeze(fx.i18n)
  window.fx = fx
  window.addEventListener('error', e => console.error('[plugin]', e.message))
})()
`

// Base styles so plugins look like the app without extra work.
export const BASE_CSS = `
:root {
  --bg: #181a1f; --panel: #1f2228; --border: #2e323a; --hover: #2a2e36;
  --fg: #d7dae0; --muted: #8a909c; --accent: #5fb3f9; --danger: #ff8a8a; --ok: #4ec98a;
  --bubble-bg: #24456a; --bubble-fg: #d7dae0; --chip-border: #2f5f8f;
  --error-bg: #4a2222; --error-fg: #ffb4b4;
  --btn-primary: #2f6fb0; --btn-primary-hover: #3a7fc4; --btn-danger: #8a2c2c;
  color-scheme: dark;
}
:root[data-theme="light"] {
  --bg: #f6f8fa; --panel: #ffffff; --border: #d0d7de; --hover: #eaeef2;
  --fg: #1f2328; --muted: #59636e; --accent: #0969da; --danger: #cf222e; --ok: #1a7f37;
  --bubble-bg: #dbeafe; --bubble-fg: #1f2328; --chip-border: #0969da;
  --error-bg: #ffebe9; --error-fg: #a40e26;
  --btn-primary: #0969da; --btn-primary-hover: #0550ae; --btn-danger: #cf222e;
  color-scheme: light;
}
* { box-sizing: border-box; }
[hidden] { display: none !important; }
html { font-size: var(--plugin-font-size, 14px); }
html, body { margin: 0; height: 100%; }
body {
  background: var(--panel); color: var(--fg);
  font: 0.929rem/1.45 system-ui, -apple-system, "Segoe UI", "Noto Sans TC", sans-serif;
}
button {
  background: var(--hover); color: var(--fg); border: 1px solid var(--border);
  border-radius: 5px; padding: 4px 10px; font: inherit; cursor: pointer;
}
button:hover:not(:disabled) { border-color: var(--accent); color: var(--accent); }
button:disabled { opacity: .45; cursor: default; }
button.primary { background: var(--btn-primary); border-color: var(--btn-primary); color: #fff; }
button.primary:hover:not(:disabled) { background: var(--btn-primary-hover); color: #fff; }
button.danger { background: var(--btn-danger); border-color: var(--btn-danger); color: #fff; }
input, select, textarea {
  background: var(--bg); color: var(--fg); border: 1px solid var(--border);
  border-radius: 5px; padding: 5px 8px; font: inherit;
}
input:focus, select:focus, textarea:focus { outline: none; border-color: var(--accent); }
pre, code, textarea.code { font-family: "Cascadia Mono", "JetBrains Mono", Consolas, monospace; font-size: 0.857rem; }
::-webkit-scrollbar { width: 10px; height: 10px; }
::-webkit-scrollbar-thumb { background: var(--border); border-radius: 5px; }
.muted { color: var(--muted); }
details.thinking {
  border: 1px solid var(--border); border-radius: 6px; background: var(--bg);
  font-size: 0.857rem; color: var(--muted);
}
details.thinking > summary {
  cursor: pointer; padding: 5px 10px; user-select: none; list-style: none;
  display: flex; align-items: center; gap: 6px;
}
details.thinking > summary::-webkit-details-marker { display: none; }
details.thinking > summary::before { content: "▸"; font-size: 0.79rem; transition: transform .12s; }
details.thinking[open] > summary::before { transform: rotate(90deg); }
details.thinking > summary:hover { color: var(--fg); }
details.thinking .thinking-body {
  border-top: 1px solid var(--border); padding: 8px 10px;
  white-space: pre-wrap; word-break: break-word; line-height: 1.5;
  max-height: 260px; overflow-y: auto;
}
`
