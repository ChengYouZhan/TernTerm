import {useEffect, useRef, useState} from 'react'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {orderedWriter} from '../termwrite'
import {CommandCapture} from '../cmdcapture'
import {api, InputMode, on, Output, Session} from './api'
import History from './History'
import {applyMods, b64ToBytes, ctrlKey, isPaste, KeyName, keySeq, Mods, SHORTCUTS, typedText, unseen} from './keys'
import type {T} from './strings'

const THEME = {background: '#181a1f', foreground: '#d7dae0', cursor: '#d7dae0', selectionBackground: '#264f78'}
const NO_MODS: Mods = {ctrl: false, alt: false}
const ARROWS: [string, KeyName][] = [['↑', 'Up'], ['↓', 'Down'], ['←', 'Left'], ['→', 'Right']]
const PAGING: KeyName[] = ['Home', 'End', 'PgUp', 'PgDn']
const SYMBOLS = ['/', '-', '|', '~']

function screenText(term: Terminal): string {
    const buf = term.buffer.active
    const lines: string[] = []
    for (let i = 0; i < buf.length; i++) {
        const l = buf.getLine(i)
        if (!l) continue
        if (l.isWrapped && lines.length) lines[lines.length - 1] += l.translateToString(true)
        else lines.push(l.translateToString(true))
    }
    return lines.join('\n').trimEnd()
}

export default function Term({session, visible, fontSize, t, onExit}: {
    session: Session, visible: boolean, fontSize: number, t: T, onExit: (reason: string) => void
}) {
    const host = useRef<HTMLDivElement>(null)
    const term = useRef<Terminal | null>(null)
    const fit = useRef<() => void>(() => {})
    const send = useRef<(data: string) => void>(() => {})
    const typeCommand = useRef<(cmd: string) => void>(() => {})
    const mods = useRef<Mods>(NO_MODS)
    const mode = useRef<InputMode>('latin')
    const [armed, setArmed] = useState<Mods>(NO_MODS)
    const [ime, setIme] = useState(false)
    const [composing, setComposing] = useState('')
    const [sheet, setSheet] = useState<{ kind: 'text', text: string } | { kind: 'history' } | null>(null)
    const exitRef = useRef(onExit)
    exitRef.current = onExit
    const id = session.id

    const arm = (m: Mods) => { mods.current = m; setArmed(m) }

    useEffect(() => {
        const el = host.current!
        const x = new Terminal({fontSize, theme: THEME, cursorBlink: true, scrollback: 5000, fontFamily: 'monospace'})
        const f = new FitAddon()
        x.loadAddon(f)
        x.open(el)
        term.current = x
        const write = orderedWriter(d => api.write(id, d))
        const capture = new CommandCapture(x)
        send.current = d => {
            const m = mods.current
            if (m.ctrl || m.alt) arm(NO_MODS)
            const data = applyMods(d, m)
            const cmd = capture.input(data) // before the echo arrives
            if (cmd) api.historyAdd(session.machine, cmd).catch(() => { /* only the history misses it */ })
            write(data)
        }
        // Replaces a half-typed line (Ctrl+E Ctrl+U), but full-screen programs
        // such as tmux only get the text. Never presses Enter.
        typeCommand.current = cmd => {
            arm(NO_MODS)
            const shell = x.buffer.active.type === 'normal'
            if (shell) capture.mark()
            write((shell ? '\x05\x15' : '') + cmd)
            x.scrollToBottom()
        }

        let cols = 0, rows = 0
        fit.current = () => {
            if (!el.clientWidth || !el.clientHeight) return // hidden tab
            f.fit()
            if (x.cols === cols && x.rows === rows) return
            cols = x.cols
            rows = x.rows
            capture.moved()
            api.resize(id, cols, rows).catch(() => { /* the session has ended */ })
        }
        const ro = new ResizeObserver(() => fit.current())
        ro.observe(el)

        // Events that arrive before the replay are held back, then drawn
        // minus whatever the replay already contained.
        let shown = -1
        let early: Output[] = []
        const draw = (o: Output) => {
            const fresh = unseen(b64ToBytes(o.data), o.end, shown)
            shown = Math.max(shown, o.end)
            if (fresh.length) x.write(fresh)
        }
        // Old output can contain queries ("where is the cursor?"); answering
        // them again would type garbage into the shell, so input is connected
        // only after the replay is parsed.
        const offData = on<Output>('term:data:' + id, o => shown < 0 ? void early.push(o) : draw(o))
        let input: { dispose(): void } | null = null
        let gone = false
        api.replay(id).then(r => {
            if (gone) return
            shown = r.end
            x.write(b64ToBytes(r.data), () => { if (!gone) input = x.onData(d => send.current(d)) })
            early.forEach(draw)
            early = []
        }).catch(e => x.write(String(e)))
        const offExit = on<string>('term:exit:' + id, r => exitRef.current(r))

        const onFocus = () => { api.inputMode(mode.current) }
        const onBlur = () => { api.inputMode('off'); setComposing('') }
        x.textarea?.addEventListener('focus', onFocus)
        x.textarea?.addEventListener('blur', onBlur)

        // A finger scrolls the history, or moves the cursor in full-screen
        // programs, which have no history.
        let lastY = 0, rest = 0
        const start = (e: TouchEvent) => { lastY = e.touches[0].clientY; rest = 0 }
        const move = (e: TouchEvent) => {
            e.preventDefault()
            e.stopPropagation()
            const y = e.touches[0].clientY
            rest += lastY - y
            lastY = y
            const cell = el.clientHeight / x.rows
            const n = Math.trunc(rest / cell)
            if (!n) return
            rest -= n * cell
            if (x.buffer.active.type === 'normal') x.scrollLines(n)
            else write(keySeq(n > 0 ? 'Down' : 'Up', x.modes.applicationCursorKeysMode, NO_MODS).repeat(Math.abs(n)))
        }
        el.addEventListener('touchstart', start, {capture: true, passive: true})
        el.addEventListener('touchmove', move, {capture: true, passive: false})

        return () => {
            gone = true
            offData()
            offExit()
            input?.dispose()
            ro.disconnect()
            el.removeEventListener('touchstart', start, {capture: true})
            el.removeEventListener('touchmove', move, {capture: true})
            x.dispose()
            term.current = null
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [id])

    useEffect(() => {
        if (!term.current) return
        term.current.options.fontSize = fontSize
        fit.current()
    }, [fontSize])

    // Text from the keyboard goes to the tab in front.
    useEffect(() => {
        if (!visible) return
        fit.current()
        const offInput = on<string>('input:text', s => {
            term.current?.scrollToBottom()
            if (isPaste(s)) term.current?.paste(s)
            else send.current(typedText(s))
        })
        const offPaste = on('input:paste', paste)
        const offComposing = on<string>('input:composing', setComposing)
        return () => { offInput(); offPaste(); offComposing() }
    }, [visible])

    const press = (key: KeyName) => {
        const x = term.current
        if (!x) return
        const m = mods.current
        arm(NO_MODS)
        send.current(keySeq(key, x.modes.applicationCursorKeysMode, m))
    }
    const switchKeyboard = () => {
        mode.current = ime ? 'latin' : 'ime'
        setIme(!ime)
        term.current?.focus()
        api.inputMode(mode.current)
    }
    const paste = () => api.clipboardRead().then(s => { if (s) term.current?.paste(s) })
    // Without the focus, keys can't reach the terminal hidden behind the sheet.
    const openSheet = (s: typeof sheet) => { term.current?.blur(); setSheet(s) }
    // Keeps the terminal focused, so the keyboard stays open.
    const hold = (e: React.PointerEvent | React.MouseEvent) => e.preventDefault()

    return (
        <div className="term" style={{display: visible ? 'flex' : 'none'}}>
            <div className="term-host" ref={host}/>
            {session.exited && <div className="ended">{t('ended')}{session.reason && `: ${session.reason}`}</div>}
            {composing && <div className="composing">{composing}</div>}
            {!session.exited && (
                <div className="keybar" onMouseDown={hold}>
                    <div className="keyrow">
                        <button onClick={() => press('Esc')}>Esc</button>
                        <button onClick={() => press('Tab')}>Tab</button>
                        <button aria-label={t('history')} onClick={() => openSheet({kind: 'history'})}>🕘</button>
                        {SHORTCUTS.map(k => (
                            <button key={k} aria-label={`Ctrl+${k}`} onClick={() => send.current(ctrlKey(k))}>^{k}</button>
                        ))}
                        {PAGING.map(k => <button key={k} onClick={() => press(k)}>{k}</button>)}
                    </div>
                    <div className="keyrow">
                        <button className={armed.ctrl ? 'on' : ''} aria-pressed={armed.ctrl}
                                onClick={() => arm({...mods.current, ctrl: !mods.current.ctrl})}>Ctrl</button>
                        <button className={armed.alt ? 'on' : ''} aria-pressed={armed.alt}
                                onClick={() => arm({...mods.current, alt: !mods.current.alt})}>Alt</button>
                        <button aria-label={ime ? t('ime') : t('latin')} onClick={switchKeyboard}>{ime ? '中' : 'A'}</button>
                        {ARROWS.map(([label, k]) => <button key={k} aria-label={k} onClick={() => press(k)}>{label}</button>)}
                        <button aria-label={t('paste')} onClick={paste}>📋</button>
                        {SYMBOLS.map(s => <button key={s} onClick={() => send.current(s)}>{s}</button>)}
                        <button aria-label={t('screenText')}
                                onClick={() => term.current && openSheet({kind: 'text', text: screenText(term.current)})}>⧉</button>
                    </div>
                </div>
            )}
            {sheet?.kind === 'history' && (
                <History machine={session.machine} t={t} onClose={() => setSheet(null)}
                         onType={cmd => { typeCommand.current(cmd); setSheet(null); term.current?.focus() }}/>
            )}
            {sheet?.kind === 'text' && (
                <div className="sheet" role="dialog" aria-label={t('screenText')}>
                    <header>
                        <h2>{t('screenText')}</h2>
                        <button onClick={() => api.clipboardWrite(sheet.text)}>{t('copy')}</button>
                        <button onClick={() => setSheet(null)}>{t('close')}</button>
                    </header>
                    <pre>{sheet.text}</pre>
                </div>
            )}
        </div>
    )
}
