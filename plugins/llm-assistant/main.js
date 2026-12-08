// Assistant: a chat with the local LLM about what a terminal shows.
//
// - Every question is sent with the last N lines of the chosen terminal
//   (fx.terminal.readText), so "why did this fail?" just works. Earlier
//   questions in the chat are sent without their snapshot to save tokens.
// - Suggested questions: while the panel is visible and the terminal has
//   changed, the model proposes a few questions (JSON reply); a click asks one.
// - Answers are rendered as light markdown. Code blocks get Copy and, for
//   one-line commands, Insert (types it into the terminal WITHOUT Enter, so
//   the user always decides whether to run it).
// - The model ends each answer with "Follow-ups: a | b | c", shown as chips.
'use strict'

const CONTEXT = [
  {lines: 0, label: 'No terminal text'},
  {lines: 60, label: 'Last 60 lines'},
  {lines: 200, label: 'Last 200 lines'},
  {lines: 600, label: 'Last 600 lines'},
]
const LANGS = {
  auto: 'Auto',
  en: 'English',
  'zh-TW': '繁體中文',
  'zh-CN': '简体中文',
  ja: '日本語',
  ko: '한국어',
}
const LANG_NAMES = {en: 'English', 'zh-TW': 'Traditional Chinese (Taiwan)', 'zh-CN': 'Simplified Chinese',
  ja: 'Japanese', ko: 'Korean'}
const QUICK = [
  'Explain the last error and how to fix it',
  'Summarize this output / log',
  'Explain the last command I ran',
  'What should I run next?',
]
const SUGGEST_LINES = 80
const SUGGEST_IDLE_MS = 2500     // wait for output to settle
const SUGGEST_MIN_GAP_MS = 20000 // at most one suggestion request per 20 s
const MAX_SAVED = 40             // chat messages kept in storage
const FOLLOW_RE = /^[ \t>*_-]*(?:follow[- ]?ups?|後續問題|后续问题|追問|追问|関連質問)\s*[:：]\s*(.*)$/im

document.body.innerHTML = `
<div class="app">
  <div class="bar">
    <select id="target" title="Terminal the questions are about"></select>
    <select id="ctx" title="How much of the terminal to send with each question"></select>
  </div>
  <div class="suggest">
    <div class="suggest-head">
      <span class="muted">Suggested</span>
      <span id="suggest-state" class="muted small"></span>
      <span class="grow"></span>
      <label class="chk small" title="Ask the model for questions when the terminal changes"><input type="checkbox" id="auto" checked> auto</label>
      <button id="refresh" class="icon" title="Suggest questions about the terminal now">↻</button>
    </div>
    <div id="chips" class="chips"></div>
  </div>
  <div id="log" class="log"></div>
  <div class="composer">
    <textarea id="q" rows="2" placeholder="Ask about the terminal, a log, or how to use a command…  (Enter to send, Shift+Enter for a new line)"></textarea>
    <div class="bar">
      <select id="lang" title="Answer language"></select>
      <button id="clear" title="Start a new chat">New chat</button>
      <span class="grow"></span>
      <button id="send" class="primary">Send</button>
    </div>
  </div>
</div>`

const $ = id => document.getElementById(id)
const el = {
  target: $('target'), ctx: $('ctx'), chips: $('chips'), suggestState: $('suggest-state'),
  auto: $('auto'), refresh: $('refresh'), log: $('log'), q: $('q'), lang: $('lang'),
  clear: $('clear'), send: $('send'),
}
CONTEXT.forEach((c, i) => el.ctx.add(new Option(c.label, String(i))))
el.ctx.value = '2'
for (const [k, v] of Object.entries(LANGS)) el.lang.add(new Option(v, k))

let sessions = []
let activeId = null
let follow = true      // target follows the active terminal until the user picks one
let chat = []          // [{role:'user'|'assistant', text, sent?, error?}]
let busy = null        // AbortController of the running answer
let suggestions = []

// ---------------- terminals ----------------

function target() { return sessions.find(s => s.id === el.target.value) || null }

function renderTargets() {
  const cur = el.target.value
  el.target.innerHTML = ''
  if (!sessions.length) el.target.add(new Option('No terminals open', ''))
  for (const s of sessions) el.target.add(new Option(`${s.title} (${s.kind})`, s.id))
  const want = follow ? activeId : cur
  if (want && sessions.some(s => s.id === want)) el.target.value = want
  el.target.disabled = !sessions.length
}

fx.terminal.onSessions(list => { sessions = list || []; renderTargets() })
fx.terminal.onActive(s => {
  activeId = s ? s.id : null
  if (follow) { renderTargets(); scheduleSuggest() }
})
el.target.addEventListener('change', () => { follow = false; lastSuggested = ''; scheduleSuggest(true) })
el.ctx.addEventListener('change', persistSettings)
el.lang.addEventListener('change', persistSettings)

async function screenText(lines) {
  const s = target()
  if (!s || !lines) return ''
  try {
    const text = await fx.terminal.readText(s.id, lines)
    return text.replace(/\n{3,}/g, '\n\n').replace(/\s+$/, '')
  } catch { return '' }
}

// ---------------- prompts ----------------

function language() {
  const v = el.lang.value
  if (v !== 'auto') return LANG_NAMES[v]
  const nav = (navigator.language || 'en').toLowerCase()
  if (nav.startsWith('zh')) return /tw|hk|mo|hant/.test(nav) ? LANG_NAMES['zh-TW'] : LANG_NAMES['zh-CN']
  if (nav.startsWith('ja')) return LANG_NAMES.ja
  if (nav.startsWith('ko')) return LANG_NAMES.ko
  return null // let the model follow the question's language
}

function kindHint(s) {
  if (!s) return ''
  return {
    local: 'a local shell on the user\'s computer (read the prompt to tell PowerShell, cmd, bash or zsh apart)',
    ssh: 'an SSH session to a remote host (usually Linux; read the prompt)',
    serial: 'a serial console (embedded device: bootloader, BusyBox or a vendor CLI)',
    adb: 'an Android device shell over ADB (toybox/BusyBox, limited tools, maybe no root)',
  }[s.kind] || s.kind
}

function systemPrompt() {
  const s = target()
  const lang = language()
  return [
    'You are a terminal assistant inside FreeXtern, a terminal app. The user works in ' +
      (s ? `"${s.title}", ${kindHint(s)}.` : 'a terminal.'),
    'You help them read logs and errors, and teach them how to use commands.',
    'Rules:',
    '- Base your answer on the TERMINAL text when it is given; quote the exact lines you mean. Do not invent output.',
    '- Be concise and practical. Prefer a short explanation and the exact command(s) to run.',
    '- Put every command in its own fenced code block with the right language (```bash, ```powershell, ...), one command per line, no prompt characters ($, #, PS>).',
    '- Commands must fit the shell and OS that the terminal shows.',
    '- Warn clearly before anything destructive (rm -rf, format, reboot, overwriting files) and offer a safer check first.',
    '- When the user asks how to use a command, show the 2-4 most useful forms with a one-line explanation each.',
    '- If something is unclear from the terminal, say what to run to find out.',
    lang ? `- Answer in ${lang}.` : '- Answer in the language of the question.',
    '- End with one last line exactly in this form, with 3 short questions the user could ask next:',
    '  Follow-ups: <question> | <question> | <question>',
  ].join('\n')
}

function userContent(question, screen) {
  const s = target()
  if (!screen) return `Question: ${question}`
  return `TERMINAL (${s ? s.title : 'terminal'}, last lines, oldest first):\n\`\`\`\n${screen}\n\`\`\`\n\nQuestion: ${question}`
}

// ---------------- asking ----------------

async function ask(question) {
  question = String(question || '').trim()
  if (!question || busy) return
  const settings = await fx.llm.settings().catch(() => ({}))
  const screen = await screenText(CONTEXT[+el.ctx.value].lines)
  const user = {role: 'user', text: question, lines: screen ? screen.split('\n').length : 0}
  const bot = {role: 'assistant', text: ''}
  chat.push(user, bot)
  el.q.value = ''
  renderLog()
  if (!settings.model) {
    bot.error = 'No LLM model is set up yet.'
    renderLog(); persistChat()
    return
  }

  // History: earlier turns without their terminal snapshots, then this one.
  const history = chat.slice(0, -2).filter(m => !m.error && m.text).slice(-12)
    .map(m => ({role: m.role, content: m.role === 'user' ? `Question: ${m.text}` : cleanAnswer(m.text).body}))
  const messages = [{role: 'system', content: systemPrompt()}, ...history,
    {role: 'user', content: userContent(question, screen)}]

  busy = new AbortController()
  refreshButtons()
  let frame = 0
  try {
    await fx.llm.chat(messages, {
      temperature: 0.3,
      signal: busy.signal,
      onDelta: (_, full) => {
        bot.text = full
        if (!frame) frame = requestAnimationFrame(() => { frame = 0; renderLast() })
      },
    }).then(full => { bot.text = full })
  } catch (e) {
    bot.error = e.message === 'canceled' ? 'Stopped.' : e.message
  } finally {
    cancelAnimationFrame(frame)
    busy = null
    refreshButtons()
    renderLog()
    persistChat()
  }
}

el.send.addEventListener('click', () => busy ? busy.abort() : ask(el.q.value))
el.q.addEventListener('keydown', e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (!busy) ask(el.q.value) }
})
el.clear.addEventListener('click', () => {
  if (busy) busy.abort()
  chat = []
  renderLog(); persistChat()
  el.q.focus()
})

function refreshButtons() {
  el.send.textContent = busy ? '■ Stop' : 'Send'
  el.send.classList.toggle('danger', !!busy)
  el.send.classList.toggle('primary', !busy)
  for (const b of document.querySelectorAll('.chip')) b.disabled = !!busy
}

// Split an answer into its thinking block, the text to show and follow-ups.
function cleanAnswer(text) {
  const {thinking, body: rawBody, thinkingOpen} = fx.llm.splitThinking(text)
  let body = rawBody
  let ups = []
  const m = body.match(FOLLOW_RE)
  if (m) {
    ups = m[1].split(/\s*[|｜]\s*/).map(x => x.replace(/^[-*\d.\s"“]+|["”]$/g, '').trim()).filter(Boolean).slice(0, 4)
    body = (body.slice(0, m.index) + body.slice(m.index + m[0].length)).trim()
  } else {
    // While streaming, hide a follow-up line that has only partly arrived.
    body = body.replace(/\n[ \t>*_-]*(?:f|fo|fol|foll|follo|follow|follow-?u|follow-?up)\s*$/i, '').trim()
  }
  return {thinking, thinkingOpen, body, follow: ups}
}

// ---------------- rendering ----------------

function renderLog() {
  el.log.innerHTML = ''
  if (!chat.length) {
    const empty = document.createElement('div')
    empty.className = 'empty muted'
    empty.innerHTML = 'Ask anything about the terminal on the left — errors, logs, or how to use a command.<br>' +
      'The last lines of the terminal are sent with your question (change that above).'
    el.log.append(empty)
  }
  chat.forEach((m, i) => el.log.append(renderMessage(m, i === chat.length - 1)))
  el.log.scrollTop = el.log.scrollHeight
}

function renderLast() {
  const last = el.log.lastElementChild
  const stick = el.log.scrollHeight - el.log.scrollTop - el.log.clientHeight < 40
  if (last) last.replaceWith(renderMessage(chat[chat.length - 1], true))
  if (stick) el.log.scrollTop = el.log.scrollHeight
}

function renderMessage(m, isLast) {
  const box = document.createElement('div')
  box.className = 'msg ' + m.role
  if (m.role === 'user') {
    const t = document.createElement('div')
    t.className = 'bubble'
    t.textContent = m.text
    box.append(t)
    if (m.lines) {
      const meta = document.createElement('div')
      meta.className = 'meta muted'
      meta.textContent = `+ ${m.lines} terminal line(s)`
      box.append(meta)
    }
    return box
  }
  const {thinking, thinkingOpen, body, follow} = cleanAnswer(m.text)
  if (thinking || (thinkingOpen && isLast && busy)) {
    const det = document.createElement('details')
    det.className = 'thinking'
    det.open = !!m.thinkOpen
    det.addEventListener('toggle', () => { m.thinkOpen = det.open })
    const sum = document.createElement('summary')
    sum.textContent = thinkingOpen && isLast && busy ? 'Thinking…' : 'Thought'
    const tb = document.createElement('div')
    tb.className = 'thinking-body'
    tb.textContent = thinking || '…'
    det.append(sum, tb)
    box.append(det)
  }
  const content = document.createElement('div')
  content.className = 'md'
  if (body) renderMarkdown(body, content)
  else if (!m.error && !thinking && !thinkingOpen) content.innerHTML = '<span class="typing muted">thinking…</span>'
  if (content.childNodes.length) box.append(content)
  if (m.error) {
    const err = document.createElement('div')
    err.className = 'error'
    err.textContent = m.error
    if (m.error !== 'Stopped.') {
      const b = document.createElement('button')
      b.textContent = 'LLM settings…'
      b.addEventListener('click', () => fx.ui.openLLMSettings())
      err.append(b)
    }
    box.append(err)
  }
  if (isLast && follow.length && !busy) {
    const chips = document.createElement('div')
    chips.className = 'chips follow'
    for (const f of follow) chips.append(chip(f, 'follow-up'))
    box.append(chips)
  }
  return box
}

function chip(text, kind) {
  const b = document.createElement('button')
  b.className = 'chip ' + (kind || '')
  b.textContent = text
  b.title = 'Ask this'
  b.disabled = !!busy
  b.addEventListener('click', () => ask(text))
  return b
}

// Minimal markdown: fenced code, headings, lists, quotes, paragraphs,
// `code` and **bold**. Everything is built as DOM nodes (no innerHTML), so
// model output can never inject markup.
function renderMarkdown(src, root) {
  const lines = src.replace(/\r/g, '').split('\n')
  let para = null, list = null
  const endBlocks = () => { para = null; list = null }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]
    const fence = line.match(/^\s*(```|~~~)\s*([\w+#.-]*)/)
    if (fence) {
      const code = []
      for (i++; i < lines.length && !lines[i].trim().startsWith(fence[1]); i++) code.push(lines[i])
      root.append(codeBlock(code.join('\n'), fence[2]))
      endBlocks()
      continue
    }
    if (!line.trim()) { endBlocks(); continue }
    const h = line.match(/^(#{1,6})\s+(.*)$/)
    if (h) { root.append(inline(document.createElement('h4'), h[2])); endBlocks(); continue }
    const li = line.match(/^\s*([-*+]|\d+[.)])\s+(.*)$/)
    if (li) {
      const ordered = /\d/.test(li[1])
      if (!list || list.ordered !== ordered) {
        list = document.createElement(ordered ? 'ol' : 'ul')
        list.ordered = ordered
        root.append(list)
      }
      list.append(inline(document.createElement('li'), li[2]))
      para = null
      continue
    }
    const q = line.match(/^\s*>\s?(.*)$/)
    if (q) { root.append(inline(document.createElement('blockquote'), q[1])); endBlocks(); continue }
    if (list && /^\s{2,}\S/.test(line)) { // continuation of a list item
      list.lastElementChild.append(document.createTextNode(' '))
      inline(list.lastElementChild, line.trim())
      continue
    }
    if (!para) { para = document.createElement('p'); root.append(para); list = null }
    else para.append(document.createElement('br'))
    inline(para, line)
  }
  return root
}

function inline(node, text) {
  const parts = String(text).split(/(`[^`]+`|\*\*[^*]+\*\*)/)
  for (const p of parts) {
    if (!p) continue
    if (p.startsWith('`') && p.endsWith('`') && p.length > 1) {
      const c = document.createElement('code')
      c.textContent = p.slice(1, -1)
      node.append(c)
    } else if (p.startsWith('**') && p.endsWith('**') && p.length > 4) {
      const b = document.createElement('strong')
      b.textContent = p.slice(2, -2)
      node.append(b)
    } else node.append(document.createTextNode(p))
  }
  return node
}

// A command as it should be typed: no prompt characters, no trailing spaces.
function commandText(code) {
  return code.split('\n')
    .map(l => l.replace(/^\s*(PS [^>]*>|PS>|\$|#|>)\s+/, '').replace(/\s+$/, ''))
    .filter(l => l.trim())
}

function codeBlock(code, lang) {
  const wrap = document.createElement('div')
  wrap.className = 'codeblock'
  const head = document.createElement('div')
  head.className = 'code-head'
  const l = document.createElement('span')
  l.className = 'muted'
  l.textContent = lang || 'code'
  head.append(l, Object.assign(document.createElement('span'), {className: 'grow'}))

  const copy = document.createElement('button')
  copy.textContent = 'Copy'
  copy.addEventListener('click', async () => {
    await fx.clipboard.write(code)
    copy.textContent = 'Copied'
    setTimeout(() => { copy.textContent = 'Copy' }, 1200)
  })
  head.append(copy)

  const cmds = commandText(code)
  const shellish = !lang || /^(bash|sh|shell|zsh|console|powershell|ps1|pwsh|cmd|bat|text)$/i.test(lang)
  if (shellish && cmds.length === 1) {
    const ins = document.createElement('button')
    ins.textContent = 'Insert'
    ins.title = 'Type it into the terminal (does not press Enter)'
    ins.addEventListener('click', async () => {
      const s = target()
      if (!s) return fx.ui.notify('No terminal to insert into')
      await fx.terminal.write(s.id, cmds[0])
      fx.ui.focusTerminal()
    })
    head.append(ins)
  }
  const pre = document.createElement('pre')
  pre.textContent = code
  wrap.append(head, pre)
  return wrap
}

// ---------------- suggested questions ----------------

let lastSuggested = ''   // terminal text the current suggestions are about
let lastSuggestAt = 0
let suggestTimer = 0
let suggesting = null

function renderChips() {
  el.chips.innerHTML = ''
  for (const q of suggestions) el.chips.append(chip(q, 'ai'))
  for (const q of QUICK) el.chips.append(chip(q, 'quick'))
}

function scheduleSuggest(now) {
  clearTimeout(suggestTimer)
  if (!now && (!el.auto.checked || !fx.ui.isVisible())) return
  const wait = now ? 0 : Math.max(SUGGEST_IDLE_MS, lastSuggestAt + SUGGEST_MIN_GAP_MS - Date.now())
  suggestTimer = setTimeout(() => suggest(!!now), wait)
}

async function suggest(force) {
  if (suggesting) { if (!force) return; suggesting.abort() }
  if (!force && (busy || !fx.ui.isVisible())) return
  const s = target()
  if (!s) { suggestions = []; renderChips(); return }
  const screen = await screenText(SUGGEST_LINES)
  if (!screen.trim() || (!force && screen === lastSuggested)) return
  const settings = await fx.llm.settings().catch(() => ({}))
  if (!settings.model) { el.suggestState.textContent = '(no model set)'; return }

  lastSuggested = screen
  lastSuggestAt = Date.now()
  const ctl = suggesting = new AbortController()
  el.suggestState.textContent = 'thinking…'
  el.refresh.disabled = true
  const lang = language()
  try {
    const reply = await fx.llm.chat([
      {role: 'system', content: [
        'You suggest questions a user might want to ask an assistant about their terminal.',
        `The terminal is ${kindHint(s)}.`,
        'Look at the TERMINAL text: errors, warnings, logs, unfamiliar commands, failed steps.',
        'Return JSON only: {"questions": ["...", "...", "..."]} with 3 or 4 short, specific questions (max 12 words each),',
        'mentioning the actual command, file or error when there is one. Prefer "why did X fail", "what does Y mean", "how do I Z".',
        lang ? `Write the questions in ${lang}.` : 'Write the questions in English.',
      ].join('\n')},
      {role: 'user', content: `TERMINAL:\n\`\`\`\n${screen}\n\`\`\``},
    ], {json: true, temperature: 0.4, maxTokens: 300, signal: ctl.signal})
    const data = fx.llm.parseJSON(reply)
    const list = Array.isArray(data) ? data : (data.questions || [])
    suggestions = list.map(x => String(typeof x === 'string' ? x : (x && (x.question || x.text)) || '').trim())
      .filter(Boolean).slice(0, 4)
    el.suggestState.textContent = ''
    renderChips()
  } catch (e) {
    if (e.message !== 'canceled') {
      el.suggestState.textContent = '(could not get suggestions)'
      el.suggestState.title = e.message
    }
  } finally {
    if (suggesting === ctl) suggesting = null
    el.refresh.disabled = false
  }
}

fx.terminal.onOutput(({id}) => { if (id === el.target.value) scheduleSuggest() })
fx.ui.onVisibility(v => { if (v) scheduleSuggest() })
el.refresh.addEventListener('click', () => scheduleSuggest(true))
el.auto.addEventListener('change', () => { persistSettings(); if (el.auto.checked) scheduleSuggest() })

// ---------------- persistence ----------------

function persistChat() {
  fx.storage.set('chat', chat.slice(-MAX_SAVED).map(m => ({role: m.role, text: m.text, lines: m.lines, error: m.error})))
    .catch(() => {})
}
function persistSettings() {
  fx.storage.set('settings', {ctx: el.ctx.value, lang: el.lang.value, auto: el.auto.checked}).catch(() => {})
}

fx.storage.all().then(st => {
  const set = st.settings || {}
  if (set.ctx in CONTEXT) el.ctx.value = String(set.ctx)
  if (set.lang in LANGS) el.lang.value = set.lang
  if (typeof set.auto === 'boolean') el.auto.checked = set.auto
  if (Array.isArray(st.chat)) chat = st.chat.filter(m => m && (m.role === 'user' || m.role === 'assistant'))
  renderLog()
}).catch(() => renderLog())

Promise.all([fx.terminal.list(), fx.terminal.active()]).then(([list, active]) => {
  sessions = list || []
  activeId = active ? active.id : null
  renderTargets()
  scheduleSuggest()
})
renderChips()
renderLog()
