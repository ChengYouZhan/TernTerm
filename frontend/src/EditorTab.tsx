import {useCallback, useEffect, useRef, useState} from 'react'
import {basicSetup} from 'codemirror'
import {EditorState, Extension} from '@codemirror/state'
import {EditorView, keymap} from '@codemirror/view'
import {indentWithTab} from '@codemirror/commands'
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
import {SFTPReadText, SFTPWriteText} from '../wailsjs/go/main/App'
import {sftpfs} from '../wailsjs/go/models'

// Picks syntax highlighting from the file name.
function languageFor(path: string): Extension {
    const name = path.split('/').pop()!.toLowerCase()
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

type Props = {
    tabId: string
    sessionId: string
    path: string
    active: boolean
    onDirty: (tabId: string, dirty: boolean) => void
}

// Built-in editor for a remote text file. Ctrl+S saves straight to the server;
// if someone changed the server copy meanwhile, it asks before overwriting.
export default function EditorTab({tabId, sessionId, path, active, onDirty}: Props) {
    const host = useRef<HTMLDivElement>(null)
    const view = useRef<EditorView | null>(null)
    const file = useRef<sftpfs.TextFile | null>(null)
    const savedText = useRef('')
    const [info, setInfo] = useState<sftpfs.TextFile | null>(null)
    const [error, setError] = useState('')
    const [status, setStatus] = useState('')
    const [conflict, setConflict] = useState(false)
    const [dirty, setDirty] = useState(false)

    const markDirty = useCallback((d: boolean) => {
        setDirty(d)
        onDirty(tabId, d)
    }, [tabId, onDirty])

    const save = useCallback(async (force = false) => {
        if (!view.current || !file.current) return
        const content = view.current.state.doc.toString()
        setStatus('Saving…')
        try {
            const tf = await SFTPWriteText(sessionId, {...file.current, content} as sftpfs.TextFile, force)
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
            } else {
                setStatus('')
                setError(msg)
            }
        }
    }, [sessionId, markDirty])

    const load = useCallback(async () => {
        try {
            const tf = await SFTPReadText(sessionId, path)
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
                    oneDark,
                    languageFor(path),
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

    useEffect(() => { if (active) requestAnimationFrame(() => view.current?.focus()) }, [active])

    const reload = () => {
        if (dirty && !confirm('Discard your unsaved changes and load the server copy?')) return
        load()
    }

    return (
        <div className="editor" style={{display: active ? 'flex' : 'none'}}>
            {conflict && (
                <div className="editor-bar warn">
                    The file changed on the server since you opened it.
                    <button onClick={() => save(true)}>Overwrite server copy</button>
                    <button onClick={reload}>Load server copy</button>
                    <button onClick={() => setConflict(false)}>Cancel</button>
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
                <span className="path" title={path}>{path}</span>
                <span>{status || (dirty ? 'Modified — Ctrl+S to save' : 'No changes')}</span>
                {info && <span>{info.crlf ? 'CRLF' : 'LF'}</span>}
                {info && <span>UTF-8{info.bom ? ' BOM' : ''}</span>}
                <button onClick={reload} title="Reload from server">⟳</button>
                <button onClick={() => save()} disabled={!dirty}>Save</button>
            </div>
        </div>
    )
}
