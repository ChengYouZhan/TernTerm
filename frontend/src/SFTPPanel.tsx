import {useCallback, useEffect, useRef, useState} from 'react'
import {
    RevealPath, SFTPCancelTransfer, SFTPClearFinished, SFTPDownloadPick, SFTPEditExternal, SFTPExternalEdits,
    SFTPHome, SFTPList, SFTPMkdir, SFTPRemove, SFTPRename, SFTPResolveExternal, SFTPStopExternal, SFTPTransfers,
    SFTPUploadPick,
} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {sftpfs} from '../wailsjs/go/models'

type Props = {
    sessionId: string
    title: string
    visible: boolean
    // Open a remote file in the built-in editor tab.
    onEdit: (sessionId: string, path: string) => void
}

// Extensions that are never text: double-click downloads them instead of editing.
const BINARY_EXT = new Set(('png jpg jpeg gif bmp ico webp zip gz tgz tar xz bz2 7z rar zst exe dll so a o bin img iso ' +
    'pdf mp3 mp4 mkv mov avi wav deb rpm apk jar class pyc woff woff2 ttf otf sqlite db').split(' '))

export function looksText(e: sftpfs.Entry): boolean {
    const ext = e.name.includes('.') ? e.name.split('.').pop()!.toLowerCase() : ''
    return !BINARY_EXT.has(ext) && e.size <= 5 * 1024 * 1024
}

const EDIT_STATE: Record<string, string> = {
    watching: 'editing', uploading: 'uploading…', synced: 'saved to server', conflict: 'conflict', error: 'error',
}

type Menu = { x: number, y: number, entry: sftpfs.Entry } | null

function parent(p: string): string {
    if (p === '/' || p === '') return '/'
    const trimmed = p.replace(/\/+$/, '')
    const i = trimmed.lastIndexOf('/')
    return i <= 0 ? '/' : trimmed.slice(0, i)
}

function join(dir: string, name: string): string {
    return dir.endsWith('/') ? dir + name : dir + '/' + name
}

export function fmtSize(n: number): string {
    if (n < 1024) return n + ' B'
    const u = ['KB', 'MB', 'GB', 'TB']
    let v = n / 1024, i = 0
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++ }
    return v.toFixed(v < 10 ? 1 : 0) + ' ' + u[i]
}

function fmtTime(sec: number): string {
    const d = new Date(sec * 1000)
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// Remote file browser for one SSH session. Files dropped from the OS onto
// it are uploaded to the current folder (see App's OnFileDrop handler,
// which reads data-sftp-session / data-sftp-cwd).
export default function SFTPPanel({sessionId, title, visible, onEdit}: Props) {
    const [cwd, setCwd] = useState('')
    const [pathInput, setPathInput] = useState('')
    const [entries, setEntries] = useState<sftpfs.Entry[]>([])
    const [selected, setSelected] = useState<Set<string>>(new Set())
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')
    const [menu, setMenu] = useState<Menu>(null)
    const [transfers, setTransfers] = useState<sftpfs.Transfer[]>([])
    const [edits, setEdits] = useState<sftpfs.ExternalEdit[]>([])
    const lastClick = useRef<string | null>(null)

    const load = useCallback(async (dir: string) => {
        setLoading(true)
        try {
            const list = await SFTPList(sessionId, dir)
            setEntries(list ?? [])
            setCwd(dir)
            setPathInput(dir)
            setSelected(new Set())
            setError('')
        } catch (e) {
            setError(String(e))
            setPathInput(dir)
        } finally {
            setLoading(false)
        }
    }, [sessionId])

    // First open: start in the remote home folder.
    useEffect(() => {
        SFTPHome(sessionId).then(load).catch(e => setError(String(e)))
    }, [sessionId, load])

    // Transfer progress for this session; refresh the listing when an upload lands.
    const cwdRef = useRef(cwd)
    cwdRef.current = cwd
    useEffect(() => {
        SFTPTransfers().then(list => setTransfers((list ?? []).filter(t => t.sessionId === sessionId)))
        return EventsOn('transfer:update', (t: sftpfs.Transfer) => {
            if (t.sessionId !== sessionId) return
            setTransfers(prev => {
                const i = prev.findIndex(x => x.id === t.id)
                if (i < 0) return [...prev, t]
                const next = prev.slice()
                next[i] = t
                return next
            })
            if (t.direction === 'upload' && t.state === 'done' && parent(t.dst) === cwdRef.current) {
                load(cwdRef.current)
            }
        })
    }, [sessionId, load])

    // Files open in an external program, synced back on every save.
    useEffect(() => {
        SFTPExternalEdits().then(list => setEdits((list ?? []).filter(e => e.sessionId === sessionId)))
        return EventsOn('edit:update', (e: sftpfs.ExternalEdit) => {
            if (e.sessionId !== sessionId) return
            setEdits(prev => {
                const rest = prev.filter(x => x.id !== e.id)
                return e.state === 'stopped' ? rest : [...rest, e].sort((a, b) => a.id.localeCompare(b.id))
            })
        })
    }, [sessionId])

    useEffect(() => {
        if (!menu) return
        const close = () => setMenu(null)
        window.addEventListener('click', close)
        window.addEventListener('blur', close)
        return () => { window.removeEventListener('click', close); window.removeEventListener('blur', close) }
    }, [menu])

    const run = async (f: () => Promise<unknown>) => {
        try {
            await f()
        } catch (e) {
            setError(String(e))
        }
    }

    // Double-click: folders open, text files go to the built-in editor,
    // everything else is downloaded.
    const open = (e: sftpfs.Entry) => {
        if (e.isDir) load(e.path)
        else if (looksText(e)) onEdit(sessionId, e.path)
        else run(() => SFTPDownloadPick(sessionId, [e.path]))
    }

    const editExternal = (p: string) => run(() => SFTPEditExternal(sessionId, p))

    const click = (e: sftpfs.Entry, ev: React.MouseEvent) => {
        const next = new Set(ev.ctrlKey || ev.metaKey ? selected : [])
        if (ev.shiftKey && lastClick.current) {
            const a = entries.findIndex(x => x.path === lastClick.current)
            const b = entries.findIndex(x => x.path === e.path)
            for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(entries[i].path)
        } else if (next.has(e.path) && (ev.ctrlKey || ev.metaKey)) {
            next.delete(e.path)
        } else {
            next.add(e.path)
        }
        lastClick.current = e.path
        setSelected(next)
    }

    const selectedPaths = () => selected.size ? [...selected] : []

    const mkdir = () => {
        const name = prompt('New folder name')
        if (name) run(async () => { await SFTPMkdir(sessionId, join(cwd, name)); await load(cwd) })
    }

    const rename = (e: sftpfs.Entry) => {
        const name = prompt('Rename to', e.name)
        if (name && name !== e.name) run(async () => { await SFTPRename(sessionId, e.path, join(parent(e.path), name)); await load(cwd) })
    }

    const remove = (paths: string[]) => {
        if (!paths.length) return
        const what = paths.length === 1 ? `"${paths[0]}"` : `${paths.length} items`
        if (!confirm(`Delete ${what} on the server? Folders are deleted with everything inside. This cannot be undone.`)) return
        run(async () => {
            for (const p of paths) await SFTPRemove(sessionId, p)
            await load(cwd)
        })
    }

    const active = transfers.filter(t => t.state === 'queued' || t.state === 'running')
    const finished = transfers.filter(t => !(t.state === 'queued' || t.state === 'running'))

    return (
        <div className="sftp" style={{display: visible ? 'flex' : 'none'}}
             data-sftp-session={sessionId} data-sftp-cwd={cwd}>
            <div className="sftp-title" title={title}>{title}</div>
            <div className="sftp-toolbar">
                <button title="Up" onClick={() => load(parent(cwd))}>↑</button>
                <button title="Home" onClick={() => SFTPHome(sessionId).then(load)}>⌂</button>
                <button title="Refresh" onClick={() => load(cwd)}>⟳</button>
                <button title="New folder" onClick={mkdir}>+📁</button>
                <button title="Upload files" onClick={() => run(() => SFTPUploadPick(sessionId, cwd))}>⇧</button>
                <button title="Download selected" disabled={!selected.size}
                        onClick={() => run(() => SFTPDownloadPick(sessionId, selectedPaths()))}>⇩</button>
                <button title="Delete selected" disabled={!selected.size} onClick={() => remove(selectedPaths())}>🗑</button>
            </div>
            <form onSubmit={e => { e.preventDefault(); load(pathInput.trim() || '/') }}>
                <input className="sftp-path" value={pathInput} onChange={e => setPathInput(e.target.value)} spellCheck={false}/>
            </form>
            {error && <div className="sftp-error" onClick={() => setError('')}>{error}</div>}
            <div className={'sftp-list' + (loading ? ' loading' : '')}
                 onContextMenu={e => e.preventDefault()}>
                {entries.length === 0 && !loading && !error && <div className="empty">Empty folder</div>}
                {entries.map(e => (
                    <div key={e.path}
                         className={'sftp-row' + (selected.has(e.path) ? ' selected' : '')}
                         title={`${e.mode}  ${fmtTime(e.modTime)}${e.isLink ? '  (link)' : ''}`}
                         onClick={ev => click(e, ev)}
                         onDoubleClick={() => open(e)}
                         onContextMenu={ev => {
                             ev.preventDefault()
                             if (!selected.has(e.path)) setSelected(new Set([e.path]))
                             setMenu({x: ev.clientX, y: ev.clientY, entry: e})
                         }}>
                        <span className={'icon ' + (e.isDir ? 'dir' : 'file')}>{e.isDir ? '▸' : '·'}</span>
                        <span className="name">{e.name}{e.isLink && <span className="link">↪</span>}</span>
                        <span className="size">{e.isDir ? '' : fmtSize(e.size)}</span>
                    </div>
                ))}
            </div>
            <div className="sftp-hint">Drop files here to upload</div>

            {edits.length > 0 && (
                <div className="xfers">
                    <div className="xfers-head"><span>Editing in external app</span></div>
                    {edits.map(e => (
                        <div key={e.id} className={'xfer edit-' + e.state} title={e.error || e.localPath}>
                            <div className="xfer-line">
                                <span className="name">{e.remotePath.split('/').pop()}</span>
                                <span className="pct">{EDIT_STATE[e.state] ?? e.state}</span>
                                <button className="close" title="Stop syncing (closes nothing in your editor)"
                                        onClick={() => SFTPStopExternal(e.id)}>×</button>
                            </div>
                            {e.state === 'conflict' && (
                                <div className="edit-actions">
                                    Server copy changed.
                                    <button onClick={() => run(() => SFTPResolveExternal(e.id, 'overwrite'))}>Overwrite server</button>
                                    <button onClick={() => run(() => SFTPResolveExternal(e.id, 'reload'))}>Load server copy</button>
                                </div>
                            )}
                            {e.state === 'error' && <div className="edit-actions err">{e.error}</div>}
                        </div>
                    ))}
                </div>
            )}

            {(active.length > 0 || finished.length > 0) && (
                <div className="xfers">
                    <div className="xfers-head">
                        <span>Transfers</span>
                        {finished.length > 0 && <button onClick={() => {
                            SFTPClearFinished()
                            setTransfers(active)
                        }}>Clear done</button>}
                    </div>
                    {transfers.slice(-8).map(t => {
                        const pct = t.total > 0 ? Math.min(100, Math.round(t.bytes * 100 / t.total)) : (t.state === 'done' ? 100 : 0)
                        return (
                            <div key={t.id} className={'xfer ' + t.state} title={t.error || `${t.src} → ${t.dst}`}>
                                <div className="xfer-line">
                                    <span className="dir">{t.direction === 'upload' ? '⇧' : '⇩'}</span>
                                    <span className="name">{t.name}</span>
                                    <span className="engine">{t.engine}</span>
                                    <span className="pct">{t.state === 'running' || t.state === 'queued' ? pct + '%' : t.state}</span>
                                    {(t.state === 'running' || t.state === 'queued') &&
                                        <button className="close" title="Cancel" onClick={() => SFTPCancelTransfer(t.id)}>×</button>}
                                    {t.state === 'done' && t.direction === 'download' &&
                                        <button className="close" title="Show in folder" onClick={() => RevealPath(t.dst)}>↗</button>}
                                </div>
                                <div className="bar"><div style={{width: pct + '%'}}/></div>
                            </div>
                        )
                    })}
                </div>
            )}

            {menu && (
                <div className="menu" style={{left: menu.x, top: menu.y}}>
                    {menu.entry.isDir && <div onClick={() => load(menu.entry.path)}>Open</div>}
                    {!menu.entry.isDir && <div onClick={() => onEdit(sessionId, menu.entry.path)}>Edit</div>}
                    {!menu.entry.isDir && <div onClick={() => editExternal(menu.entry.path)}>Edit in external app</div>}
                    {!menu.entry.isDir && <div className="sep"/>}
                    <div onClick={() => run(() => SFTPDownloadPick(sessionId, selectedPaths().length ? selectedPaths() : [menu.entry.path]))}>Download…</div>
                    <div onClick={() => rename(menu.entry)}>Rename…</div>
                    <div onClick={() => navigator.clipboard.writeText(menu.entry.path)}>Copy path</div>
                    <div className="danger" onClick={() => remove(selectedPaths().length ? selectedPaths() : [menu.entry.path])}>Delete…</div>
                </div>
            )}
        </div>
    )
}
