// Recorder: captures one terminal's keystrokes and screen output while
// recording, then asks the local LLM to turn that into a script.
//
// Two views of the session go to the model:
//   - COMMANDS TYPED: lines rebuilt from keystrokes (exact, but blind to
//     history recall and tab completion, which are flagged);
//   - SCREEN: the terminal's rendered text from where recording started
//     (fx.terminal.read; shows the real commands and their results), trimmed
//     per command so long outputs don't drown the prompt. If the terminal is
//     gone, the raw output stream captured meanwhile is used instead.
// Text typed at a password prompt is never recorded.
'use strict'

const t = fx.i18n.create({
  en: {
    noTerms: 'No terminals open',
    record: '● Record',
    stopRec: '■ Stop',
    idle: 'Pick a terminal and press Record. Everything you type and see there is captured until you stop.',
    optsTitle: 'Script options',
    langLabel: 'Language',
    vars: 'Turn hosts, paths and repeated values into variables',
    strict: 'Stop on errors and check results',
    inspect: 'Keep look-only commands (ls, cat, pwd…)',
    goalPh: 'Optional: what should the script do? e.g. "deploy to any host given as an argument"',
    gen: '✨ Generate script',
    stop: 'Stop',
    clear: 'Clear',
    copy: 'Copy',
    save: 'Save…',
    thought: 'Thought',
    thinking: 'Thinking…',
    writing: 'writing…',
    noModel: 'No LLM model selected yet.',
    llmSettings: 'LLM settings…',
    copied: 'Script copied',
    saved: 'Saved {p}',
  },
  'zh-TW': {
    noTerms: '尚未開啟終端機',
    record: '● 開始錄製',
    stopRec: '■ 停止錄製',
    idle: '選擇一個終端機並按下「開始錄製」，在你停止前的所有輸入與輸出都會被記錄下來。',
    optsTitle: '腳本選項',
    langLabel: '腳本語言',
    vars: '將主機、路徑與重複值抽出成變數',
    strict: '遇到錯誤立即停止並檢查結果',
    inspect: '保留僅查詢用的指令（ls、cat、pwd…）',
    goalPh: '選填：希望腳本達成什麼目標？例如「將程式部署到參數指定的主機」',
    gen: '✨ 產生腳本',
    stop: '停止',
    clear: '清除',
    copy: '複製',
    save: '另存新檔…',
    thought: '思考過程',
    thinking: '思考中…',
    writing: '撰寫中…',
    noModel: '尚未選擇 LLM 模型。',
    llmSettings: 'LLM 設定…',
    copied: '已複製腳本',
    saved: '已儲存至 {p}',
  },
}, 'en')

const LANGS = {
  auto: {label: 'Auto (pick for me)', ext: 'sh'},
  bash: {label: 'Bash', ext: 'sh'},
  sh: {label: 'POSIX sh / BusyBox', ext: 'sh'},
  powershell: {label: 'PowerShell', ext: 'ps1'},
  python: {label: 'Python', ext: 'py'},
  expect: {label: 'Expect (interactive consoles)', ext: 'exp'},
}
const FENCE_EXT = {bash: 'sh', sh: 'sh', shell: 'sh', zsh: 'sh', powershell: 'ps1', ps1: 'ps1', pwsh: 'ps1',
  python: 'py', py: 'py', expect: 'exp', tcl: 'exp', bat: 'bat', cmd: 'bat', batch: 'bat'}
const SECRET_PROMPT = /(password|passphrase|passcode|pin|token|密碼)[^\n]*[:：]\s*$/i
const MAX_SCREEN = 400000

document.body.innerHTML = `
<div class="app">
  <div class="bar">
    <select id="target" title="Terminal to record"></select>
    <button id="rec" class="primary">● Record</button>
  </div>
  <div id="status" class="status muted">Pick a terminal and press Record. Everything you type and see there is captured until you stop.</div>
  <div id="cmds" class="cmds" hidden></div>

  <details id="opts" class="opts">
    <summary id="opts-sum">Script options</summary>
    <label><span id="lbl-lang">Language</span> <select id="lang"></select></label>
    <label class="chk"><input type="checkbox" id="vars" checked> <span id="lbl-vars">Turn hosts, paths and repeated values into variables</span></label>
    <label class="chk"><input type="checkbox" id="strict" checked> <span id="lbl-strict">Stop on errors and check results</span></label>
    <label class="chk"><input type="checkbox" id="inspect"> <span id="lbl-inspect">Keep look-only commands (ls, cat, pwd…)</span></label>
    <textarea id="goal" rows="2" placeholder="Optional: what should the script do? e.g. &quot;deploy to any host given as an argument&quot;"></textarea>
  </details>

  <div class="bar">
    <button id="gen" class="primary" disabled>✨ Generate script</button>
    <button id="stop" hidden>Stop</button>
    <span class="grow"></span>
    <button id="clear" title="Forget the recording" disabled>Clear</button>
  </div>
  <div id="error" class="error" hidden></div>
  <details id="thinking" class="thinking" hidden>
    <summary id="thinking-sum">Thought</summary>
    <div id="thinking-body" class="thinking-body"></div>
  </details>
  <div id="result" class="result" hidden>
    <div class="result-head">
      <span id="result-lang" class="muted"></span>
      <span class="grow"></span>
      <button id="copy">Copy</button>
      <button id="save">Save…</button>
    </div>
    <pre id="script" class="code"></pre>
    <div id="notes" class="notes"></div>
  </div>
</div>`

const $ = id => document.getElementById(id)
const el = {
  target: $('target'), rec: $('rec'), status: $('status'), cmds: $('cmds'), lang: $('lang'),
  vars: $('vars'), strict: $('strict'), inspect: $('inspect'), goal: $('goal'),
  gen: $('gen'), stop: $('stop'), clear: $('clear'), error: $('error'),
  thinking: $('thinking'), thinkingSum: $('thinking-sum'), thinkingBody: $('thinking-body'),
  result: $('result'), resultLang: $('result-lang'), script: $('script'), notes: $('notes'),
  copy: $('copy'), save: $('save'),
}
for (const [k, v] of Object.entries(LANGS)) el.lang.add(new Option(v.label, k))

let sessions = []
let activeId = null
let follow = true          // target follows the active terminal until the user picks one
let rec = null             // current or last recording
let recording = false
let lastScript = {code: '', lang: '', notes: '', thinking: '', thinkingOpen: false}
let abort = null

// ---------------- terminals ----------------

function renderTargets() {
  const cur = el.target.value
  el.target.innerHTML = ''
  if (!sessions.length) el.target.add(new Option(t('noTerms'), ''))
  for (const s of sessions) el.target.add(new Option(`${s.title} (${s.kind})`, s.id))
  const want = recording ? rec.sessionId : (follow ? activeId : cur)
  if (want && sessions.some(s => s.id === want)) el.target.value = want
  el.target.disabled = recording || !sessions.length
  el.rec.disabled = !recording && !el.target.value
}

fx.terminal.onSessions(list => {
  sessions = list || []
  if (recording && !sessions.some(s => s.id === rec.sessionId)) stopRecording('The terminal was closed.')
  renderTargets()
})
fx.terminal.onActive(s => { activeId = s ? s.id : null; renderTargets() })
el.target.addEventListener('change', () => { follow = false; renderTargets() })

// ---------------- capture ----------------

function newRecording(s) {
  return {sessionId: s.id, kind: s.kind, title: s.title, started: Date.now(), ended: 0,
    screen: '', enters: [], typed: [], line: '', uncertain: false, pendingCR: false,
    startRow: null, enterRows: []}
}

// Append terminal output to the screen text the way a terminal would show it
// (good enough for logs): ANSI codes dropped, \r overwrites the line, \b erases.
function appendScreen(r, data) {
  const s = fx.text.stripAnsi(data)
  let out = r.screen
  for (let i = 0; i < s.length; i++) {
    const ch = s[i]
    if (ch === '\r') { r.pendingCR = true; continue }
    if (ch === '\n') { out += '\n'; r.pendingCR = false; continue }
    if (r.pendingCR) { out = out.slice(0, out.lastIndexOf('\n') + 1); r.pendingCR = false }
    if (ch === '\b') { if (out.length && !out.endsWith('\n')) out = out.slice(0, -1); continue }
    if (ch < ' ' && ch !== '\t') continue
    out += ch
  }
  if (out.length > MAX_SCREEN) {
    const cut = out.length - MAX_SCREEN
    out = out.slice(cut)
    r.enters = r.enters.map(x => x - cut).filter(x => x >= 0)
  }
  r.screen = out
}

function currentLine(r) {
  return r.screen.slice(r.screen.lastIndexOf('\n') + 1)
}

function commit(r, suffix = '', row) {
  const secret = SECRET_PROMPT.test(currentLine(r))
  r.typed.push({text: secret ? '' : r.line + suffix, secret, uncertain: r.uncertain, include: true})
  r.enters.push(r.screen.length)
  r.enterRows.push(typeof row === 'number' ? row : null)
  r.line = ''
  r.uncertain = false
}

function onKeys(r, data, row) {
  for (let i = 0; i < data.length; i++) {
    const ch = data[i]
    if (ch === '\x1b') {
      const start = i
      if (data[i + 1] === '[' || data[i + 1] === 'O') {
        i += 2
        while (i < data.length && !(data[i] >= '@' && data[i] <= '~')) i++
      }
      const seq = data.slice(start, i + 1)
      // Focus reports (ESC[I / ESC[O) and bracketed-paste markers are not edits.
      if (seq === '\x1b[I' || seq === '\x1b[O' || seq === '\x1b[200~' || seq === '\x1b[201~') continue
      // Arrow keys, history, Home/End...: the typed text no longer tells the whole story.
      r.uncertain = true
      continue
    }
    if (ch === '\r' || ch === '\n') { commit(r, '', row); if (ch === '\r' && data[i + 1] === '\n') i++; continue }
    if (ch === '\x7f' || ch === '\b') { r.line = r.line.slice(0, -1); continue }
    if (ch === '\x03') { commit(r, ' ^C', row); continue }
    if (ch === '\x15') { r.line = ''; continue }
    if (ch === '\t') { r.uncertain = true; continue }
    if (ch < ' ') continue
    r.line += ch
  }
}

fx.terminal.onOutput(({id, data}) => {
  if (recording && id === rec.sessionId) { appendScreen(rec, data); updateStatus() }
})
fx.terminal.onInput(({id, data, cursor}) => {
  if (recording && id === rec.sessionId) {
    const before = rec.typed.length
    onKeys(rec, data, cursor)
    if (rec.typed.length !== before) { renderCommands(); persist() }
  }
})

// ---------------- recording UI ----------------

function updateStatus() {
  if (!rec) return
  const n = rec.typed.length
  const secs = Math.round(((rec.ended || Date.now()) - rec.started) / 1000)
  const t = secs >= 60 ? `${Math.floor(secs / 60)}m ${secs % 60}s` : `${secs}s`
  el.status.textContent = recording
    ? `● Recording ${rec.title} — ${n} command(s), ${t}. Press Stop when done.`
    : `Recorded ${rec.title}: ${n} command(s), ${t}. Untick commands to leave out, then generate.`
  el.status.classList.toggle('live', recording)
}
setInterval(() => { if (recording) updateStatus() }, 1000)

function renderCommands() {
  el.cmds.hidden = !rec || !rec.typed.length
  if (!rec) return
  el.cmds.innerHTML = ''
  rec.typed.forEach((c, i) => {
    const row = document.createElement('label')
    row.className = 'cmd' + (c.include ? '' : ' off')
    const box = document.createElement('input')
    box.type = 'checkbox'
    box.checked = c.include
    box.addEventListener('change', () => { c.include = box.checked; row.classList.toggle('off', !c.include); persist() })
    const text = document.createElement('span')
    text.textContent = c.secret ? '•••••• (typed at a password prompt, not recorded)' : (c.text || '(Enter)')
    if (c.uncertain) text.title = c.fromScreen
      ? 'Edited with history/arrow/Esc/Tab keys: text taken from the screen'
      : 'Edited with history/arrow/Esc/Tab keys: the screen shows the real command'
    row.append(box, text)
    if (c.uncertain) {
      const u = document.createElement('span')
      u.className = 'flag'
      u.textContent = '↹'
      u.title = text.title
      row.append(u)
    }
    el.cmds.append(row)
  })
  el.cmds.scrollTop = el.cmds.scrollHeight
}

async function startRecording() {
  const s = sessions.find(x => x.id === el.target.value)
  if (!s) return
  rec = newRecording(s)
  recording = true
  fx.terminal.read(s.id, {maxLines: 0}).then(r => { rec.startRow = r.cursor }).catch(() => {})
  el.rec.textContent = t('stopRec')
  el.rec.classList.replace('primary', 'danger')
  renderTargets(); renderCommands(); updateStatus(); refreshButtons()
  fx.ui.notify(`Recording ${s.title}`)
  fx.ui.focusTerminal()
}

// Replace the stream capture with the rendered screen rows, and turn the row
// of each Enter into an offset in that text.
async function useRenderedScreen(r) {
  if (r.startRow == null || r.enterRows.some(x => x == null)) return
  let got
  try { got = await fx.terminal.read(r.sessionId, {from: r.startRow, maxLines: 5000}) } catch { return }
  if (got.start !== r.startRow) return // scrolled out of the buffer: keep the stream capture
  let text = ''
  const rowEnd = []
  got.rows.forEach((row, i) => {
    text += (i && !got.wrapped[i] ? '\n' : '') + row
    rowEnd.push(text.length)
  })
  r.screen = text.replace(/\s+$/, '')
  r.enters = r.enterRows.map(row => Math.min(r.screen.length, rowEnd[Math.max(0, Math.min(row - got.start, rowEnd.length - 1))] ?? r.screen.length))
  const lines = r.enters.map(end => r.screen.slice(r.screen.lastIndexOf('\n', end - 1) + 1, end).replace(/\s+$/, ''))
  fixFromScreen(r, lines)
}

// Commands edited with history/arrows/Tab/Esc: the keystrokes don't tell what
// ran, but the rendered line at Enter does. Strip the prompt from it, using
// the prompts learned from the commands whose keystrokes matched the screen
// (falling back to "anything up to > $ # % and a space").
function fixFromScreen(r, lines) {
  const prompts = []
  r.typed.forEach((c, i) => {
    const line = lines[i]
    if (!c.uncertain && !c.secret && c.text && line && line.endsWith(c.text)) prompts.push(line.slice(0, -c.text.length))
  })
  prompts.sort((a, b) => b.length - a.length)
  r.typed.forEach((c, i) => {
    const line = lines[i]
    if (!c.uncertain || c.secret || !line) return
    const p = prompts.find(p => line.startsWith(p))
    const cmd = p != null ? line.slice(p.length) : (line.match(/^.*?[>$#%]\s+(.*)$/) || [])[1]
    if (cmd && cmd.trim()) { c.text = cmd.trim(); c.fromScreen = true }
  })
}

async function stopRecording(reason) {
  if (!recording) return
  if (rec.line) commit(rec)
  recording = false
  rec.ended = Date.now()
  await useRenderedScreen(rec)
  el.rec.textContent = t('record')
  el.rec.classList.replace('danger', 'primary')
  renderTargets(); renderCommands(); updateStatus(); refreshButtons()
  if (reason) showError(reason)
  persist()
}

el.rec.addEventListener('click', () => recording ? stopRecording() : startRecording())

el.clear.addEventListener('click', () => {
  rec = null
  lastScript = {code: '', lang: '', notes: '', thinking: '', thinkingOpen: false}
  el.thinking.open = false
  el.status.textContent = 'Pick a terminal and press Record.'
  renderCommands(); renderResult(); refreshButtons(); persist()
})

function refreshButtons() {
  const has = !!rec && rec.typed.some(c => c.include)
  el.gen.disabled = recording || !has || !!abort
  el.clear.disabled = recording || !rec
  el.stop.hidden = !abort
}

// ---------------- prompt ----------------

function trimLines(text, head, tail) {
  const lines = text.split('\n')
  if (lines.length <= head + tail + 1) return text
  return [...lines.slice(0, head), `  [… ${lines.length - head - tail} lines omitted …]`, ...lines.slice(-tail)].join('\n')
}

function screenTranscript(r) {
  const cuts = [0, ...r.enters, r.screen.length]
  for (const [head, tail, cap] of [[12, 8, 16000], [6, 4, 16000], [3, 2, Infinity]]) {
    const parts = []
    for (let i = 0; i + 1 < cuts.length; i++) {
      let seg = r.screen.slice(cuts[i], cuts[i + 1])
      if (i === 0) seg = seg.split('\n').slice(-1).join('\n') // just the first prompt line
      parts.push(trimLines(seg, head, tail))
    }
    const text = parts.join('')
    if (text.length <= cap) return text
    if (cap === Infinity) return text.slice(0, 5000) + '\n[… middle of the session omitted …]\n' + text.slice(-11000)
  }
}

function buildMessages() {
  const r = rec
  const lang = el.lang.value
  const kept = r.typed.map((c, i) => ({...c, n: i + 1})).filter(c => c.include)
  const dropped = r.typed.map((c, i) => ({...c, n: i + 1})).filter(c => !c.include)
  const cmdLines = kept.map(c => `${c.n}. ${c.secret ? '<secret typed at a password prompt: read it from an env var or prompt>' : c.text}` +
    (c.uncertain ? '   (used history/arrows/Tab: take the real command from the SCREEN)' : ''))

  const rules = [
    'Turn the recorded terminal session into ONE reusable script.',
    'Keep the commands that did real work, in order. Skip typos, commands that failed and were then retyped correctly, and commands interrupted with ^C.',
    el.inspect.checked ? 'Keep look-only commands (ls, cat, pwd, …) as well.' : 'Leave out look-only commands (ls, cat, pwd, clear, history, …) unless the script needs their result.',
    el.vars.checked ? 'Put host names, IPs, user names, paths and values used more than once into variables at the top (with the recorded values as defaults; accept command-line arguments where natural).' : 'Use the values exactly as recorded.',
    el.strict.checked ? 'Stop on errors (e.g. `set -euo pipefail` in bash, `$ErrorActionPreference = "Stop"` in PowerShell) and check important results.' : 'Do not add extra error handling.',
    'Never hard-code secrets: read them from an environment variable or prompt for them.',
    'Replace interactive steps (editors like vi/nano, pagers, menus) with non-interactive equivalents (sed, heredoc, tee) or a clear TODO comment.',
    'Add short comments explaining each step.',
    lang === 'auto'
      ? 'Choose the language from the session: bash for Linux SSH, POSIX sh for BusyBox/embedded devices and adb shells, PowerShell for a Windows PowerShell prompt, Expect when the session is an interactive console (e.g. a serial bootloader) that needs prompts answered.'
      : `Write it in ${LANGS[lang].label}.`,
    'Reply with the script in a single fenced code block tagged with its language, then at most 5 short bullet points: assumptions and anything the user must check. No other text.',
  ]

  const goal = el.goal.value.trim()
  const user = [
    `SESSION: ${r.kind} terminal "${r.title}", recorded ${new Date(r.started).toLocaleString()}.`,
    ...(goal ? [`GOAL (from the user): ${goal}`] : []),
    '',
    'COMMANDS TYPED (rebuilt from keystrokes):',
    ...cmdLines,
    '',
    ...(dropped.length ? [`The user chose to leave out commands ${dropped.map(c => c.n).join(', ')}.`, ''] : []),
    'SCREEN (what the terminal showed; long outputs trimmed):',
    '```',
    screenTranscript(r),
    '```',
  ].join('\n')

  return [{role: 'system', content: rules.join('\n- ').replace(/^/, '- ')}, {role: 'user', content: user}]
}

// ---------------- generate ----------------

function parseReply(text, streaming) {
  const {thinking, body, thinkingOpen} = fx.llm.splitThinking(text, {streaming})
  const m = body.match(/```([\w+-]*)[^\n]*\n([\s\S]*?)(```|$)/)
  if (!m) return {code: body.trim(), lang: '', notes: '', thinking, thinkingOpen}
  const notes = (body.slice(0, m.index) + body.slice(m.index + m[0].length)).trim()
  return {code: m[2].replace(/\s+$/, '') + '\n', lang: m[1].toLowerCase(), notes, thinking, thinkingOpen}
}

function renderResult(streaming) {
  const hasThinking = !!(lastScript.thinking || (lastScript.thinkingOpen && streaming))
  el.thinking.hidden = !hasThinking
  if (hasThinking) {
    el.thinkingSum.textContent = lastScript.thinkingOpen && streaming ? t('thinking') : t('thought')
    el.thinkingBody.textContent = lastScript.thinking || '…'
  }
  const has = !!lastScript.code
  el.result.hidden = !has
  if (!has) return
  el.script.textContent = lastScript.code
  el.resultLang.textContent = streaming ? t('writing') : (lastScript.lang || 'script')
  el.notes.innerHTML = ''
  for (const line of lastScript.notes.split('\n').map(l => l.replace(/^\s*[-*•]\s*/, '').trim()).filter(Boolean)) {
    const li = document.createElement('div')
    li.textContent = '• ' + line
    el.notes.append(li)
  }
  el.copy.disabled = el.save.disabled = !!streaming
}

function showError(msg) {
  el.error.hidden = !msg
  el.error.innerHTML = ''
  if (!msg) return
  el.error.append(msg)
  if (/model|LLM|reach/i.test(msg)) {
    const b = document.createElement('button')
    b.textContent = t('llmSettings')
    b.addEventListener('click', () => fx.ui.openLLMSettings())
    el.error.append(' ', b)
  }
}

async function generate() {
  showError('')
  const settings = await fx.llm.settings().catch(() => ({}))
  if (!settings.model) return showError(t('noModel'))
  abort = new AbortController()
  refreshButtons()
  lastScript = {code: '', lang: '', notes: '', thinking: '', thinkingOpen: false}
  el.thinking.open = false
  try {
    const text = await fx.llm.chat(buildMessages(), {
      temperature: 0.2,
      signal: abort.signal,
      onDelta: (_, full) => { lastScript = parseReply(full, true); renderResult(true) },
    })
    lastScript = parseReply(text)
    renderResult(false)
    persist()
  } catch (e) {
    showError(e.message === 'canceled' ? 'Stopped.' : e.message)
    renderResult(false)
  } finally {
    abort = null
    refreshButtons()
  }
}

el.gen.addEventListener('click', generate)
el.stop.addEventListener('click', () => abort && abort.abort())

el.copy.addEventListener('click', async () => {
  await fx.clipboard.write(lastScript.code)
  fx.ui.notify(t('copied'))
})

el.save.addEventListener('click', async () => {
  const ext = FENCE_EXT[lastScript.lang] || LANGS[el.lang.value].ext
  const d = new Date()
  const pad = n => String(n).padStart(2, '0')
  const name = `recording-${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}.${ext}`
  try {
    const p = await fx.files.save(name, lastScript.code)
    if (p) fx.ui.notify(t('saved', {p}))
  } catch (e) {
    showError(e.message)
  }
})

// ---------------- persistence ----------------

let saveTimer = null
function persist() {
  clearTimeout(saveTimer)
  saveTimer = setTimeout(() => {
    const r = rec && {...rec, screen: rec.screen.slice(-100000), enters: rec.enters}
    fx.storage.set('state', {
      rec: r, script: lastScript,
      opts: {lang: el.lang.value, vars: el.vars.checked, strict: el.strict.checked, inspect: el.inspect.checked, goal: el.goal.value},
    }).catch(() => {})
  }, 500)
}
for (const x of [el.lang, el.vars, el.strict, el.inspect, el.goal]) x.addEventListener('change', persist)

fx.storage.get('state').then(st => {
  if (!st) return
  if (st.opts) {
    el.lang.value = st.opts.lang in LANGS ? st.opts.lang : 'auto'
    el.vars.checked = !!st.opts.vars
    el.strict.checked = !!st.opts.strict
    el.inspect.checked = !!st.opts.inspect
    el.goal.value = st.opts.goal || ''
  }
  if (st.rec && !recording) {
    rec = st.rec
    // Screen was trimmed when saved: keep only Enter marks that still fit.
    rec.enters = rec.enters.filter(x => x <= rec.screen.length)
    updateStatus()
    renderCommands()
  }
  if (st.script && st.script.code) { lastScript = st.script; renderResult(false) }
  refreshButtons()
}).catch(() => {})

function applyLocale() {
  el.rec.textContent = recording ? t('stopRec') : t('record')
  $('opts-sum').textContent = t('optsTitle')
  $('lbl-lang').textContent = t('langLabel')
  $('lbl-vars').textContent = t('vars')
  $('lbl-strict').textContent = t('strict')
  $('lbl-inspect').textContent = t('inspect')
  el.goal.placeholder = t('goalPh')
  el.gen.textContent = t('gen')
  el.stop.textContent = t('stop')
  el.clear.textContent = t('clear')
  el.copy.textContent = t('copy')
  el.save.textContent = t('save')
  if (!rec) el.status.textContent = t('idle')
  renderTargets()
}
fx.ui.onLang(applyLocale)
applyLocale()
