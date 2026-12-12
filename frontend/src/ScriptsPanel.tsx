import {useCallback, useEffect, useState} from 'react'
import {
    ScriptsClearFinished, ScriptsCreate, ScriptsDelete, ScriptsList,
    ScriptsOpenFolder, ScriptsRun, ScriptsRuns, ScriptsStop,
} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {scripts} from '../wailsjs/go/models'
import {useI18n} from './i18n'

type Props = {
    terminalId: string | null
    visible: boolean
    onEdit: (fsId: string, path: string) => void
    onNotify: (msg: string) => void
}

export default function ScriptsPanel({terminalId, visible, onEdit, onNotify}: Props) {
    const {t} = useI18n()
    const [files, setFiles] = useState<scripts.ScriptFile[]>([])
    const [runs, setRuns] = useState<scripts.RunStatus[]>([])
    const [mode, setMode] = useState<'rpc' | 'stdio'>('rpc')
    const [newName, setNewName] = useState('')
    const [creating, setCreating] = useState(false)
    const [selectedRun, setSelectedRun] = useState<string | null>(null)
    const [err, setErr] = useState('')

    const refreshFiles = useCallback(() => {
        ScriptsList().then(list => setFiles(list ?? [])).catch(e => setErr(String(e)))
    }, [])

    useEffect(() => {
        refreshFiles()
        ScriptsRuns().then(r => setRuns(r ?? [])).catch(() => {})
        const off = EventsOn('scripts:changed', (list: scripts.RunStatus[]) => {
            setRuns(list ?? [])
        })
        return () => { off() }
    }, [refreshFiles])

    useEffect(() => {
        if (visible) refreshFiles()
    }, [visible, refreshFiles])

    const handleCreate = async () => {
        const trimmed = newName.trim()
        if (!trimmed) return
        const name = trimmed.includes('.') ? trimmed : trimmed + '.py'
        setErr('')
        try {
            const sf = await ScriptsCreate(name)
            setNewName('')
            setCreating(false)
            refreshFiles()
            onEdit('local:scripts', sf.path)
        } catch (e) {
            setErr(String(e))
        }
    }

    const handleRun = async (sf: scripts.ScriptFile) => {
        if (!terminalId) {
            onNotify(t('scripts.noTerminal'))
            return
        }
        setErr('')
        try {
            const r = await ScriptsRun(terminalId, sf.name, mode)
            setSelectedRun(r.id)
        } catch (e) {
            setErr(String(e))
        }
    }

    const handleDelete = async (sf: scripts.ScriptFile) => {
        if (!confirm(t('scripts.deleteConfirm', {name: sf.name}))) return
        try {
            await ScriptsDelete(sf.name)
            refreshFiles()
        } catch (e) {
            setErr(String(e))
        }
    }

    const activeRun = runs.find(r => r.id === selectedRun) ?? runs[0] ?? null

    return (
        <div className="sidebar-pane" style={{display: visible ? 'flex' : 'none', flexDirection: 'column', height: '100%', overflow: 'hidden', padding: 8, gap: 8}}>
            <div style={{display: 'flex', alignItems: 'center', gap: 4}}>
                <button className="action" style={{flex: 1, margin: 0}} onClick={() => setCreating(c => !c)}>
                    {t('scripts.new')}
                </button>
                <button className="mini" title={t('scripts.openFolder')} onClick={() => ScriptsOpenFolder().catch(e => setErr(String(e)))}>
                    📁
                </button>
                <button className="mini" title={t('scripts.refresh')} onClick={refreshFiles}>
                    ↻
                </button>
            </div>

            <div style={{display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11, opacity: 0.85}}>
                <span>{t('scripts.mode')}</span>
                <select value={mode} onChange={e => setMode(e.target.value as 'rpc' | 'stdio')} style={{fontSize: 11, padding: '2px 4px'}}>
                    <option value="rpc">RPC (HTTP/NDJSON)</option>
                    <option value="stdio">Stdio Pipe</option>
                </select>
            </div>

            {creating && (
                <div style={{display: 'flex', gap: 4}}>
                    <input
                        autoFocus
                        value={newName}
                        onChange={e => setNewName(e.target.value)}
                        onKeyDown={e => { if (e.key === 'Enter') handleCreate(); if (e.key === 'Escape') setCreating(false) }}
                        placeholder={t('scripts.namePh')}
                        style={{flex: 1, minWidth: 0}}
                    />
                    <button className="mini primary" onClick={handleCreate}>{t('scripts.create')}</button>
                </div>
            )}

            {err && <div style={{color: 'var(--danger, #f85149)', fontSize: 11, wordBreak: 'break-word'}}>{err}</div>}

            <div style={{flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 4}}>
                {files.length === 0 ? (
                    <div style={{fontSize: 12, opacity: 0.7, padding: '8px 2px', lineHeight: 1.5}}>
                        {t('scripts.empty')}
                    </div>
                ) : files.map(sf => (
                    <div key={sf.name} style={{
                        display: 'flex', alignItems: 'center', gap: 4,
                        padding: '5px 6px', borderRadius: 4,
                        background: 'var(--bg-elev, rgba(255,255,255,0.04))',
                    }}>
                        <span
                            title={sf.path}
                            onClick={() => onEdit('local:scripts', sf.path)}
                            style={{flex: 1, fontSize: 12, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', cursor: 'pointer'}}
                        >
                            {sf.name}
                        </span>
                        <button className="mini primary" title={t('scripts.runTip')} onClick={() => handleRun(sf)}>▶</button>
                        <button className="mini" title={t('scripts.edit')} onClick={() => onEdit('local:scripts', sf.path)}>✎</button>
                        <button className="mini danger" title={t('scripts.delete')} onClick={() => handleDelete(sf)}>×</button>
                    </div>
                ))}
            </div>

            {runs.length > 0 && (
                <div style={{borderTop: '1px solid var(--border, #30363d)', paddingTop: 6, display: 'flex', flexDirection: 'column', gap: 4, maxHeight: '45%'}}>
                    <div style={{display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11, opacity: 0.8}}>
                        <span>{t('scripts.runs')} ({runs.length})</span>
                        <button className="mini" onClick={() => ScriptsClearFinished()}>{t('scripts.clear')}</button>
                    </div>
                    <div style={{display: 'flex', flexDirection: 'column', gap: 3, maxHeight: 90, overflowY: 'auto'}}>
                        {runs.map(r => {
                            const live = r.state === 'running' || r.state === 'disconnected'
                            return (
                                <div key={r.id} onClick={() => setSelectedRun(r.id)} style={{
                                    display: 'flex', alignItems: 'center', gap: 4, padding: '3px 5px', borderRadius: 4, cursor: 'pointer', fontSize: 11,
                                    background: activeRun?.id === r.id ? 'var(--accent-bg, rgba(88,166,255,0.18))' : 'transparent',
                                }}>
                                    <span style={{
                                        width: 6, height: 6, borderRadius: '50%', flexShrink: 0,
                                        background: r.state === 'running' ? '#3fb950' : r.state === 'disconnected' ? '#d29922' : r.state === 'error' ? '#f85149' : '#8b949e',
                                    }}/>
                                    <span style={{flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap'}}>{r.script}</span>
                                    <span style={{opacity: 0.65}}>{r.state}</span>
                                    {live && (
                                        <button className="mini danger" onClick={e => { e.stopPropagation(); ScriptsStop(r.id) }}>
                                            ■
                                        </button>
                                    )}
                                </div>
                            )
                        })}
                    </div>
                    {activeRun && (
                        <pre style={{
                            margin: 0, padding: 6, fontSize: 11, lineHeight: 1.35,
                            background: 'var(--bg-deep, rgba(0,0,0,0.25))', borderRadius: 4,
                            overflow: 'auto', maxHeight: 110, whiteSpace: 'pre-wrap', wordBreak: 'break-word',
                        }}>
                            {activeRun.error ? `[error] ${activeRun.error}\n` : ''}
                            {(activeRun.logs?.length ? activeRun.logs.join('\n') : t('scripts.noLogs'))}
                        </pre>
                    )}
                </div>
            )}
        </div>
    )
}
