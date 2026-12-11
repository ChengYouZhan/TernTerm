import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {SFTPExternalEdits, SFTPResolveExternal, SFTPStopExternal} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {sftpfs} from '../wailsjs/go/models'
import {fmtBytes, Transfer, TransferList} from './Transfers'
import {apiFor, Entry} from './fileApi'
import {FileIcon, HomeIcon} from './fileIcons'
import {useI18n} from './i18n'
import ContextMenu from './ContextMenu'
import {focusTerminal} from './plugins/bus'
import {cdCommand, cwdProbe, getShell, sameHost, shellFlavor} from './shellstate'
import {joinPath, parentPath} from './fspath'
import {canGoBack, canGoForward, emptyHistory, goBack, goForward, NavHistory, pushHistory} from './fileNav'

type Props = {
    fsId: string // SSH tab ID (SFTP) or "adb:<serial>"
    title: string
    // The terminal tab the folder buttons talk to (none when all are closed).
    terminalId?: string
    visible: boolean
    // Open a file in the built-in editor or image preview tab.
    onEdit: (fsId: string, path: string, sudo?: boolean) => void
    onPreview: (fsId: string, path: string) => void
}

const IMAGE_EXT = new Set(['png', 'jpg', 'jpeg', 'gif', 'bmp', 'ico', 'webp', 'svg'])

export function looksImage(e: Entry): boolean {
    const ext = e.name.includes('.') ? e.name.split('.').pop()!.toLowerCase() : ''
    return IMAGE_EXT.has(ext) && e.size <= 20 * 1024 * 1024
}

// Extensions that are never text: double-click downloads them instead of editing.
const BINARY_EXT = new Set(('png jpg jpeg gif bmp ico webp zip gz tgz tar xz bz2 7z rar zst exe dll so a o bin img iso ' +
    'pdf mp3 mp4 mkv mov avi wav deb rpm apk jar class pyc woff woff2 ttf otf sqlite db').split(' '))

export function looksText(e: Entry): boolean {
    const ext = e.name.includes('.') ? e.name.split('.').pop()!.toLowerCase() : ''
    return !BINARY_EXT.has(ext) && e.size <= 5 * 1024 * 1024
}

const EDIT_STATE: Record<string, string> = {
    watching: 'editing', uploading: 'uploading…', synced: 'saved to server', conflict: 'conflict', error: 'error',
}

type Menu = { x: number, y: number, entry: Entry } | null

export const fmtSize = fmtBytes

function fmtTime(sec: number): string {
    const d = new Date(sec * 1000)
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// Remote file browser for one SSH session or ADB device. Files dropped from
// the OS onto it are uploaded to the current folder (see App's OnFileDrop
// handler, which reads data-fs-id / data-fs-cwd).
export default function FilePanel({fsId, title, terminalId, visible, onEdit, onPreview}: Props) {
    const {t} = useI18n()
    const api = useMemo(() => apiFor(fsId), [fsId])
    const sessionId = fsId
    const [cwd, setCwd] = useState('')
    const [pathInput, setPathInput] = useState('')
    const [entries, setEntries] = useState<Entry[]>([])
    const [selected, setSelected] = useState<Set<string>>(new Set())
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')
    const [menu, setMenu] = useState<Menu>(null)
    const [transfers, setTransfers] = useState<Transfer[]>([])
    const [edits, setEdits] = useState<sftpfs.ExternalEdit[]>([])
    const [sortBy, setSortBy] = useState<'name' | 'size' | 'modTime'>('name')
    const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc')
    const [filter, setFilter] = useState('')
    const [filterDirs, setFilterDirs] = useState(true)
    const [nav, setNav] = useState<NavHistory>(emptyHistory)
    const navRef = useRef(nav)
    navRef.current = nav
    const lastClick = useRef<string | null>(null)
    const listRef = useRef<HTMLDivElement>(null)
    const filterRef = useRef<HTMLInputElement>(null)

    const toggleSort = (col: 'name' | 'size' | 'modTime') => {
        if (sortBy === col) setSortDir(d => d === 'asc' ? 'desc' : 'asc')
        else { setSortBy(col); setSortDir(col === 'name' ? 'asc' : 'desc') }
    }

    const shownEntries = useMemo(() => {
        const q = filter.trim().toLowerCase()
        const filtered = q
            ? entries.filter(e => {
                if (e.isDir && !filterDirs) return false
                return e.name.toLowerCase().includes(q)
            })
            : entries
        const mul = sortDir === 'asc' ? 1 : -1
        return filtered.slice().sort((a, b) => {
            if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
            if (sortBy === 'size') {
                if (a.size !== b.size) return (a.size - b.size) * mul
            } else if (sortBy === 'modTime') {
                if (a.modTime !== b.modTime) return (a.modTime - b.modTime) * mul
            }
            return a.name.localeCompare(b.name, undefined, {numeric: true, sensitivity: 'base'}) * mul
        })
    }, [entries, filter, filterDirs, sortBy, sortDir])

    const load = useCallback(async (dir: string, record = true) => {
        setLoading(true)
        try {
            const list = await api.list(dir)
            setEntries(list ?? [])
            setCwd(dir)
            setPathInput(dir)
            setSelected(new Set())
            setError('')
            if (record) setNav(prev => pushHistory(prev, dir))
        } catch (e) {
            setError(String(e))
            setPathInput(dir)
        } finally {
            setLoading(false)
        }
    }, [api])

    const navigateBack = useCallback(() => {
        const {next, dir} = goBack(navRef.current)
        if (dir === null) return
        setNav(next)
        load(dir, false)
    }, [load])

    const navigateForward = useCallback(() => {
        const {next, dir} = goForward(navRef.current)
        if (dir === null) return
        setNav(next)
        load(dir, false)
    }, [load])

    // First open: start in the remote home folder.
    useEffect(() => {
        api.home().then(load).catch(e => setError(String(e)))
    }, [api, load])

    // Transfer progress for this session; refresh the listing when an upload lands.
    const cwdRef = useRef(cwd)
    cwdRef.current = cwd
    useEffect(() => {
        api.transfers().then(list => setTransfers(list.filter(t => t.sessionId === sessionId)))
        return EventsOn('transfer:update', (t: Transfer) => {
            if (t.sessionId !== sessionId) return
            setTransfers(prev => {
                const i = prev.findIndex(x => x.id === t.id)
                if (i < 0) return [...prev, t]
                const next = prev.slice()
                next[i] = t
                return next
            })
            if (t.direction === 'upload' && t.state === 'done' && parentPath(t.dst) === cwdRef.current) {
                load(cwdRef.current)
            }
        })
    }, [api, sessionId, load])

    // Files open in an external program, synced back on every save.
    useEffect(() => {
        if (!api.editExternal) return
        SFTPExternalEdits().then(list => setEdits((list ?? []).filter(e => e.sessionId === sessionId)))
        return EventsOn('edit:update', (e: sftpfs.ExternalEdit) => {
            if (e.sessionId !== sessionId) return
            setEdits(prev => {
                const rest = prev.filter(x => x.id !== e.id)
                return e.state === 'stopped' ? rest : [...rest, e].sort((a, b) => a.id.localeCompare(b.id))
            })
        })
    }, [api, sessionId])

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

    // The machine's name, asked once: a terminal that ssh'd on to another
    // host reports folders that don't exist here.
    const hostRef = useRef<Promise<string> | null>(null)
    const hostname = () => hostRef.current ??= api.hostname().catch(() => '')

    const shell = () => {
        const sh = getShell(terminalId)
        if (!sh) throw new Error(t('file.noTerminal'))
        if (sh.busy()) throw new Error(t('file.terminalBusy'))
        return sh
    }

    // Panel -> terminal: type `cd <this folder>` and run it.
    const flavor = api.kind === 'local' ? shellFlavor(title) : 'posix'
    const cdTerminal = () => run(async () => {
        shell().send(cdCommand(cwd, flavor))
        focusTerminal(terminalId!)
    })

    // Terminal -> panel: open the terminal's current folder. Shells that
    // report their folder after every prompt are read directly; others are
    // asked once with a printf (visible in the terminal).
    const followTerminal = () => run(async () => {
        const sh = shell()
        let c = sh.cwd()
        if (!c?.auto) {
            const next = sh.nextCwd(4000)
            sh.send(cwdProbe(flavor))
            c = await next
        }
        if (!c) throw new Error(t('file.cwdUnknown'))
        const host = await hostname()
        if (!sameHost(host, c.host)) throw new Error(t('file.otherHost', {host: c.host}))
        await load(c.path)
    })

    // Double-click: folders open, images preview, text files go to the built-in
    // editor, everything else opens in the OS app (local) or is downloaded (remote).
    const open = (e: Entry) => {
        if (e.isDir) load(e.path)
        else if (looksImage(e)) onPreview(sessionId, e.path)
        else if (looksText(e)) onEdit(sessionId, e.path)
        else if (api.openExternal) run(() => api.openExternal!(e.path))
        else run(() => api.downloadPick([e.path]))
    }

    const editExternal = (p: string) => run(() => api.editExternal!(p))

    const click = (e: Entry, ev: React.MouseEvent) => {
        const next = new Set(ev.ctrlKey || ev.metaKey ? selected : [])
        if (ev.shiftKey && lastClick.current) {
            const a = shownEntries.findIndex(x => x.path === lastClick.current)
            const b = shownEntries.findIndex(x => x.path === e.path)
            if (a >= 0 && b >= 0) {
                for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(shownEntries[i].path)
            }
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
        const name = prompt(t('file.newFolderPrompt'))
        if (name) run(async () => { await api.mkdir(joinPath(cwd, name)); await load(cwd) })
    }

    const rename = (e: Entry) => {
        const name = prompt(t('file.renamePrompt'), e.name)
        if (name && name !== e.name) run(async () => { await api.rename(e.path, joinPath(parentPath(e.path), name)); await load(cwd) })
    }

    const remove = (paths: string[]) => {
        if (!paths.length) return
        const what = paths.length === 1 ? `"${paths[0]}"` : `${paths.length} items`
        const where = api.kind === 'adb' ? 'on the device' : api.kind === 'local' ? 'on this computer' : 'on the server'
        if (!confirm(`Delete ${what} ${where}? Folders are deleted with everything inside. This cannot be undone.`)) return
        run(async () => {
            for (const p of paths) await api.remove(p)
            await load(cwd)
        })
    }


    const onListKeyDown = (ev: React.KeyboardEvent<HTMLDivElement>) => {
        if (ev.altKey && ev.key === 'ArrowLeft') { ev.preventDefault(); navigateBack(); return }
        if (ev.altKey && ev.key === 'ArrowRight') { ev.preventDefault(); navigateForward(); return }
        if (ev.altKey && ev.key === 'ArrowUp') { ev.preventDefault(); load(parentPath(cwd)); return }
        if (ev.key === 'Backspace') { ev.preventDefault(); load(parentPath(cwd)); return }
        if (ev.key === 'F5') { ev.preventDefault(); load(cwd, false); return }
        if (ev.key === 'Escape') {
            ev.preventDefault()
            if (filter) setFilter('')
            else setSelected(new Set())
            return
        }
        if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'a') {
            ev.preventDefault()
            setSelected(new Set(shownEntries.map(x => x.path)))
            return
        }
        if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'f') {
            ev.preventDefault()
            filterRef.current?.focus()
            filterRef.current?.select()
            return
        }
        if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'c') {
            const paths = selectedPaths()
            if (paths.length) {
                ev.preventDefault()
                navigator.clipboard.writeText(paths.join('\n')).catch(() => {})
            }
            return
        }
        if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
            if (!shownEntries.length) return
            ev.preventDefault()
            const curIdx = lastClick.current ? shownEntries.findIndex(x => x.path === lastClick.current) : -1
            const delta = ev.key === 'ArrowDown' ? 1 : -1
            const nextIdx = curIdx < 0
                ? (delta > 0 ? 0 : shownEntries.length - 1)
                : Math.max(0, Math.min(shownEntries.length - 1, curIdx + delta))
            const target = shownEntries[nextIdx]
            if (ev.shiftKey) {
                const next = new Set(selected)
                next.add(target.path)
                setSelected(next)
            } else {
                setSelected(new Set([target.path]))
            }
            lastClick.current = target.path
            const row = listRef.current?.children[nextIdx] as HTMLElement | undefined
            row?.scrollIntoView({block: 'nearest'})
            return
        }
        if (ev.key === 'Enter' && selected.size === 1) {
            const only = shownEntries.find(x => selected.has(x.path))
            if (only) { ev.preventDefault(); open(only) }
            return
        }
        if (ev.key === 'F2' && selected.size === 1) {
            const only = shownEntries.find(x => selected.has(x.path))
            if (only) { ev.preventDefault(); rename(only) }
            return
        }
        if (ev.key === 'Delete' && selected.size > 0) {
            ev.preventDefault()
            remove(selectedPaths())
        }
    }

    return (
        <div className="sftp" style={{display: visible ? 'flex' : 'none'}}
             data-fs-id={fsId} data-fs-cwd={cwd}
             onMouseDown={ev => {
                 if (ev.button === 3) { ev.preventDefault(); navigateBack() }
                 else if (ev.button === 4) { ev.preventDefault(); navigateForward() }
             }}
             onAuxClick={ev => {
                 if (ev.button === 3 || ev.button === 4) ev.preventDefault()
             }}>
            <div className="sftp-title" title={title}>{title}</div>
            <div className="sftp-toolbar">
                <button title={t('file.back')} disabled={!canGoBack(nav)} onClick={navigateBack}>←</button>
                <button title={t('file.forward')} disabled={!canGoForward(nav)} onClick={navigateForward}>→</button>
                <button title={t('file.up')} onClick={() => load(parentPath(cwd))}>↑</button>
                <button title={t('file.home')} onClick={() => api.home().then(d => load(d))}><HomeIcon/></button>
                <button title={t('file.refresh')} onClick={() => load(cwd, false)}>⟳</button>
                <button title={t('file.followTerminal')} disabled={!terminalId} onClick={followTerminal}>⇠_</button>
                <button title={t('file.cdTerminal')} disabled={!terminalId || !cwd} onClick={cdTerminal}>⇢_</button>
                <button title={t('file.newFolder')} disabled={!cwd} onClick={mkdir}>+📁</button>
                <button title={api.kind === 'local' ? t('file.copyIn') : t('file.upload')} disabled={!cwd} onClick={() => run(() => api.uploadPick(cwd))}>⇧</button>
                <button title={api.kind === 'local' ? t('file.copyOut') : t('file.download')} disabled={!selected.size}
                        onClick={() => run(() => api.downloadPick(selectedPaths()))}>⇩</button>
                <button title={t('file.delete')} disabled={!selected.size} onClick={() => remove(selectedPaths())}>🗑</button>
            </div>
            <form onSubmit={e => { e.preventDefault(); load(pathInput.trim()) }}>
                <input className="sftp-path" value={pathInput} onChange={e => setPathInput(e.target.value)} spellCheck={false}/>
            </form>
            <div className="sftp-filter">
                <input
                    ref={filterRef}
                    className="sftp-filter-input"
                    value={filter}
                    onChange={e => setFilter(e.target.value)}
                    onKeyDown={e => {
                        if (e.key === 'Escape') {
                            e.preventDefault()
                            setFilter('')
                            listRef.current?.focus()
                        }
                    }}
                    placeholder={t('file.filterPlaceholder')}
                    spellCheck={false}
                />
                {filter && (
                    <button className="sftp-filter-clear" onClick={() => setFilter('')} title="Clear">×</button>
                )}
                <button
                    className={'sftp-filter-dirs' + (filterDirs ? ' on' : '')}
                    title={t('file.filterDirsTip')}
                    onClick={() => setFilterDirs(v => !v)}
                >
                    📁
                </button>
            </div>
            <div className="sftp-sort">
                <button className={'sftp-sort-btn grow' + (sortBy === 'name' ? ' on' : '')} onClick={() => toggleSort('name')}>
                    {t('file.sortName')}{sortBy === 'name' ? (sortDir === 'asc' ? ' ▲' : ' ▼') : ''}
                </button>
                <button className={'sftp-sort-btn' + (sortBy === 'modTime' ? ' on' : '')} onClick={() => toggleSort('modTime')}>
                    {t('file.sortDate')}{sortBy === 'modTime' ? (sortDir === 'asc' ? ' ▲' : ' ▼') : ''}
                </button>
                <button className={'sftp-sort-btn' + (sortBy === 'size' ? ' on' : '')} onClick={() => toggleSort('size')}>
                    {t('file.sortSize')}{sortBy === 'size' ? (sortDir === 'asc' ? ' ▲' : ' ▼') : ''}
                </button>
            </div>
            {error && <div className="sftp-error" onClick={() => setError('')}>{error}</div>}
            <div ref={listRef}
                 tabIndex={0}
                 className={'sftp-list' + (loading ? ' loading' : '')}
                 onKeyDown={onListKeyDown}
                 onContextMenu={e => e.preventDefault()}>
                {entries.length === 0 && !loading && !error && <div className="empty">{t('file.empty')}</div>}
                {entries.length > 0 && shownEntries.length === 0 && !loading && (
                    <div className="empty">{t('file.noMatch')}</div>
                )}
                {shownEntries.map(e => (
                    <div key={e.path}
                         draggable
                         className={'sftp-row' + (selected.has(e.path) ? ' selected' : '')}
                         title={`${e.mode}  ${fmtTime(e.modTime)}${e.isLink ? '  (link)' : ''}`}
                         onDragStart={ev => {
                             const paths = selected.has(e.path) ? selectedPaths() : [e.path]
                             ev.dataTransfer.setData('application/x-ternterm-paths', JSON.stringify(paths))
                             ev.dataTransfer.setData('text/plain', paths.join(' '))
                             ev.dataTransfer.effectAllowed = 'copy'
                         }}
                         onClick={ev => click(e, ev)}
                         onDoubleClick={() => open(e)}
                         onContextMenu={ev => {
                             ev.preventDefault()
                             if (!selected.has(e.path)) setSelected(new Set([e.path]))
                             setMenu({x: ev.clientX, y: ev.clientY, entry: e})
                         }}>
                        <span className="icon"><FileIcon name={e.name} isDir={e.isDir}/></span>
                        <span className="name">{e.name}{e.isLink && <span className="link">↪</span>}</span>
                        <span className="size">{e.isDir ? '' : fmtSize(e.size)}</span>
                    </div>
                ))}
            </div>
            <div className="sftp-hint">{api.kind === 'local' ? t('file.dropHintLocal') : t('file.dropHint')}</div>

            {edits.length > 0 && (
                <div className="xfers">
                    <div className="xfers-head"><span>{t('file.externalHead')}</span></div>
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

            <TransferList transfers={transfers} onCancel={api.cancel} onClear={() => {
                api.clearFinished()
                setTransfers(prev => prev.filter(t => t.state === 'queued' || t.state === 'running'))
            }}/>

            {menu && (
                <ContextMenu x={menu.x} y={menu.y}>
                    {menu.entry.isDir && <div onClick={() => load(menu.entry.path)}>{t('file.open')}</div>}
                    {!menu.entry.isDir && looksImage(menu.entry) && <div onClick={() => onPreview(sessionId, menu.entry.path)}>{t('file.preview')}</div>}
                    {!menu.entry.isDir && <div onClick={() => onEdit(sessionId, menu.entry.path)}>{t('file.edit')}</div>}
                    {!menu.entry.isDir && api.readTextSudo && <div onClick={() => onEdit(sessionId, menu.entry.path, true)}>{t('file.editSudo')}</div>}
                    {!menu.entry.isDir && api.editExternal && <div onClick={() => editExternal(menu.entry.path)}>{t('file.editExternal')}</div>}
                    {!menu.entry.isDir && api.openExternal && <div onClick={() => run(() => api.openExternal!(menu.entry.path))}>{t('file.openExternal')}</div>}
                    {api.reveal && <div onClick={() => run(() => api.reveal!(menu.entry.path))}>{t('file.reveal')}</div>}
                    <div className="sep"/>
                    <div onClick={() => run(() => api.downloadPick(selectedPaths().length ? selectedPaths() : [menu.entry.path]))}>{api.kind === 'local' ? t('file.copyOutMenu') : t('file.downloadMenu')}</div>
                    <div onClick={() => rename(menu.entry)}>{t('file.renameMenu')}</div>
                    <div onClick={() => navigator.clipboard.writeText(menu.entry.path)}>{t('file.copyPath')}</div>
                    <div className="danger" onClick={() => remove(selectedPaths().length ? selectedPaths() : [menu.entry.path])}>{t('file.deleteMenu')}</div>
                </ContextMenu>
            )}
        </div>
    )
}
