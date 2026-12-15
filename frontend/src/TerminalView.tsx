import {CSSProperties, useCallback, useEffect, useLayoutEffect, useRef, useState} from 'react'
import {IMarker, Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {SearchAddon} from '@xterm/addon-search'
import '@xterm/xterm/css/xterm.css'
import {HistoryAdd, HistoryList, SessionExportText, TermClose, TermResize, TermWrite, TermWriteBytes} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {emitTerminalInput, registerFocus, registerReader} from './plugins/bus'
import {useI18n} from './i18n'
import ContextMenu from './ContextMenu'
import {Cwd, formatDroppedPaths, parseOsc7, registerShell, shellFlavor} from './shellstate'
import {abandonsLine, cleanCommand, InputStart, stripPrompt} from './cmdcapture'
import {bytesPerRow, parseHex, Part, RxFormatter, RxHistory, RxMode, stamp} from './rxformat'
import {orderedWriter} from './termwrite'
import {findLine} from './termfind'

function b64ToBytes(b64: string): Uint8Array {
    const bin = atob(b64)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out
}

// writeParts hands formatter output to xterm. A {stamp} becomes a marker on
// the line the cursor is on once the bytes before it are parsed (write's
// callback), drawn as a decoration in the left gutter (.term-stamp).
function writeParts(term: Terminal, parts: Part[]) {
    for (const p of parts) {
        if (typeof p === 'string' || p instanceof Uint8Array) {
            term.write(p)
            continue
        }
        const time = p.stamp
        term.write('', () => {
            const marker = term.registerMarker(0)
            if (!marker) return
            term.registerDecoration({marker, x: 0, width: 1, layer: 'top'})?.onRender(el => {
                if (el.firstChild) return
                el.classList.add('term-stamp')
                const span = document.createElement('span')
                span.textContent = stamp(time)
                el.appendChild(span)
            })
        })
    }
}

function bytesToB64(b: Uint8Array): string {
    let bin = ''
    for (const c of b) bin += String.fromCharCode(c)
    return btoa(bin)
}

const DARK_TERM_THEME = {
    background: '#181a1f',
    foreground: '#d7dae0',
    cursor: '#d7dae0',
    selectionBackground: '#264f78',
}

const LIGHT_TERM_THEME = {
    background: '#ffffff',
    foreground: '#1f2328',
    cursor: '#1f2328',
    selectionBackground: '#b6d7ff',
    black: '#24292f',
    red: '#cf222e',
    green: '#116329',
    yellow: '#4d2d00',
    blue: '#0969da',
    magenta: '#8250df',
    cyan: '#1b7c83',
    white: '#6e7781',
    brightBlack: '#57606a',
    brightRed: '#a40e26',
    brightGreen: '#1a7f37',
    brightYellow: '#633c01',
    brightBlue: '#218bff',
    brightMagenta: '#a475f9',
    brightCyan: '#3192aa',
    brightWhite: '#8c959f',
}

export type TermAction = 'copy' | 'paste' | 'selectAll' | 'find'

type Props = {
    id: string
    title?: string
    kind: string // local | ssh | serial | adb
    // History key (terminal.Info.machine); commands are recorded when set
    // and history is on.
    machine?: string
    historyOn?: boolean
    logEnabled?: boolean
    logPath?: string
    onStartLog?: (stripAnsi: boolean, withTimestamps: boolean) => void
    onStopLog?: () => void
    onRevealLog?: () => void
    onNotify?: (msg: string) => void
    visible: boolean
    focused: boolean
    fontSize: number
    theme: 'dark' | 'light'
    copyOnSelect: boolean
    // Prefix every received line with its arrival time (View menu).
    timestamps?: boolean
    style?: CSSProperties
    // Echo typed characters locally (serial devices that don't echo back).
    localEcho?: boolean
    onFocus?: () => void
    onRegisterActions?: (id: string, handler: ((a: TermAction) => void) | null) => void
    onExit: (id: string, reason: string) => void
}

// One xterm.js instance bound to a backend session (see internal/terminal).
export default function TerminalView({
    id, title, kind, machine, historyOn = false, logEnabled = false, logPath, onStartLog, onStopLog, onRevealLog, onNotify, visible, focused, fontSize, theme, copyOnSelect, timestamps = false, style, localEcho, onFocus, onRegisterActions, onExit,
}: Props) {
    const {t} = useI18n()
    const host = useRef<HTMLDivElement>(null)
    const fitRef = useRef<FitAddon | null>(null)
    const searchRef = useRef<SearchAddon | null>(null)
    const termRef = useRef<Terminal | null>(null)
    const searchInputRef = useRef<HTMLInputElement>(null)
    const fontSizeRef = useRef(fontSize)
    fontSizeRef.current = fontSize
    const themeRef = useRef(theme)
    themeRef.current = theme
    const copyOnSelectRef = useRef(copyOnSelect)
    copyOnSelectRef.current = copyOnSelect

    const [searchOpen, setSearchOpen] = useState(false)
    const [query, setQuery] = useState('')
    const [caseSens, setCaseSens] = useState(false)
    const [regex, setRegex] = useState(false)
    const [menu, setMenu] = useState<{ x: number, y: number } | null>(null)
    const [pasteDraft, setPasteDraft] = useState<string | null>(null)
    const [pasteAnchor, setPasteAnchor] = useState<{ top: number, availH: number }>({top: 0, availH: 0})
    const [pasteBoxH, setPasteBoxH] = useState(0)
    const pasteRef = useRef<HTMLTextAreaElement>(null)
    const pasteBoxRef = useRef<HTMLDivElement>(null)

    // Received bytes go through a formatter (timestamps, hex dump). Serial
    // tabs keep the last 1 MB so switching Text/Hex can redraw what came in.
    const isSerial = kind === 'serial'
    const machineRef = useRef(machine)
    machineRef.current = machine
    const historyOnRef = useRef(historyOn)
    historyOnRef.current = historyOn
    // Where the user's input on the current line began (see cmdcapture.ts).
    const inputStart = useRef<InputStart | null>(null)
    const typeRef = useRef<(text: string) => void>(() => {})
    const [mode, setMode] = useState<RxMode>('text')
    const modeRef = useRef(mode)
    modeRef.current = mode
    const stampsRef = useRef(timestamps)
    stampsRef.current = timestamps
    const fmtRef = useRef(new RxFormatter('text', timestamps))
    const histRef = useRef(isSerial ? new RxHistory() : null)
    const [hexInput, setHexInput] = useState('')
    const [hexErr, setHexErr] = useState('')

    const redraw = useCallback(() => {
        const term = termRef.current, h = histRef.current
        if (!term || !h) return
        const f = new RxFormatter(modeRef.current, stampsRef.current, bytesPerRow(term.cols, stampsRef.current))
        fmtRef.current = f
        term.reset()
        writeParts(term, h.replay(f))
    }, [])

    const sendHex = () => {
        try {
            const b = parseHex(hexInput)
            setHexErr('')
            TermWriteBytes(id, bytesToB64(b)).catch(e => setHexErr(String(e)))
        } catch (e) {
            setHexErr((e as Error).message)
        }
    }

    const copySelection = useCallback(() => {
        const term = termRef.current
        if (!term || !term.hasSelection()) return false
        const sel = term.getSelection()
        if (sel) navigator.clipboard.writeText(sel).catch(() => {})
        return true
    }, [])

    // All text input for this terminal goes through one ordered writer:
    // separate TermWrite calls can overtake each other (see termwrite.ts).
    const [write] = useState(() => orderedWriter(d => TermWrite(id, d)))

    const sendPastedText = useCallback((text: string, execute = false) => {
        if (!text) return
        const term = termRef.current
        const normalized = text.replace(/\r?\n/g, '\r')
        const bracketed = !!term?.modes.bracketedPasteMode
        let wire: string
        if (bracketed) {
            const body = execute ? normalized.replace(/\r+$/, '') : normalized
            wire = `\x1b[200~${body}\x1b[201~` + (execute ? '\r' : '')
        } else {
            wire = execute && !normalized.endsWith('\r') ? normalized + '\r' : normalized
        }
        if (localEcho) term?.write(normalized.replace(/\r/g, '\r\n') + (execute && !normalized.endsWith('\r') ? '\r\n' : ''))
        write(wire)
        emitTerminalInput(id, normalized)
        term?.focus()
    }, [id, localEcho, write])

    const openPasteEditor = useCallback((text: string) => {
        const term = termRef.current
        const hostEl = host.current
        if (term && hostEl) {
            const screenEl = hostEl.querySelector<HTMLElement>('.xterm-screen')
            const rowH = screenEl && term.rows > 0
                ? screenEl.getBoundingClientRect().height / term.rows
                : fontSizeRef.current * 1.25
            // Place directly underneath the current cursor row (+6px host top padding + 4px gap).
            const top = Math.round(6 + (term.buffer.active.cursorY + 1) * rowH + 4)
            const availH = hostEl.getBoundingClientRect().height
            setPasteAnchor({top, availH})
        }
        setPasteDraft(text.replace(/\r\n/g, '\n').replace(/\r/g, '\n'))
        requestAnimationFrame(() => {
            const el = pasteRef.current
            if (el) {
                el.focus()
                el.selectionStart = el.selectionEnd = el.value.length
            }
        })
    }, [])

    // Measure the paste editor box whenever it opens, grows/shrinks with lines,
    // or is manually resized by the user, so we know how far to shift the canvas up.
    useLayoutEffect(() => {
        const el = pasteBoxRef.current
        if (pasteDraft === null || !el) {
            setPasteBoxH(0)
            return
        }
        const update = () => setPasteBoxH(el.offsetHeight)
        update()
        const ro = new ResizeObserver(update)
        ro.observe(el)
        return () => ro.disconnect()
    }, [pasteDraft])

    const pasteClipboard = useCallback(() => {
        navigator.clipboard.readText().then(text => {
            if (!text) return
            if (text.includes('\n') || text.includes('\r')) {
                openPasteEditor(text)
                return
            }
            sendPastedText(text)
        }).catch(() => {})
    }, [openPasteEditor, sendPastedText])

    const confirmPaste = useCallback(() => {
        if (pasteDraft === null) return
        const text = pasteDraft
        setPasteDraft(null)
        sendPastedText(text, true)
    }, [pasteDraft, sendPastedText])

    const cancelPaste = useCallback(() => {
        setPasteDraft(null)
        termRef.current?.focus()
    }, [])

    const openSearch = useCallback(() => {
        setSearchOpen(true)
        const sel = termRef.current?.getSelection()
        if (sel && !sel.includes('\n')) setQuery(sel)
        requestAnimationFrame(() => {
            searchInputRef.current?.focus()
            searchInputRef.current?.select()
        })
    }, [])

    const exportScrollback = useCallback(async () => {
        const term = termRef.current
        if (!term) return
        const buf = term.buffer.active
        const lines: string[] = []
        for (let i = 0; i < buf.length; i++) {
            const line = buf.getLine(i)
            if (!line) continue
            const text = line.translateToString(true)
            if (line.isWrapped && lines.length > 0) lines[lines.length - 1] += text
            else lines.push(text)
        }
        // Trim trailing empty lines from unused viewport rows.
        while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
        const safeName = (title || kind || 'terminal').replace(/[^a-zA-Z0-9._-]+/g, '_')
        const stampStr = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
        const saved = await SessionExportText(`${safeName}-${stampStr}.log`, lines.join('\n') + '\n').catch(() => '')
        if (saved && onNotify) onNotify(t('log.exported', {path: saved}))
    }, [title, kind, onNotify, t])

    const closeSearch = useCallback(() => {
        setSearchOpen(false)
        searchRef.current?.clearDecorations()
        termRef.current?.focus()
    }, [])

    useEffect(() => {
        if (!menu) return
        const close = () => setMenu(null)
        window.addEventListener('click', close)
        window.addEventListener('blur', close)
        return () => { window.removeEventListener('click', close); window.removeEventListener('blur', close) }
    }, [menu])

    useEffect(() => {
        const term = new Terminal({
            cursorBlink: true,
            fontFamily: '"Cascadia Mono", "JetBrains Mono", Consolas, "DejaVu Sans Mono", monospace',
            fontSize: fontSizeRef.current,
            scrollback: 10000,
            // registerDecoration (line timestamps) is still a "proposed" API in xterm 6.
            allowProposedApi: true,
            theme: themeRef.current === 'light' ? LIGHT_TERM_THEME : DARK_TERM_THEME,
        })
        const fit = new FitAddon()
        const search = new SearchAddon()
        term.loadAddon(fit)
        term.loadAddon(search)

        // Intercept copy/paste, search, and app-level shortcuts before xterm
        // sends control bytes to the shell.
        term.attachCustomKeyEventHandler(ev => {
            if (ev.type !== 'keydown') return true
            const mod = ev.ctrlKey || ev.metaKey
            if (!mod || ev.altKey) return true

            // Ctrl+1…9: type favorite #N of this machine's history.
            if (ev.ctrlKey && !ev.shiftKey && /^Digit[1-9]$/.test(ev.code) && historyOnRef.current && machineRef.current) {
                ev.preventDefault()
                const n = Number(ev.code.slice(5))
                HistoryList(machineRef.current)
                    .then(l => { const e = l?.find(x => x.fav === n); if (e) typeRef.current(e.cmd) })
                    .catch(() => {})
                return false
            }

            const k = ev.key.toLowerCase()
            // Font zoom & settings shortcuts (handled by App.tsx)
            if (['=', '+', '-', '_', '0', ','].includes(ev.key) ||
                ['Equal', 'Minus', 'Digit0', 'NumpadAdd', 'NumpadSubtract', 'Numpad0', 'Comma'].includes(ev.code)) {
                return false
            }
            // Ctrl+Shift+F -> open terminal search bar
            if (ev.shiftKey && k === 'f') {
                ev.preventDefault()
                openSearch()
                return false
            }
            // Ctrl+Shift+C -> always copy; Ctrl+C -> copy if text selected, else SIGINT
            if (k === 'c' && (ev.shiftKey || term.hasSelection())) {
                ev.preventDefault()
                if (term.hasSelection()) {
                    const sel = term.getSelection()
                    if (sel) navigator.clipboard.writeText(sel).catch(() => {})
                    term.clearSelection()
                }
                return false
            }
            // Ctrl+V / Ctrl+Shift+V -> paste from clipboard
            if (k === 'v') {
                ev.preventDefault()
                pasteClipboard()
                return false
            }
            return true
        })

        term.open(host.current!)
        termRef.current = term
        fitRef.current = fit
        searchRef.current = search

        const selDisp = term.onSelectionChange(() => {
            if (copyOnSelectRef.current && term.hasSelection()) {
                const sel = term.getSelection()
                if (sel) navigator.clipboard.writeText(sel).catch(() => {})
            }
        })

        const offData = EventsOn('term:data:' + id, (b64: string) => {
            const b = b64ToBytes(b64), now = Date.now()
            histRef.current?.push(b, now)
            writeParts(term, fmtRef.current.feed(b, now, term.buffer.active.type === 'alternate'))
        })
        const offExit = EventsOn('term:exit:' + id, (reason: string) => {
            term.write('\r\n\x1b[90m[session ended' + (reason ? ': ' + reason : '') + ']\x1b[0m\r\n')
            onExit(id, reason)
        })
        let highlights: IMarker[] = []
        const offHighlight = EventsOn('scripts:highlight', (h: {sessionId: string, color?: string, line?: string}) => {
            if (h.sessionId !== id) return
            const color = h.color || '#f0b429'
            term.write('', () => {
                const b = term.buffer.active, cursor = b.baseY + b.cursorY
                highlights = highlights.filter(m => !m.isDisposed)
                // The cursor has usually moved on from the line the script means,
                // so look the line up. Not on screen any more: mark nothing.
                const at = h.line
                    ? findLine(b, h.line, cursor, new Set(highlights.map(m => m.line)))
                    : {row: cursor, rows: 1}
                if (!at) return
                const marker = term.registerMarker(at.row - cursor)
                if (!marker) return
                highlights.push(marker)
                term.registerDecoration({marker, x: 0, width: term.cols, height: at.rows, layer: 'bottom'})?.onRender(el => {
                    el.style.borderLeft = `3px solid ${color}`
                    el.style.backgroundColor = `${color}22`
                })
            })
        })
        // Command capture: remember where typing began, read the line on Enter.
        const markStart = () => {
            if (inputStart.current) return
            const b = term.buffer.active
            inputStart.current = {row: b.baseY + b.cursorY, col: b.cursorX}
        }
        let lastPrompt = '' // text before the input, from the last good capture
        const readInput = (): string => {
            const s = inputStart.current
            inputStart.current = null
            const b = term.buffer.active
            if (!s) return ''
            // The logical line the cursor is on (wrapped rows joined).
            let first = b.baseY + b.cursorY
            while (first > 0 && b.getLine(first)?.isWrapped) first--
            const rowsFrom = (row: number, col: number) => {
                let text = ''
                for (let r = row; ; r++) {
                    const line = b.getLine(r)
                    if (!line || (r > row && !line.isWrapped)) break
                    const last = !b.getLine(r + 1)?.isWrapped
                    text += line.translateToString(last, r === row ? col : 0)
                }
                return text
            }
            if (s.row >= first && s.row <= b.baseY + b.cursorY) {
                if (s.row === first) lastPrompt = b.getLine(first)?.translateToString(false, 0, s.col) ?? ''
                return cleanCommand(rowsFrom(s.row, s.col))
            }
            // Typed ahead of the prompt: the start is on an older line.
            const cmd = stripPrompt(rowsFrom(first, 0), lastPrompt)
            return cmd === null ? '' : cleanCommand(cmd)
        }
        const trackInput = (d: string) => {
            if (!historyOnRef.current || !machineRef.current || modeRef.current !== 'text' ||
                term.buffer.active.type === 'alternate') {
                inputStart.current = null
                return
            }
            if (d === '\r') {
                const cmd = readInput()
                if (cmd) HistoryAdd(machineRef.current, cmd).catch(() => {})
            } else if (abandonsLine(d) || d.includes('\r')) {
                inputStart.current = null // Ctrl+C, or a multi-line paste
            } else {
                markStart()
            }
        }
        const input = term.onData(d => {
            trackInput(d) // before the echo arrives: the cursor is still at the prompt
            if (localEcho && modeRef.current === 'text') term.write(d.replace(/\r/g, '\r\n'))
            write(d)
            emitTerminalInput(id, d)
        })
        // Typing for the user (history click, Ctrl+N): POSIX shells get the
        // half-typed line cleared first (Ctrl+E Ctrl+U). Never presses Enter.
        typeRef.current = text => {
            if (term.buffer.active.type === 'alternate') return
            markStart()
            const clear = kind === 'ssh' || kind === 'adb' ? '\x05\x15' : ''
            write(clear + text)
            term.focus()
        }
        const offFocus = registerFocus(id, () => term.focus())

        // Folder tracking for the file panel (see shellstate.ts). An OSC 7
        // that arrives while nobody asked for one was sent by the shell on
        // its own, so later reports can be trusted without probing.
        let cwd: Cwd | null = null
        let waiters: ((c: Cwd) => void)[] = []
        const osc7 = term.parser.registerOscHandler(7, data => {
            const p = parseOsc7(data)
            if (p) {
                cwd = {...p, auto: waiters.length === 0 || !!cwd?.auto}
                const w = waiters
                waiters = []
                w.forEach(f => f(cwd!))
            }
            return true
        })
        const offShell = registerShell(id, {
            cwd: () => cwd,
            busy: () => term.buffer.active.type === 'alternate',
            type: text => typeRef.current(text),
            send: data => write(data),
            nextCwd: timeoutMs => new Promise(resolve => {
                const done = (c: Cwd | null) => { clearTimeout(timer); resolve(c) }
                const timer = setTimeout(() => {
                    waiters = waiters.filter(f => f !== done)
                    resolve(null)
                }, timeoutMs)
                waiters.push(done)
            }),
        })
        // Plugins read the rendered text (cursor moves and redraws already applied).
        const offReader = registerReader(id, (from, max) => {
            const b = term.buffer.active
            const end = b.length
            let start = from ?? end - max
            start = Math.max(0, Math.min(start, end), end - max)
            const rows: string[] = [], wrapped: boolean[] = []
            for (let i = start; i < end; i++) {
                const line = b.getLine(i)
                rows.push(line?.translateToString(true) ?? '')
                wrapped.push(!!line?.isWrapped)
            }
            return {start, rows, wrapped, cursor: b.baseY + b.cursorY}
        })
        const resize = term.onResize(({cols, rows}) => {
            TermResize(id, cols, rows).catch(() => {})
            // Reflow moved the rows: keep that a line was started, but let
            // readInput cut the prompt from the text instead.
            if (inputStart.current) inputStart.current = {row: -1, col: 0}
            // Hex rows must not wrap: re-layout when the row width changes.
            const f = fmtRef.current
            if (f.mode === 'hex' && bytesPerRow(cols, f.stamps) !== f.perRow) redraw()
        })

        const ro = new ResizeObserver(() => {
            if (host.current && host.current.offsetWidth > 0) fit.fit()
        })
        ro.observe(host.current!)

        return () => {
            ro.disconnect()
            selDisp.dispose()
            input.dispose()
            resize.dispose()
            offData()
            offExit()
            offHighlight()
            offFocus()
            osc7.dispose()
            offShell()
            offReader()
            term.dispose()
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [id])

    // Text/Hex switch: redraw the kept bytes in the new layout.
    const firstMode = useRef(true)
    useEffect(() => {
        if (firstMode.current) { firstMode.current = false; return }
        redraw()
        termRef.current?.focus()
    }, [mode, redraw])

    // Timestamps apply from now on; a hex view is redrawn because its row
    // layout changes.
    useEffect(() => {
        fmtRef.current.stamps = timestamps
        if (fmtRef.current.mode === 'hex') redraw()
    }, [timestamps, redraw])

    // Text-mode stamps sit in a gutter left of the text; refit when it
    // appears or goes away.
    const gutter = timestamps && mode === 'text'
    useEffect(() => {
        requestAnimationFrame(() => { if (host.current && host.current.offsetWidth > 0) fitRef.current?.fit() })
    }, [gutter, fontSize])

    useEffect(() => {
        const term = termRef.current
        if (!term || term.options.fontSize === fontSize) return
        term.options.fontSize = fontSize
        if (host.current && host.current.offsetWidth > 0) {
            requestAnimationFrame(() => fitRef.current?.fit())
        }
    }, [fontSize])

    useEffect(() => {
        const term = termRef.current
        if (!term) return
        term.options.theme = theme === 'light' ? LIGHT_TERM_THEME : DARK_TERM_THEME
    }, [theme])

    useEffect(() => {
        if (visible) {
            requestAnimationFrame(() => {
                fitRef.current?.fit()
                if (focused && !searchOpen) termRef.current?.focus()
            })
        }
    }, [visible, focused, searchOpen])

    // Live highlight when query or options change.
    useEffect(() => {
        if (!searchOpen) return
        if (!query) {
            searchRef.current?.clearDecorations()
            return
        }
        searchRef.current?.findNext(query, {caseSensitive: caseSens, regex, incremental: true})
    }, [searchOpen, query, caseSens, regex])

    const actionRef = useRef<(a: TermAction) => void>(() => {})
    actionRef.current = (a: TermAction) => {
        switch (a) {
            case 'copy': copySelection(); break
            case 'paste': pasteClipboard(); break
            case 'selectAll': termRef.current?.selectAll(); termRef.current?.focus(); break
            case 'find': openSearch(); break
        }
    }
    useEffect(() => {
        if (!onRegisterActions) return
        onRegisterActions(id, a => actionRef.current(a))
        return () => onRegisterActions(id, null)
    }, [id, onRegisterActions])

    const findDir = (dir: 'next' | 'prev') => {
        if (!query) return
        const opts = {caseSensitive: caseSens, regex}
        if (dir === 'next') searchRef.current?.findNext(query, opts)
        else searchRef.current?.findPrevious(query, opts)
    }

    const pasteShift = pasteDraft !== null && pasteAnchor.availH > 0
        ? Math.max(0, pasteAnchor.top + pasteBoxH + 10 - pasteAnchor.availH)
        : 0
    const pasteTop = Math.max(8, pasteAnchor.top - pasteShift)
    const termBg = theme === 'light' ? LIGHT_TERM_THEME.background : DARK_TERM_THEME.background

    return (
        <div className={'term-wrap' + (gutter ? ' stamps' : '')} onMouseDown={onFocus}
             data-term-id={id} data-term-kind={kind} data-term-title={title ?? ''}
             onDragOver={ev => {
                 if (ev.dataTransfer.types.includes('application/x-ternterm-paths')) {
                     ev.preventDefault()
                     ev.dataTransfer.dropEffect = 'copy'
                 }
             }}
             onDrop={ev => {
                 const raw = ev.dataTransfer.getData('application/x-ternterm-paths')
                 if (!raw) return
                 ev.preventDefault()
                 try {
                     const paths = JSON.parse(raw) as string[]
                     if (!Array.isArray(paths) || !paths.length) return
                     const flavor = kind === 'local' ? shellFlavor(title) : 'posix'
                     write(formatDroppedPaths(paths, flavor))
                     termRef.current?.focus()
                 } catch { /* ignore malformed */ }
             }}
             onContextMenu={e => {
                 e.preventDefault()
                 setMenu({x: e.clientX, y: e.clientY})
             }}
             style={{...style, display: visible ? 'block' : 'none', background: termBg, '--term-fs': `${fontSize}px`} as CSSProperties}>
            <div className="term-host" ref={host}
                 onPasteCapture={e => {
                     const text = e.clipboardData?.getData('text')
                     if (text && (text.includes('\n') || text.includes('\r'))) {
                         e.preventDefault()
                         e.stopPropagation()
                         openPasteEditor(text)
                     }
                 }}
                 style={{
                bottom: isSerial ? 'var(--serial-bar-h)' : undefined,
                // "12:34:56.789" at the gutter's 0.85em monospace, plus a gap.
                paddingLeft: gutter ? Math.round(fontSize * 0.85 * 0.62 * 12) + 18 : undefined,
                transform: pasteShift > 0 ? `translateY(-${pasteShift}px)` : undefined,
            }}/>
            {isSerial && (
                <div className="serial-bar">
                    <div className="seg" title={t('serial.viewTip')}>
                        <button className={mode === 'text' ? 'on' : ''} onClick={() => setMode('text')}>{t('serial.text')}</button>
                        <button className={mode === 'hex' ? 'on' : ''} onClick={() => setMode('hex')}>Hex</button>
                    </div>
                    <input value={hexInput} spellCheck={false} placeholder={t('serial.hexPlaceholder')}
                           className={hexErr ? 'bad' : ''}
                           onChange={e => { setHexInput(e.target.value); setHexErr('') }}
                           onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); sendHex() } }}/>
                    <button onClick={sendHex} disabled={!hexInput.trim()}>{t('serial.sendHex')}</button>
                    {hexErr && <span className="serial-err">{hexErr}</span>}
                </div>
            )}
            {pasteDraft !== null && (
                <div ref={pasteBoxRef}
                     className={'term-paste-editor ' + theme}
                     style={{
                         top: `${pasteTop}px`,
                         left: gutter ? `${Math.round(fontSize * 0.85 * 0.62 * 12) + 18}px` : '8px',
                     }}
                     onMouseDown={e => e.stopPropagation()}
                     onContextMenu={e => e.stopPropagation()}>
                    <div className="term-paste-head">
                        <span className="term-paste-badge">{t('term.pasteEditMode')}</span>
                        <span className="term-paste-meta">
                            {t('term.pasteLines', {count: pasteDraft.split('\n').length})}
                        </span>
                        <span className="grow"/>
                        <button type="button" onClick={cancelPaste}>{t('common.cancel')} (Esc)</button>
                        <button type="button" className="primary" onClick={confirmPaste}>
                            {t('term.pasteSend')} (Ctrl+Enter)
                        </button>
                    </div>
                    <textarea
                        ref={pasteRef}
                        className="term-paste-area"
                        spellCheck={false}
                        style={{fontSize: `${fontSize}px`}}
                        rows={Math.min(12, Math.max(3, pasteDraft.split('\n').length))}
                        value={pasteDraft}
                        onChange={e => setPasteDraft(e.target.value)}
                        onKeyDown={e => {
                            if (e.key === 'Escape') {
                                e.preventDefault()
                                cancelPaste()
                            } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                                e.preventDefault()
                                confirmPaste()
                            } else if (e.key === 'Tab') {
                                e.preventDefault()
                                const el = e.currentTarget
                                const s = el.selectionStart, end = el.selectionEnd
                                const next = pasteDraft.slice(0, s) + '  ' + pasteDraft.slice(end)
                                setPasteDraft(next)
                                requestAnimationFrame(() => { el.selectionStart = el.selectionEnd = s + 2 })
                            }
                        }}
                    />
                </div>
            )}
            {searchOpen && (
                <div className="term-search" onMouseDown={e => e.stopPropagation()}>
                    <input
                        ref={searchInputRef}
                        value={query}
                        onChange={e => setQuery(e.target.value)}
                        placeholder={t('term.searchPlaceholder')}
                        onKeyDown={e => {
                            if (e.key === 'Escape') { e.preventDefault(); closeSearch() }
                            else if (e.key === 'Enter') { e.preventDefault(); findDir(e.shiftKey ? 'prev' : 'next') }
                        }}
                    />
                    <button className={caseSens ? 'on' : ''} title={t('term.matchCase')}
                            onClick={() => setCaseSens(v => !v)}>Aa
                    </button>
                    <button className={regex ? 'on' : ''} title={t('term.regex')}
                            onClick={() => setRegex(v => !v)}>.*
                    </button>
                    <button title={t('term.prevMatch')} onClick={() => findDir('prev')}>↑</button>
                    <button title={t('term.nextMatch')} onClick={() => findDir('next')}>↓</button>
                    <button title="Close" onClick={closeSearch}>×</button>
                </div>
            )}
            {menu && (
                <ContextMenu x={menu.x} y={menu.y}>
                    <div onClick={() => { copySelection(); termRef.current?.focus() }}>{t('term.copy')}</div>
                    <div onClick={() => pasteClipboard()}>{t('term.paste')}</div>
                    <div onClick={() => { termRef.current?.selectAll(); termRef.current?.focus() }}>{t('term.selectAll')}</div>
                    <div className="sep"/>
                    <div onClick={() => openSearch()}>{t('term.find')}</div>
                    <div onClick={() => { termRef.current?.clear(); termRef.current?.focus() }}>{t('term.clear')}</div>
                    <div className="sep"/>
                    {logEnabled && !logPath && onStartLog && (
                        <>
                            <div onClick={() => onStartLog(true, timestamps)}>{t('log.start')}</div>
                            <div onClick={() => onStartLog(false, false)}>{t('log.startRaw')}</div>
                        </>
                    )}
                    {logEnabled && logPath && onStopLog && (
                        <>
                            <div className="danger" onClick={() => onStopLog()}>{t('log.stop')}</div>
                            {onRevealLog && <div onClick={() => onRevealLog()}>{t('log.reveal')}</div>}
                        </>
                    )}
                    <div onClick={() => exportScrollback()}>{t('log.export')}</div>
                </ContextMenu>
            )}
        </div>
    )
}

export function closeSession(id: string) {
    return TermClose(id).catch(() => {})
}
