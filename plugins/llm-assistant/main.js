// Assistant: a chat with the local LLM about what a terminal shows.
//
// - Every question is sent with the last N lines of the chosen terminal
//   (fx.terminal.readText), so "why did this fail?" just works. Earlier
//   questions in the chat are sent without their snapshot to save tokens.
// - When the chat is empty, preset starter suggestions are shown inside the
//   log area (not LLM-generated) and scroll away once the conversation starts.
// - Answers are rendered as light markdown with collapsible thinking blocks.
//   Code blocks get Copy and, for one-line commands, Insert (types it into
//   the terminal WITHOUT Enter, so the user always decides whether to run it).
// - The model ends each answer with "Follow-ups: a | b | c", shown as chips.
'use strict'

const t = fx.i18n.create({
  en: {
    noTerms: 'No terminals open',
    ctx0: 'No terminal text',
    ctx60: 'Last 60 lines',
    ctx200: 'Last 200 lines',
    ctx600: 'Last 600 lines',
    thinkAuto: 'Think: Auto',
    thinkOff: 'Think: Off',
    thinkLow: 'Think: Low',
    thinkMed: 'Think: Med',
    thinkHigh: 'Think: High',
    langAuto: 'Auto',
    placeholder: 'Ask about the terminal, a log, or how to use a command…  (Enter to send, Shift+Enter for a new line)',
    newChat: 'New',
    newChatTip: 'Start a new chat',
    send: 'Send',
    stop: '■ Stop',
    emptyLine1: 'Ask anything about the terminal on the left — errors, logs, or how to use a command.',
    emptyLine2: 'The last lines of the terminal are sent with your question (change that above).',
    q1: 'Explain the last error and how to fix it',
    q2: 'Summarize this output / log',
    q3: 'Explain the last command I ran',
    q4: 'What should I run next?',
    termLines: '+ {n} terminal line(s)',
    thinking: 'Thinking…',
    thought: 'Thought',
    typing: 'thinking…',
    noFinalAnswer: '(No final answer after thinking — try setting Thinking to Low or Off.)',
    noModel: 'No LLM model is set up yet.',
    stopped: 'Stopped.',
    llmSettings: 'LLM settings…',
    copy: 'Copy',
    copied: 'Copied',
    insert: 'Insert',
    insertTip: 'Type it into the terminal (does not press Enter)',
    noTermInsert: 'No terminal to insert into',
    askThis: 'Ask this',
  },
  'zh-TW': {
    noTerms: '尚未開啟終端機',
    ctx0: '不附加終端內容',
    ctx60: '最近 60 行',
    ctx200: '最近 200 行',
    ctx600: '最近 600 行',
    thinkAuto: '思考：自動',
    thinkOff: '思考：關閉',
    thinkLow: '思考：低',
    thinkMed: '思考：中',
    thinkHigh: '思考：高',
    langAuto: '自動',
    placeholder: '詢問關於終端機、日誌或指令用法的問題…（Enter 送出，Shift+Enter 換行）',
    newChat: '新對話',
    newChatTip: '開始新的對話',
    send: '送出',
    stop: '■ 停止',
    emptyLine1: '可以詢問左側終端機的任何問題 — 錯誤訊息、日誌分析或指令教學。',
    emptyLine2: '提問時會自動附上終端機最後幾行內容（可在上方調整）。',
    q1: '解釋最後一個錯誤並告訴我如何修復',
    q2: '摘要這段輸出 / 日誌內容',
    q3: '解釋我剛剛執行的指令',
    q4: '接下來應該執行什麼指令？',
    termLines: '+ {n} 行終端機內容',
    thinking: '思考中…',
    thought: '思考過程',
    typing: '思考中…',
    noFinalAnswer: '（思考結束但未產生正式回覆 — 請嘗試將思考程度調為「低」或「關閉」。）',
    noModel: '尚未設定 LLM 模型。',
    stopped: '已停止。',
    llmSettings: 'LLM 設定…',
    copy: '複製',
    copied: '已複製',
    insert: '輸入到終端',
    insertTip: '將指令輸入終端機（不會自動按 Enter）',
    noTermInsert: '找不到可輸入的終端機',
    askThis: '點擊提問',
  },
}, 'en')

const CONTEXT = [
  {lines: 0, key: 'ctx0'},
  {lines: 60, key: 'ctx60'},
  {lines: 200, key: 'ctx200'},
  {lines: 600, key: 'ctx600'},
]
const LANGS = {
  auto: null,
  en: 'English',
  'zh-TW': '繁體中文',
  'zh-CN': '简体中文',
  ja: '日本語',
  ko: '한국어',
}
const THINKS = [
  ['', 'thinkAuto'],
  ['off', 'thinkOff'],
  ['low', 'thinkLow'],
  ['medium', 'thinkMed'],
  ['high', 'thinkHigh'],
]
const LANG_NAMES = {en: 'English', 'zh-TW': 'Traditional Chinese (Taiwan)', 'zh-CN': 'Simplified Chinese',
  ja: 'Japanese', ko: 'Korean'}
const QUICK_KEYS = ['q1', 'q2', 'q3', 'q4']
const MAX_SAVED = 40 // chat messages kept in storage
const FOLLOW_RE = /^[ \t>*_-]*(?:follow[- ]?ups?|後續問題|后续问题|追問|追问|関連質問)\s*[:：]\s*(.*)$/im

document.body.innerHTML = `
<div class="app">
  <div class="bar">
    <select id="target" title="Terminal the questions are about"></select>
    <select id="ctx" title="How much of the terminal to send with each question"></select>
  </div>
  <div id="log" class="log"></div>
  <div class="composer">
    <textarea id="q" rows="2" placeholder="Ask about the terminal, a log, or how to use a command…  (Enter to send, Shift+Enter for a new line)"></textarea>
    <div class="bar">
      <select id="lang" title="Answer language"></select>
      <select id="think" title="Thinking / reasoning effort"></select>
      <button id="clear" title="Start a new chat">New</button>
      <span class="grow"></span>
      <button id="send" class="primary">Send</button>
    </div>
  </div>
</div>`

const $ = id => document.getElementById(id)
const el = {
  target: $('target'), ctx: $('ctx'), log: $('log'), q: $('q'),
  lang: $('lang'), think: $('think'), clear: $('clear'), send: $('send'),
}
CONTEXT.forEach((c, i) => el.ctx.add(new Option(t(c.key), String(i))))
el.ctx.value = '1' // 60 lines: small local models often have a 4K context
for (const [k, v] of Object.entries(LANGS)) el.lang.add(new Option(v || t('langAuto'), k))
for (const [k, key] of THINKS) el.think.add(new Option(t(key), k))

let sessions = []
let activeId = null
let follow = true      // target follows the active terminal until the user picks one
let chat = []          // [{role:'user'|'assistant', text, lines?, error?, thinkOpen?}]
let busy = null        // AbortController of the running answer

// ---------------- terminals ----------------

function target() { return sessions.find(s => s.id === el.target.value) || null }

function renderTargets() {
  const cur = el.target.value
  el.target.innerHTML = ''
  if (!sessions.length) el.target.add(new Option(t('noTerms'), ''))
  for (const s of sessions) el.target.add(new Option(`${s.title} (${s.kind})`, s.id))
  const want = follow ? activeId : cur
  if (want && sessions.some(s => s.id === want)) el.target.value = want
  el.target.disabled = !sessions.length
}

fx.terminal.onSessions(list => { sessions = list || []; renderTargets() })
fx.terminal.onActive(s => {
  activeId = s ? s.id : null
  if (follow) renderTargets()
})
el.target.addEventListener('change', () => { follow = false })
el.ctx.addEventListener('change', persistSettings)
el.lang.addEventListener('change', persistSettings)
el.think.addEventListener('change', persistSettings)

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
    bot.error = t('noModel')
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
  let timer = 0
  const scheduleRender = () => {
    if (timer) return
    timer = setTimeout(() => { timer = 0; renderLast() }, 80)
  }
  try {
    const full = await fx.llm.chat(messages, {
      temperature: 0.3,
      think: el.think.value,
      signal: busy.signal,
      onDelta: (_, acc) => {
        bot.text = acc
        scheduleRender()
      },
    })
    bot.text = full
  } catch (e) {
    bot.error = e.message === 'canceled' ? t('stopped') : e.message
  } finally {
    if (timer) { clearTimeout(timer); timer = 0 }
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
  el.send.textContent = busy ? t('stop') : t('send')
  el.send.classList.toggle('danger', !!busy)
  el.send.classList.toggle('primary', !busy)
  for (const b of document.querySelectorAll('.chip')) b.disabled = !!busy
}

// Split an answer into its thinking block, the text to show and follow-ups.
// streaming: the reply is still arriving (untagged thinking may be open).
function cleanAnswer(text, streaming) {
  const {thinking, body: rawBody, thinkingOpen} = fx.llm.splitThinking(text, {streaming})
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
    const p1 = document.createElement('div')
    p1.textContent = t('emptyLine1')
    const p2 = document.createElement('div')
    p2.textContent = t('emptyLine2')
    const chips = document.createElement('div')
    chips.className = 'chips starter'
    for (const qk of QUICK_KEYS) chips.append(chip(t(qk), 'quick'))
    empty.append(p1, p2, chips)
    el.log.append(empty)
  }
  chat.forEach((m, i) => el.log.append(renderMessage(m, i === chat.length - 1)))
  el.log.scrollTop = el.log.scrollHeight
}

function renderLast() {
  const last = el.log.lastElementChild
  const m = chat[chat.length - 1]
  if (!last || !m) return
  const stick = el.log.scrollHeight - el.log.scrollTop - el.log.clientHeight < 40
  // Fast path: while the model is still only streaming <think>...</think>,
  // update the thinking text in-place without rebuilding the whole DOM.
  if (m.role === 'assistant' && !m.error) {
    const {thinking, thinkingOpen, body} = cleanAnswer(m.text, !!busy)
    if (!body && thinkingOpen) {
      const tb = last.querySelector('.thinking-body')
      if (tb) {
        tb.textContent = thinking || '…'
        if (stick) el.log.scrollTop = el.log.scrollHeight
        return
      }
    }
  }
  last.replaceWith(renderMessage(m, true))
  if (stick) el.log.scrollTop = el.log.scrollHeight
}

function renderMessage(m, isLast) {
  const box = document.createElement('div')
  box.className = 'msg ' + m.role
  if (m.role === 'user') {
    const bubble = document.createElement('div')
    bubble.className = 'bubble'
    bubble.textContent = m.text
    box.append(bubble)
    if (m.lines) {
      const meta = document.createElement('div')
      meta.className = 'meta muted'
      meta.textContent = t('termLines', {n: m.lines})
      box.append(meta)
    }
    return box
  }
  const {thinking, thinkingOpen, body, follow} = cleanAnswer(m.text, isLast && !!busy && !m.error)
  if (thinking || (thinkingOpen && isLast && busy)) {
    const det = document.createElement('details')
    det.className = 'thinking'
    det.open = !!m.thinkOpen
    det.addEventListener('toggle', () => { m.thinkOpen = det.open })
    const sum = document.createElement('summary')
    sum.textContent = thinkingOpen && isLast && busy ? t('thinking') : t('thought')
    const tb = document.createElement('div')
    tb.className = 'thinking-body'
    tb.textContent = thinking || '…'
    det.append(sum, tb)
    box.append(det)
  }
  const content = document.createElement('div')
  content.className = 'md'
  if (body) renderMarkdown(body, content)
  else if (!m.error && !thinking && !thinkingOpen) {
    const sp = document.createElement('span')
    sp.className = 'typing muted'
    sp.textContent = t('typing')
    content.append(sp)
  } else if (!m.error && thinking && (!isLast || !busy)) {
    const sp = document.createElement('span')
    sp.className = 'muted'
    sp.textContent = t('noFinalAnswer')
    content.append(sp)
  }
  if (content.childNodes.length) box.append(content)
  if (m.error) {
    const err = document.createElement('div')
    err.className = 'error'
    err.textContent = m.error
    if (m.error !== t('stopped') && m.error !== 'Stopped.') {
      const b = document.createElement('button')
      b.textContent = t('llmSettings')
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
  b.title = t('askThis')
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
  copy.textContent = t('copy')
  copy.addEventListener('click', async () => {
    await fx.clipboard.write(code)
    copy.textContent = t('copied')
    setTimeout(() => { copy.textContent = t('copy') }, 1200)
  })
  head.append(copy)

  const cmds = commandText(code)
  const shellish = !lang || /^(bash|sh|shell|zsh|console|powershell|ps1|pwsh|cmd|bat|text)$/i.test(lang)
  if (shellish && cmds.length === 1) {
    const ins = document.createElement('button')
    ins.textContent = t('insert')
    ins.title = t('insertTip')
    ins.addEventListener('click', async () => {
      const s = target()
      if (!s) return fx.ui.notify(t('noTermInsert'))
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

// ---------------- persistence ----------------

function persistChat() {
  fx.storage.set('chat', chat.slice(-MAX_SAVED).map(m => ({role: m.role, text: m.text, lines: m.lines, error: m.error})))
    .catch(() => {})
}
function persistSettings() {
  fx.storage.set('settings', {ctx: el.ctx.value, lang: el.lang.value, think: el.think.value}).catch(() => {})
}

fx.storage.all().then(st => {
  const set = st.settings || {}
  if (set.ctx in CONTEXT) el.ctx.value = String(set.ctx)
  if (set.lang in LANGS) el.lang.value = set.lang
  if (typeof set.think === 'string' && THINKS.some(([k]) => k === set.think)) el.think.value = set.think
  if (Array.isArray(st.chat)) chat = st.chat.filter(m => m && (m.role === 'user' || m.role === 'assistant'))
  renderLog()
}).catch(() => renderLog())

function applyLocale() {
  const curCtx = el.ctx.value
  el.ctx.innerHTML = ''
  CONTEXT.forEach((c, i) => el.ctx.add(new Option(t(c.key), String(i))))
  el.ctx.value = curCtx

  const curLang = el.lang.value
  el.lang.innerHTML = ''
  for (const [k, v] of Object.entries(LANGS)) el.lang.add(new Option(v || t('langAuto'), k))
  el.lang.value = curLang

  const curThink = el.think.value
  el.think.innerHTML = ''
  for (const [k, key] of THINKS) el.think.add(new Option(t(key), k))
  el.think.value = curThink

  el.q.placeholder = t('placeholder')
  el.clear.textContent = t('newChat')
  el.clear.title = t('newChatTip')
  refreshButtons()
  renderTargets()
  renderLog()
}
fx.ui.onLang(applyLocale)
applyLocale()

Promise.all([fx.terminal.list(), fx.terminal.active()]).then(([list, active]) => {
  sessions = list || []
  activeId = active ? active.id : null
  renderTargets()
})
