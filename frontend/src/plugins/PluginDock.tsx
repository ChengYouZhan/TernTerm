// The plugin host: runs every enabled plugin in a sandboxed iframe inside the
// right-hand dock and answers its `fx` calls (see sdk.ts), checking the
// permissions the user granted. Iframes stay mounted while the dock is
// hidden so plugins (e.g. a recorder) keep working in the background.
//
// Security model:
//   - sandbox="allow-scripts" without allow-same-origin: the plugin gets an
//     opaque origin, so it cannot touch the app's window, bindings or storage;
//   - a CSP meta tag blocks all network access (no fetch/XHR/WebSocket, no
//     remote scripts or images);
//   - every message is matched to its iframe by event.source, never by
//     anything the plugin says about itself.
import {ReactNode, useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {
    LLMCancel, LLMChat, LLMSettings, LoadPlugin, PluginSaveFile, PluginStorageGet, PluginStorageSet, TermWrite,
} from '../../wailsjs/go/main/App'
import {EventsOn} from '../../wailsjs/runtime/runtime'
import {plugin} from '../../wailsjs/go/models'
import {BASE_CSS, SDK_SOURCE} from './sdk'
import {focusTerminal, onTerminalInput, readTerminal} from './bus'
import {useI18n} from '../i18n'

export type Session = { id: string, kind: string, title: string, exited: boolean }

type Props = {
    plugins: plugin.Info[]          // enabled plugins
    pluginsEnabled?: boolean
    topSlot?: ReactNode
    sessions: Session[]             // terminal tabs
    activeId: string | null         // active terminal tab (null if none)
    visible: boolean
    fontSize: number
    lang: string
    theme: 'dark' | 'light'
    width: number
    onResize: (width: number) => void
    onResizeEnd: (width: number) => void
    onResetWidth: () => void
    onWheelZoom: (delta: number) => void
    onHide: () => void
    onOpenLLMSettings: () => void
    onOpenPluginSettings: () => void
    notify: (text: string) => void
}

// Which permission each call needs (null = always allowed).
const NEEDS: Record<string, string | null> = {
    'terminal.list': 'terminal.read',
    'terminal.active': 'terminal.read',
    'terminal.read': 'terminal.read',
    'terminal.write': 'terminal.write',
    'llm.chat': 'llm',
    'llm.cancel': 'llm',
    'llm.settings': 'llm',
    'storage.all': 'storage',
    'storage.set': 'storage',
    'clipboard.write': 'clipboard',
    'files.save': 'files.save',
    'ui.notify': null,
    'ui.openLLMSettings': null,
    'ui.focusTerminal': null,
    'ui.wheelZoom': null,
}

function b64ToBytes(b64: string): Uint8Array {
    const bin = atob(b64)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out
}

function inlineScript(src: string) {
    return src.replace(/<\/script/gi, '<\\/script')
}

function buildDoc(b: plugin.Bundle, lang: string, theme: 'dark' | 'light'): string {
    const info = JSON.stringify({id: b.id, name: b.name, version: b.version, permissions: b.granted, lang, theme})
        .replace(/</g, '\\u003c')
    const csp = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:"
    return `<!doctype html><html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${csp}">
<style>${BASE_CSS}</style><style>${(b.css ?? '').replace(/<\/style/gi, '<\\/style')}</style>
<script>window.__FX_PLUGIN__ = ${info}</script>
<script>${inlineScript(SDK_SOURCE)}</script>
</head><body><script>${inlineScript(b.script)}</script></body></html>`
}

export default function PluginDock({
    plugins, pluginsEnabled = true, topSlot, sessions, activeId, visible, fontSize, lang, theme, width, onResize, onResizeEnd, onResetWidth,
    onWheelZoom, onHide, onOpenLLMSettings, onOpenPluginSettings, notify,
}: Props) {
    const {t} = useI18n()
    const [bundles, setBundles] = useState<Record<string, plugin.Bundle | string>>({}) // id -> bundle or error
    const [shown, setShown] = useState<string | null>(null)
    const [generation, setGeneration] = useState<Record<string, number>>({}) // bump to reload an iframe
    const frames = useRef(new Map<string, HTMLIFrameElement>())
    const chats = useRef(new Map<string, { pid: string, key: string }>()) // LLM reqID -> owner
    const chatSeq = useRef(0)

    // Latest values for the long-lived message handler.
    const live = useRef({plugins, sessions, activeId, notify, onOpenLLMSettings, onWheelZoom, visible, shown, fontSize, lang, theme})
    live.current = {plugins, sessions, activeId, notify, onOpenLLMSettings, onWheelZoom, visible, shown, fontSize, lang, theme}

    const enabledKey = plugins.map(p => `${p.id}@${p.version}:${p.granted.join(',')}`).join('|')

    // Load (or reload) the files of every enabled plugin.
    useEffect(() => {
        let stop = false
        Promise.all(plugins.map(p => LoadPlugin(p.id).then(b => [p.id, b] as const, e => [p.id, String(e)] as const)))
            .then(list => { if (!stop) setBundles(Object.fromEntries(list)) })
        return () => { stop = true }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [enabledKey])

    useEffect(() => {
        if (plugins.length && (!shown || !plugins.some(p => p.id === shown))) setShown(plugins[0].id)
    }, [plugins, shown])

    const has = (pid: string, perm: string) =>
        live.current.plugins.find(p => p.id === pid)?.granted.includes(perm) ?? false

    const post = useCallback((pid: string, msg: unknown) => {
        frames.current.get(pid)?.contentWindow?.postMessage(msg, '*')
    }, [])

    const broadcast = useCallback((perm: string, name: string, data: unknown) => {
        for (const p of live.current.plugins) {
            if (p.granted.includes(perm)) post(p.id, {fx: 'event', name, data})
        }
    }, [post])

    const sessionInfo = (s: Session) => ({id: s.id, kind: s.kind, title: s.title, active: s.id === live.current.activeId})

    const cancelChats = useCallback((pid: string) => {
        for (const [req, c] of chats.current) {
            if (c.pid === pid) {
                LLMCancel(req)
                chats.current.delete(req)
            }
        }
    }, [])

    // Answer fx calls.
    useEffect(() => {
        const handle = async (pid: string, method: string, args: unknown[]): Promise<unknown> => {
            if (!(method in NEEDS)) throw new Error(`unknown method ${method}`)
            const need = NEEDS[method]
            if (need && !has(pid, need)) throw new Error(`permission "${need}" not granted`)
            const L = live.current
            switch (method) {
                case 'terminal.list':
                    return L.sessions.filter(s => !s.exited).map(sessionInfo)
                case 'terminal.active': {
                    const s = L.sessions.find(x => x.id === L.activeId)
                    return s ? sessionInfo(s) : null
                }
                case 'terminal.read': {
                    const [id, opts] = args as [string, { from?: number, maxLines?: number } | undefined]
                    const max = Math.max(0, Math.min(5000, Number(opts?.maxLines ?? 200) || 0))
                    const from = typeof opts?.from === 'number' ? opts.from : undefined
                    const r = readTerminal(String(id), from, max)
                    if (!r) throw new Error('no such terminal')
                    return r
                }
                case 'terminal.write': {
                    const [id, text] = args as [string, string]
                    const s = L.sessions.find(x => x.id === id && !x.exited)
                    if (!s) throw new Error('no such terminal')
                    const t = String(text)
                    if (t.length > 64 * 1024) throw new Error('text too long')
                    await TermWrite(id, t)
                    return true
                }
                case 'llm.chat': {
                    const [key, req] = args as [string, any]
                    const messages = (Array.isArray(req?.messages) ? req.messages : []).map((m: any) => ({
                        role: ['system', 'user', 'assistant'].includes(m?.role) ? m.role : 'user',
                        content: String(m?.content ?? ''),
                    }))
                    const reqID = `${pid}:${++chatSeq.current}`
                    chats.current.set(reqID, {pid, key: String(key)})
                    try {
                        await LLMChat(pid, reqID, {
                            messages,
                            json: !!req?.json,
                            temperature: typeof req?.temperature === 'number' ? req.temperature : undefined,
                            maxTokens: typeof req?.maxTokens === 'number' ? req.maxTokens : 0,
                            think: typeof req?.think === 'string' ? req.think : '',
                        } as any)
                    } catch (e) {
                        chats.current.delete(reqID)
                        throw e
                    }
                    return true
                }
                case 'llm.cancel':
                    for (const [req, c] of chats.current) {
                        if (c.pid === pid && c.key === String(args[0])) LLMCancel(req)
                    }
                    return true
                case 'llm.settings': {
                    const s = await LLMSettings()
                    return {baseUrl: s.baseUrl, model: s.model, think: s.think || ''}
                }
                case 'storage.all':
                    return await PluginStorageGet(pid)
                case 'storage.set':
                    await PluginStorageSet(pid, String(args[0]), JSON.stringify(args[1] ?? null))
                    return true
                case 'clipboard.write':
                    await navigator.clipboard.writeText(String(args[0]))
                    return true
                case 'files.save':
                    return await PluginSaveFile(pid, String(args[0]), String(args[1]))
                case 'ui.notify': {
                    const name = L.plugins.find(p => p.id === pid)?.name ?? pid
                    L.notify(`${name}: ${String(args[0]).slice(0, 300)}`)
                    return true
                }
                case 'ui.openLLMSettings':
                    L.onOpenLLMSettings()
                    return true
                case 'ui.focusTerminal':
                    if (L.activeId) focusTerminal(L.activeId)
                    return true
                case 'ui.wheelZoom':
                    L.onWheelZoom(Number(args[0]) > 0 ? 1 : -1)
                    return true
            }
        }

        const onMessage = (ev: MessageEvent) => {
            let pid: string | null = null
            for (const [id, f] of frames.current) if (f.contentWindow === ev.source) pid = id
            const m = ev.data
            if (!pid || !m || m.fx !== 'call' || typeof m.method !== 'string') return
            const reply = (ok: boolean, value?: unknown, error?: string) => post(pid!, {fx: 'reply', id: m.id, ok, value, error})
            handle(pid, m.method, Array.isArray(m.args) ? m.args : [])
                .then(v => reply(true, v), e => reply(false, undefined, String(e?.message ?? e)))
        }
        window.addEventListener('message', onMessage)

        const offChunk = EventsOn('llm:chunk', (c: { id: string, delta: string }) => {
            const o = chats.current.get(c.id)
            if (o) post(o.pid, {fx: 'event', name: 'llm.chunk', data: {key: o.key, delta: c.delta}})
        })
        const offDone = EventsOn('llm:done', (d: { id: string, text: string, error?: string }) => {
            const o = chats.current.get(d.id)
            if (!o) return
            chats.current.delete(d.id)
            post(o.pid, {fx: 'event', name: 'llm.done', data: {key: o.key, text: d.text, error: d.error}})
        })
        return () => { window.removeEventListener('message', onMessage); offChunk(); offDone() }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [post])

    // Terminal output: decode per session, batch every 100 ms.
    const sessionIds = sessions.filter(s => !s.exited).map(s => s.id).join(',')
    useEffect(() => {
        const ids = sessionIds ? sessionIds.split(',') : []
        const buf = new Map<string, string>()
        const decoders = new Map<string, TextDecoder>()
        const offs = ids.map(id => EventsOn('term:data:' + id, (b64: string) => {
            let d = decoders.get(id)
            if (!d) decoders.set(id, d = new TextDecoder('utf-8'))
            buf.set(id, (buf.get(id) ?? '') + d.decode(b64ToBytes(b64), {stream: true}))
        }))
        const timer = setInterval(() => {
            for (const [id, data] of buf) broadcast('terminal.read', 'terminal.output', {id, data})
            buf.clear()
        }, 100)
        // Input events carry the cursor row so plugins can line them up with read().
        const offInput = onTerminalInput((id, data) =>
            broadcast('terminal.read', 'terminal.input', {id, data, cursor: readTerminal(id, undefined, 0)?.cursor}))
        return () => { offs.forEach(f => f()); clearInterval(timer); offInput() }
    }, [sessionIds, broadcast])

    // Tell plugins about the active terminal and the session list.
    useEffect(() => {
        const s = sessions.find(x => x.id === activeId)
        broadcast('terminal.read', 'terminal.active', s ? sessionInfo(s) : null)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [activeId, broadcast])
    const sessionsKey = sessions.map(s => `${s.id}:${s.title}:${s.exited}`).join('|')
    useEffect(() => {
        broadcast('terminal.read', 'terminal.sessions', sessions.filter(s => !s.exited).map(sessionInfo))
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [sessionsKey, broadcast])

    // Tell each plugin whether its panel is on screen.
    const sendState = useCallback((pid: string) => {
        post(pid, {fx: 'event', name: 'ui.visibility', data: {visible: live.current.visible && live.current.shown === pid}})
        post(pid, {fx: 'event', name: 'ui.fontSize', data: {fontSize: live.current.fontSize}})
        post(pid, {fx: 'event', name: 'ui.lang', data: {lang: live.current.lang}})
        post(pid, {fx: 'event', name: 'ui.theme', data: {theme: live.current.theme}})
        if (has(pid, 'terminal.read')) {
            const L = live.current
            const s = L.sessions.find(x => x.id === L.activeId)
            post(pid, {fx: 'event', name: 'terminal.sessions', data: L.sessions.filter(x => !x.exited).map(sessionInfo)})
            post(pid, {fx: 'event', name: 'terminal.active', data: s ? sessionInfo(s) : null})
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [post])
    useEffect(() => {
        for (const p of plugins) post(p.id, {fx: 'event', name: 'ui.visibility', data: {visible: visible && shown === p.id}})
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [visible, shown, post])
    useEffect(() => {
        for (const p of plugins) post(p.id, {fx: 'event', name: 'ui.fontSize', data: {fontSize}})
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [fontSize, post])
    useEffect(() => {
        for (const p of plugins) post(p.id, {fx: 'event', name: 'ui.lang', data: {lang}})
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [lang, post])
    useEffect(() => {
        for (const p of plugins) post(p.id, {fx: 'event', name: 'ui.theme', data: {theme}})
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [theme, post])

    const reload = (pid: string) => {
        cancelChats(pid)
        LoadPlugin(pid).then(b => setBundles(x => ({...x, [pid]: b})), e => setBundles(x => ({...x, [pid]: String(e)})))
        setGeneration(g => ({...g, [pid]: (g[pid] ?? 0) + 1}))
    }

    const docs = useMemo(() => Object.fromEntries(
        Object.entries(bundles).map(([id, b]) => [id, typeof b === 'string' ? null : buildDoc(b, live.current.lang, live.current.theme)])), [bundles])

    const startResize = (e: React.MouseEvent) => {
        e.preventDefault()
        const startX = e.clientX
        const startW = width
        let latest = startW
        document.body.classList.add('resizing')
        const onMove = (ev: MouseEvent) => {
            const maxW = Math.max(320, Math.min(1200, window.innerWidth - 320))
            latest = Math.max(240, Math.min(maxW, Math.round(startW + (startX - ev.clientX))))
            onResize(latest)
        }
        const onUp = () => {
            document.body.classList.remove('resizing')
            window.removeEventListener('mousemove', onMove)
            window.removeEventListener('mouseup', onUp)
            onResizeEnd(latest)
        }
        window.addEventListener('mousemove', onMove)
        window.addEventListener('mouseup', onUp)
    }

    return (
        <aside className="dock" style={{display: visible ? 'flex' : 'none', width}}>
            <div className="resize-handle left" title="Drag to resize (double-click to reset)"
                 onMouseDown={startResize} onDoubleClick={onResetWidth}/>
            {topSlot}
            {pluginsEnabled && (
                <>
            <div className="dock-tabs">
                {plugins.map(p => (
                    <button key={p.id} className={'dock-tab' + (p.id === shown ? ' on' : '')} title={p.description}
                            onClick={() => setShown(p.id)}>
                        {p.icon && <span className="dock-icon">{p.icon}</span>}{p.name}
                    </button>
                ))}
                <span className="tabs-spacer"/>
                {shown && plugins.find(p => p.id === shown)?.granted.includes('llm') && (
                    <button className="dock-tool" title={t('plugins.settings')} onClick={onOpenLLMSettings}>⚙</button>
                )}
                {shown && <button className="dock-tool" title={t('plugins.reload')} onClick={() => reload(shown)}>⟳</button>}
                <button className="dock-tool" title={t('plugins.hide')} onClick={onHide}>×</button>
            </div>
            {plugins.length === 0 && (
                <div className="dock-empty">
                    {t('plugins.dockEmpty')}{' '}
                    <button className="link" onClick={onOpenPluginSettings}>{t('plugins.dockEmptyLink')}</button>.
                </div>
            )}
            {plugins.map(p => {
                const b = bundles[p.id]
                if (typeof b === 'string') {
                    return <div key={p.id} className="dock-empty" style={{display: p.id === shown ? 'block' : 'none'}}>{b}</div>
                }
                const doc = docs[p.id]
                if (!doc) return null
                return (
                    <iframe key={p.id + ':' + (generation[p.id] ?? 0)} className="dock-frame" title={p.name}
                            sandbox="allow-scripts" srcDoc={doc} onLoad={() => sendState(p.id)}
                            style={{display: p.id === shown ? 'block' : 'none'}}
                            ref={el => {
                                if (el) frames.current.set(p.id, el)
                                else {
                                    frames.current.delete(p.id)
                                    cancelChats(p.id)
                                }
                            }}/>
                )
            })}
                </>
            )}
        </aside>
    )
}
