import {CSSProperties, useEffect, useRef} from 'react'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {TermClose, TermResize, TermWrite} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {emitTerminalInput, registerFocus, registerReader} from './plugins/bus'

function b64ToBytes(b64: string): Uint8Array {
    const bin = atob(b64)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out
}

type Props = {
    id: string
    visible: boolean
    focused: boolean
    fontSize: number
    style?: CSSProperties
    // Echo typed characters locally (serial devices that don't echo back).
    localEcho?: boolean
    onFocus?: () => void
    onExit: (id: string, reason: string) => void
}

// One xterm.js instance bound to a backend session (see internal/terminal).
export default function TerminalView({id, visible, focused, fontSize, style, localEcho, onFocus, onExit}: Props) {
    const host = useRef<HTMLDivElement>(null)
    const fitRef = useRef<FitAddon | null>(null)
    const termRef = useRef<Terminal | null>(null)
    const fontSizeRef = useRef(fontSize)
    fontSizeRef.current = fontSize

    useEffect(() => {
        const term = new Terminal({
            cursorBlink: true,
            fontFamily: '"Cascadia Mono", "JetBrains Mono", Consolas, "DejaVu Sans Mono", monospace',
            fontSize: fontSizeRef.current,
            scrollback: 10000,
            theme: {background: '#181a1f', foreground: '#d7dae0'},
        })
        // Let app-level font-size and settings shortcuts pass through instead
        // of sending control bytes (e.g. Ctrl+- -> 0x1f) to the shell.
        term.attachCustomKeyEventHandler(ev => {
            if ((ev.ctrlKey || ev.metaKey) && !ev.altKey) {
                if (['=', '+', '-', '_', '0', ','].includes(ev.key) ||
                    ['Equal', 'Minus', 'Digit0', 'NumpadAdd', 'NumpadSubtract', 'Numpad0', 'Comma'].includes(ev.code)) {
                    return false
                }
            }
            return true
        })
        const fit = new FitAddon()
        term.loadAddon(fit)
        term.open(host.current!)
        termRef.current = term
        fitRef.current = fit

        const offData = EventsOn('term:data:' + id, (b64: string) => term.write(b64ToBytes(b64)))
        const offExit = EventsOn('term:exit:' + id, (reason: string) => {
            term.write('\r\n\x1b[90m[session ended' + (reason ? ': ' + reason : '') + ']\x1b[0m\r\n')
            onExit(id, reason)
        })
        const input = term.onData(d => {
            if (localEcho) term.write(d.replace(/\r/g, '\r\n'))
            TermWrite(id, d).catch(() => {})
            emitTerminalInput(id, d)
        })
        const offFocus = registerFocus(id, () => term.focus())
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
        const resize = term.onResize(({cols, rows}) => { TermResize(id, cols, rows).catch(() => {}) })

        const ro = new ResizeObserver(() => {
            if (host.current && host.current.offsetWidth > 0) fit.fit()
        })
        ro.observe(host.current!)

        return () => {
            ro.disconnect()
            input.dispose()
            resize.dispose()
            offData()
            offExit()
            offFocus()
            offReader()
            term.dispose()
        }
    }, [id])

    useEffect(() => {
        const term = termRef.current
        if (!term || term.options.fontSize === fontSize) return
        term.options.fontSize = fontSize
        if (host.current && host.current.offsetWidth > 0) {
            requestAnimationFrame(() => fitRef.current?.fit())
        }
    }, [fontSize])

    useEffect(() => {
        if (visible) {
            requestAnimationFrame(() => {
                fitRef.current?.fit()
                if (focused) termRef.current?.focus()
            })
        }
    }, [visible, focused])

    return <div className="term-host" ref={host} onMouseDown={onFocus}
                style={{...style, display: visible ? 'block' : 'none'}}/>
}

export function closeSession(id: string) {
    return TermClose(id).catch(() => {})
}
