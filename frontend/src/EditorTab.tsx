import {CSSProperties, useCallback, useEffect, useRef, useState} from 'react'
import {basicSetup} from 'codemirror'
import {Compartment, EditorState, Extension} from '@codemirror/state'
import {EditorView, keymap} from '@codemirror/view'
import {indentLess, indentMore, indentWithTab, redo, selectAll, toggleComment, undo} from '@codemirror/commands'
import {gotoLine, openSearchPanel} from '@codemirror/search'
import {StreamLanguage} from '@codemirror/language'
import {oneDark} from '@codemirror/theme-one-dark'
import {javascript} from '@codemirror/lang-javascript'
import {json} from '@codemirror/lang-json'
import {python} from '@codemirror/lang-python'
import {yaml} from '@codemirror/lang-yaml'
import {markdown} from '@codemirror/lang-markdown'
import {html} from '@codemirror/lang-html'
import {css} from '@codemirror/lang-css'
import {xml} from '@codemirror/lang-xml'
import {cpp} from '@codemirror/lang-cpp'
import {go} from '@codemirror/lang-go'
import {rust} from '@codemirror/lang-rust'
import {sql} from '@codemirror/lang-sql'
import {shell} from '@codemirror/legacy-modes/mode/shell'
import {nginx} from '@codemirror/legacy-modes/mode/nginx'
import {properties} from '@codemirror/legacy-modes/mode/properties'
import {toml} from '@codemirror/legacy-modes/mode/toml'
import {dockerFile} from '@codemirror/legacy-modes/mode/dockerfile'
import {lua} from '@codemirror/legacy-modes/mode/lua'
import {apiFor, TextFile} from './fileApi'
import {baseName} from './fspath'
import {useI18n} from './i18n'
import {Modal, Row} from './Dialogs'
import {Ask, permissionDenied, withSudo} from './sudoflow'

// Picks syntax highlighting from the file name.
function languageFor(path: string): Extension {
    const name = baseName(path).toLowerCase()
    const ext = name.includes('.') ? name.split('.').pop()! : ''
    if (name === 'dockerfile' || name.startsWith('dockerfile.')) return StreamLanguage.define(dockerFile)
    if (name.includes('nginx') && (ext === 'conf' || ext === '')) return StreamLanguage.define(nginx)
    if (['.bashrc', '.profile', '.zshrc', '.bash_profile'].includes(name)) return StreamLanguage.define(shell)
    switch (ext) {
        case 'js': case 'mjs': case 'cjs': case 'jsx': return javascript({jsx: true})
        case 'ts': case 'tsx': return javascript({jsx: true, typescript: true})
        case 'json': return json()
        case 'py': return python()
        case 'yml': case 'yaml': return yaml()
        case 'md': return markdown()
        case 'html': case 'htm': return html()
        case 'css': return css()
        case 'xml': case 'svg': case 'dts': return xml()
        case 'c': case 'h': case 'cpp': case 'cc': case 'hpp': return cpp()
        case 'go': return go()
        case 'rs': return rust()
        case 'sql': return sql()
        case 'sh': case 'bash': case 'zsh': return StreamLanguage.define(shell)
        case 'toml': return StreamLanguage.define(toml)
        case 'lua': return StreamLanguage.define(lua)
        case 'ini': case 'conf': case 'cfg': case 'properties': case 'env': return StreamLanguage.define(properties)
    }
    return []
}

export type EditorAction =
    | 'save' | 'undo' | 'redo' | 'cut' | 'copy' | 'paste' | 'selectAll'
    | 'find' | 'gotoLine' | 'comment' | 'indent' | 'outdent' | 'wrap'

type Props = {
    tabId: string
    sessionId: string
    path: string
    sudo?: boolean // opened with "Open with sudo"
    visible: boolean
    focused: boolean
    theme: 'dark' | 'light'
    style?: CSSProperties
    onFocus?: () => void
    onRegisterActions?: (tabId: string, handler: ((a: EditorAction) => void) | null) => void
    onDirty: (tabId: string, dirty: boolean) => void
}

const lightEditorTheme = EditorView.theme({
    '&': {backgroundColor: '#ffffff', color: '#1f2328'},
    '.cm-gutters': {backgroundColor: '#f6f8fa', color: '#6e7781', borderRight: '1px solid #d0d7de'},
    '.cm-activeLineGutter': {backgroundColor: '#eaeef2'},
    '.cm-activeLine': {backgroundColor: '#f6f8fa'},
}, {dark: false})

// Built-in editor for a remote text file. Ctrl+S saves straight to the server;
// if someone changed the server copy meanwhile, it asks before overwriting.
export default function EditorTab({tabId, sessionId, path, sudo = false, visible, focused, theme, style, onFocus, onRegisterActions, onDirty}: Props) {
    const {t} = useI18n()
    const host = useRef<HTMLDivElement>(null)
    const view = useRef<EditorView | null>(null)
    const wrapComp = useRef(new Compartment())
    const themeComp = useRef(new Compartment())
    const themeRef = useRef(theme)
    themeRef.current = theme
    const file = useRef<TextFile | null>(null)
    const savedText = useRef('')
    const [info, setInfo] = useState<TextFile | null>(null)
    const [error, setError] = useState('')
    const [status, setStatus] = useState('')
    const [conflict, setConflict] = useState(false)
    const [dirty, setDirty] = useState(false)
    const [wrap, setWrap] = useState(false)
    const wrapRef = useRef(wrap)
    wrapRef.current = wrap
    // Sudo: once on, reads and saves go through sudo. The password is kept
    // only in memory while this tab is open (never stored, never logged).
    const sudoOn = useRef(sudo)
    const [asRoot, setAsRoot] = useState(sudo)
    const sudoPw = useRef('')
    const [offerSudo, setOfferSudo] = useState(false)
    const [pwPrompt, setPwPrompt] = useState<{ reason: 'required' | 'wrong', done: (pw: string | null) => void } | null>(null)
    const askPw: Ask = reason => new Promise(done => setPwPrompt({reason, done}))
    const answerPw = (pw: string | null) => { pwPrompt?.done(pw); setPwPrompt(null) }

    const markDirty = useCallback((d: boolean) => {
        setDirty(d)
        onDirty(tabId, d)
    }, [tabId, onDirty])

    const save = useCallback(async (force = false) => {
        if (!view.current || !file.current) return
        const content = view.current.state.doc.toString()
        setStatus('Saving…')
        try {
            const api = apiFor(sessionId)
            const next = {...file.current, content} as TextFile
            let tf: TextFile
            if (sudoOn.current && api.writeTextSudo) {
                const r = await withSudo(sudoPw.current, pw => api.writeTextSudo!(next, force, pw), askPw)
                if (!r) { setStatus(''); return }
                sudoPw.current = r.password
                tf = r.value
            } else {
                tf = await api.writeText(next, force)
            }
            file.current = tf
            savedText.current = content
            setInfo(tf)
            setConflict(false)
            markDirty(view.current.state.doc.toString() !== content)
            setStatus('Saved ' + new Date().toLocaleTimeString())
        } catch (e) {
            const msg = String(e)
            if (msg.startsWith('conflict')) {
                setConflict(true)
                setStatus('')
            } else if (!sudoOn.current && permissionDenied(msg) && apiFor(sessionId).writeTextSudo) {
                setOfferSudo(true)
                setStatus('')
            } else {
                setStatus('')
                setError(msg)
            }
        }
    }, [sessionId, markDirty])

    const load = useCallback(async () => {
        try {
            const api = apiFor(sessionId)
            let tf: TextFile
            if (sudoOn.current && api.readTextSudo) {
                const r = await withSudo(sudoPw.current, pw => api.readTextSudo!(path, pw), askPw)
                if (!r) { setError(t('ed.sudoCancelled')); return }
                sudoPw.current = r.password
                tf = r.value
            } else {
                tf = await api.readText(path)
            }
            file.current = tf
            savedText.current = tf.content
            setInfo(tf)
            setError('')
            setConflict(false)
            markDirty(false)
            const state = EditorState.create({
                doc: tf.content,
                extensions: [
                    basicSetup,
                    themeComp.current.of(themeRef.current === 'light' ? lightEditorTheme : oneDark),
                    languageFor(path),
                    wrapComp.current.of(wrapRef.current ? EditorView.lineWrapping : []),
                    keymap.of([
                        indentWithTab,
                        {key: 'Mod-s', preventDefault: true, run: () => { save(); return true }},
                    ]),
                    EditorView.updateListener.of(u => {
                        if (u.docChanged) markDirty(u.state.doc.toString() !== savedText.current)
                    }),
                    EditorView.theme({'&': {height: '100%'}, '.cm-scroller': {fontFamily: '"Cascadia Mono", Consolas, "DejaVu Sans Mono", monospace'}}),
                ],
            })
            if (view.current) view.current.setState(state)
            else view.current = new EditorView({state, parent: host.current!})
            view.current.focus()
        } catch (e) {
            setError(String(e))
        }
    }, [sessionId, path, save, markDirty])

    useEffect(() => {
        load()
        return () => { view.current?.destroy(); view.current = null }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [sessionId, path])

    useEffect(() => {
        view.current?.dispatch({effects: themeComp.current.reconfigure(theme === 'light' ? lightEditorTheme : oneDark)})
    }, [theme])

    useEffect(() => { if (visible && focused) requestAnimationFrame(() => view.current?.focus()) }, [visible, focused])

    const reload = () => {
        if (dirty && !confirm('Discard your unsaved changes and load the server copy?')) return
        load()
    }

    const runCmd = (fn: (v: EditorView) => boolean) => {
        const v = view.current
        if (!v) return
        v.focus()
        fn(v)
    }

    const copySel = async () => {
        const v = view.current
        if (!v) return
        const {from, to} = v.state.selection.main
        if (from === to) return
        await navigator.clipboard.writeText(v.state.sliceDoc(from, to)).catch(() => {})
        v.focus()
    }

    const cutSel = async () => {
        const v = view.current
        if (!v) return
        const {from, to} = v.state.selection.main
        if (from === to) return
        await navigator.clipboard.writeText(v.state.sliceDoc(from, to)).catch(() => {})
        v.dispatch({changes: {from, to, insert: ''}})
        v.focus()
    }

    const pasteClip = async () => {
        const v = view.current
        if (!v) return
        const text = await navigator.clipboard.readText().catch(() => '')
        if (!text) return
        const {from, to} = v.state.selection.main
        v.dispatch({changes: {from, to, insert: text}, selection: {anchor: from + text.length}})
        v.focus()
    }

    const toggleWrap = () => {
        const next = !wrapRef.current
        setWrap(next)
        view.current?.dispatch({effects: wrapComp.current.reconfigure(next ? EditorView.lineWrapping : [])})
        view.current?.focus()
    }

    const actionRef = useRef<(a: EditorAction) => void>(() => {})
    actionRef.current = (a: EditorAction) => {
        switch (a) {
            case 'save': save(); break
            case 'undo': runCmd(undo); break
            case 'redo': runCmd(redo); break
            case 'cut': cutSel(); break
            case 'copy': copySel(); break
            case 'paste': pasteClip(); break
            case 'selectAll': runCmd(selectAll); break
            case 'find': runCmd(openSearchPanel); break
            case 'gotoLine': runCmd(gotoLine); break
            case 'comment': runCmd(toggleComment); break
            case 'indent': runCmd(indentMore); break
            case 'outdent': runCmd(indentLess); break
            case 'wrap': toggleWrap(); break
        }
    }

    useEffect(() => {
        if (!onRegisterActions) return
        onRegisterActions(tabId, a => actionRef.current(a))
        return () => onRegisterActions(tabId, null)
    }, [tabId, onRegisterActions])

    return (
        <div className="editor" onMouseDown={onFocus} style={{...style, display: visible ? 'flex' : 'none'}}>
            <div className="editor-toolbar">
                <button onClick={() => save()} disabled={!dirty} title="Ctrl+S">{t('ed.save')}</button>
                <span className="sep"/>
                <button onClick={() => runCmd(undo)} title="Ctrl+Z">{t('ed.undo')}</button>
                <button onClick={() => runCmd(redo)} title="Ctrl+Y">{t('ed.redo')}</button>
                <span className="sep"/>
                <button onClick={cutSel} title="Ctrl+X">{t('ed.cut')}</button>
                <button onClick={copySel} title="Ctrl+C">{t('ed.copy')}</button>
                <button onClick={pasteClip} title="Ctrl+V">{t('ed.paste')}</button>
                <button onClick={() => runCmd(selectAll)} title="Ctrl+A">{t('ed.selectAll')}</button>
                <span className="sep"/>
                <button onClick={() => runCmd(openSearchPanel)} title="Ctrl+F">{t('ed.findReplace')}</button>
                <button onClick={() => runCmd(gotoLine)} title="Alt+G">{t('ed.gotoLine')}</button>
                <span className="sep"/>
                <button onClick={() => runCmd(toggleComment)} title="Ctrl+/">{t('ed.comment')}</button>
                <button onClick={() => runCmd(indentLess)} title="Shift+Tab">{t('ed.outdent')}</button>
                <button onClick={() => runCmd(indentMore)} title="Tab">{t('ed.indent')}</button>
                <button className={wrap ? 'on' : ''} onClick={toggleWrap}>{t('ed.wordWrap')}</button>
            </div>
            {offerSudo && (
                <div className="editor-bar warn">
                    {t('ed.permissionDenied')}
                    <button onClick={() => { setOfferSudo(false); sudoOn.current = true; setAsRoot(true); save() }}>{t('ed.saveSudo')}</button>
                    <button onClick={() => setOfferSudo(false)}>{t('llm.cancel')}</button>
                </div>
            )}
            {pwPrompt && <SudoPrompt reason={pwPrompt.reason} onAnswer={answerPw}/>}
            {conflict && (
                <div className="editor-bar warn">
                    {t('ed.conflict')}
                    <button onClick={() => save(true)}>{t('ed.overwrite')}</button>
                    <button onClick={reload}>{t('ed.loadServer')}</button>
                    <button onClick={() => setConflict(false)}>{t('llm.cancel')}</button>
                </div>
            )}
            {error && (
                <div className="editor-bar error">
                    {error}
                    <button onClick={() => { setError(''); if (!info) load() }}>{info ? 'Dismiss' : 'Retry'}</button>
                </div>
            )}
            <div className="editor-host" ref={host}/>
            <div className="editor-status">
                {asRoot && <span className="sudo-badge" title={t('ed.sudoTip')}>sudo</span>}
                <span className="path" title={path}>{path}</span>
                <span>{status || (dirty ? t('ed.modified') : t('ed.noChanges'))}</span>
                {info && <span>{info.crlf ? 'CRLF' : 'LF'}</span>}
                {info && <span>UTF-8{info.bom ? ' BOM' : ''}</span>}
                <button onClick={reload} title={t('ed.reloadTip')}>⟳</button>
                <button onClick={() => save()} disabled={!dirty}>{t('ed.save')}</button>
            </div>
        </div>
    )
}

// Asks for the sudo password. It goes to the server for this file only.
function SudoPrompt({reason, onAnswer}: { reason: 'required' | 'wrong', onAnswer: (pw: string | null) => void }) {
    const {t} = useI18n()
    const [pw, setPw] = useState('')
    return (
        <Modal title={t('ed.sudoTitle')} onClose={() => onAnswer(null)}>
            <form className="form" onSubmit={e => { e.preventDefault(); onAnswer(pw) }}>
                <div className="hint">{t('ed.sudoHint')}</div>
                <Row label={t('ed.sudoPassword')}>
                    <input type="password" autoFocus value={pw} onChange={e => setPw(e.target.value)}/>
                </Row>
                {reason === 'wrong' && <div className="form-error">{t('ed.sudoWrong')}</div>}
                <div className="buttons">
                    <button type="button" onClick={() => onAnswer(null)}>{t('llm.cancel')}</button>
                    <button type="submit" className="primary" disabled={!pw}>OK</button>
                </div>
            </form>
        </Modal>
    )
}
