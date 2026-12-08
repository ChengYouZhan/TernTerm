import {useCallback, useEffect, useState} from 'react'
import './App.css'
import TerminalView, {closeSession} from './TerminalView'
import EditorTab from './EditorTab'
import {ADBDialog, Opened, SerialDialog, SSHDialog} from './Dialogs'
import SFTPPanel from './SFTPPanel'
import {
    DeleteSSHProfile, ListDevices, ListModules, ListSSHProfiles, OpenLocalShell, SetModuleEnabled, SFTPUpload,
} from '../wailsjs/go/main/App'
import {EventsOn, OnFileDrop, OnFileDropOff} from '../wailsjs/runtime/runtime'
import {config, device, module} from '../wailsjs/go/models'

// A tab is either a terminal session (local/ssh/serial/adb) or an editor for a
// remote file; editors belong to the SSH session (sessionId) they came from.
type Tab = {
    id: string
    title: string
    kind: string // local | ssh | serial | adb | editor
    exited: boolean
    localEcho: boolean
    sessionId?: string // editor: owning SSH tab
    path?: string      // editor: remote file
    dirty?: boolean
}

type DialogState =
    | { type: 'serial', dev: device.Device }
    | { type: 'adb', dev: device.Device }
    | { type: 'ssh', profile?: config.SSHProfile }
    | null

let editorSeq = 0

export default function App() {
    const [tabs, setTabs] = useState<Tab[]>([])
    const [active, setActive] = useState<string | null>(null) // null = Home
    const [devices, setDevices] = useState<device.Device[]>([])
    const [modules, setModules] = useState<module.Info[]>([])
    const [profiles, setProfiles] = useState<config.SSHProfile[]>([])
    const [dialog, setDialog] = useState<DialogState>(null)
    const [error, setError] = useState<string>('')

    const loadProfiles = useCallback(() => { ListSSHProfiles().then(p => setProfiles(p ?? [])) }, [])

    useEffect(() => {
        ListDevices().then(d => setDevices(d ?? []))
        ListModules().then(setModules)
        loadProfiles()
        // Pushed by the Go device registry whenever a device appears/disappears.
        return EventsOn('devices:changed', (list: device.Device[]) => setDevices(list ?? []))
    }, [loadProfiles])

    // Files dragged from the OS onto an SFTP panel are uploaded to the folder
    // it shows. The panel element carries its session and folder as data-*.
    useEffect(() => {
        OnFileDrop((x, y, paths) => {
            const el = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-sftp-session]')
            if (!el || !paths?.length) return
            SFTPUpload(el.dataset.sftpSession!, paths, el.dataset.sftpCwd!).catch(e => setError(String(e)))
        }, true)
        return () => OnFileDropOff()
    }, [])

    const addTab = useCallback(({info, localEcho}: Opened) => {
        setTabs(t => [...t, {id: info.id, title: info.title, kind: info.kind, exited: false, localEcho: !!localEcho}])
        setActive(info.id)
        setDialog(null)
        setError('')
    }, [])

    const openLocal = useCallback(async () => {
        try {
            addTab({info: await OpenLocalShell(80, 24)})
        } catch (e) {
            setError(String(e))
        }
    }, [addTab])

    // Opens (or focuses) the built-in editor for a remote file.
    const openEditor = useCallback((sessionId: string, path: string) => {
        const existing = tabs.find(x => x.kind === 'editor' && x.sessionId === sessionId && x.path === path)
        if (existing) {
            setActive(existing.id)
            return
        }
        const id = 'ed' + (++editorSeq)
        setTabs(t => [...t, {id, kind: 'editor', title: path.split('/').pop() || path, exited: false, localEcho: false, sessionId, path}])
        setActive(id)
    }, [tabs])

    const setDirty = useCallback((id: string, dirty: boolean) => {
        setTabs(t => t.map(x => x.id === id && x.dirty !== dirty ? {...x, dirty} : x))
    }, [])

    const closeTab = (id: string) => {
        const tab = tabs.find(x => x.id === id)
        if (!tab) return
        // Closing an SSH session also closes its editors.
        const closing = tabs.filter(x => x.id === id || (tab.kind === 'ssh' && x.sessionId === id))
        if (closing.some(x => x.dirty) && !confirm('Close and discard unsaved changes?')) return
        if (tab.kind !== 'editor') closeSession(id)
        const rest = tabs.filter(x => !closing.includes(x))
        setTabs(rest)
        if (closing.some(x => x.id === active)) setActive(rest.length ? rest[rest.length - 1].id : null)
    }

    const onExit = useCallback((id: string) => {
        setTabs(t => t.map(x => x.id === id ? {...x, exited: true} : x))
    }, [])

    const toggleModule = async (m: module.Info) => {
        try {
            setModules(await SetModuleEnabled(m.id, !m.enabled))
        } catch (e) {
            setError(String(e))
        }
    }

    const deleteProfile = async (p: config.SSHProfile) => {
        if (!confirm(`Remove saved session "${p.name}"?`)) return
        await DeleteSSHProfile(p.id)
        loadProfiles()
    }

    const serial = devices.filter(d => d.kind === 'serial')
    const adb = devices.filter(d => d.kind === 'adb')
    const enabled = (id: string) => modules.find(m => m.id === id)?.enabled ?? false
    const activeTab = tabs.find(t => t.id === active)
    const sshTabs = tabs.filter(t => t.kind === 'ssh' && !t.exited)

    // The SSH session whose files the sidebar shows: the active SSH tab, or
    // the session an active editor belongs to. Otherwise the sidebar shows
    // the session/device lists (also what the Home tab shows).
    const filesSession = (() => {
        if (!enabled('sftp') || !activeTab) return null
        const sid = activeTab.kind === 'ssh' ? activeTab.id : activeTab.kind === 'editor' ? activeTab.sessionId : undefined
        return sshTabs.find(t => t.id === sid) ?? null
    })()

    return (
        <div className="layout">
            <aside className="sidebar">
                {enabled('sftp') && sshTabs.map(t => (
                    <SFTPPanel key={t.id} sessionId={t.id} title={t.title}
                               visible={filesSession?.id === t.id} onEdit={openEditor}/>
                ))}

                <div className="home-pane" style={{display: filesSession ? 'none' : 'flex'}}>
                    <div className="brand">FreeXtern</div>

                    <section>
                        <h3>Sessions</h3>
                        <button className="action" disabled={!enabled('localshell')} onClick={openLocal}>+ Local shell</button>
                        <button className="action" disabled={!enabled('ssh')} onClick={() => setDialog({type: 'ssh'})}>+ SSH…</button>
                    </section>

                    {enabled('ssh') && profiles.length > 0 && (
                        <section>
                            <h3>Saved SSH <span className="count">{profiles.length}</span></h3>
                            {profiles.map(p => (
                                <div className="device clickable" key={p.id} title={`${p.user}@${p.host}:${p.port}`}
                                     onClick={() => setDialog({type: 'ssh', profile: p})}>
                                    <span className="dot ssh"/>
                                    <span className="grow">{p.name}</span>
                                    <button className="close small" title="Remove"
                                            onClick={e => { e.stopPropagation(); deleteProfile(p) }}>×</button>
                                </div>
                            ))}
                        </section>
                    )}

                    {enabled('serial') && (
                        <section>
                            <h3>Serial <span className="count">{serial.length}</span></h3>
                            {serial.length === 0 && <div className="empty">No serial ports</div>}
                            {serial.map(d => (
                                <div className="device clickable" key={d.id} title="Click to connect"
                                     onClick={() => setDialog({type: 'serial', dev: d})}>
                                    <span className="dot ok"/><span className="grow">{d.name}</span>
                                </div>
                            ))}
                        </section>
                    )}

                    {enabled('adb') && (
                        <section>
                            <h3>ADB <span className="count">{adb.length}</span></h3>
                            {adb.length === 0 && <div className="empty">No devices (is adb server running?)</div>}
                            {adb.map(d => (
                                <div className="device clickable" key={d.id} title="Click for options"
                                     onClick={() => setDialog({type: 'adb', dev: d})}>
                                    <span className={'dot ' + (d.state === 'device' ? 'ok' : 'warn')}/>
                                    <span className="grow">{d.name}</span>
                                    {d.state !== 'device' && <span className="state">{d.state}</span>}
                                </div>
                            ))}
                        </section>
                    )}

                    <section className="modules">
                        <h3>Modules</h3>
                        {modules.map(m => (
                            <label className="module" key={m.id} title={m.error || ''}>
                                <input type="checkbox" checked={m.enabled} onChange={() => toggleModule(m)}/>
                                {m.name}
                                {m.error && <span className="state">error</span>}
                            </label>
                        ))}
                    </section>
                </div>
            </aside>

            <main className="main">
                <div className="tabs">
                    <div className={'tab home' + (active === null ? ' active' : '')} onClick={() => setActive(null)}
                         title="Back to the session list">
                        ⌂ Home
                    </div>
                    {tabs.map(t => (
                        <div key={t.id} className={'tab' + (t.id === active ? ' active' : '') + (t.exited ? ' exited' : '')}
                             onClick={() => setActive(t.id)} title={t.path ?? t.title}>
                            <span className={'kind kind-' + t.kind}>{t.kind === 'editor' ? 'edit' : t.kind}</span>
                            {t.title}
                            {t.dirty && <span className="dirty" title="Unsaved changes">●</span>}
                            <button className="close" onClick={e => { e.stopPropagation(); closeTab(t.id) }}>×</button>
                        </div>
                    ))}
                </div>
                {error && <div className="error" onClick={() => setError('')}>{error}</div>}
                <div className="terms">
                    {active === null && (
                        <div className="welcome">
                            <p>Open a session, or click a device on the left.</p>
                            <div className="welcome-actions">
                                <button className="action" disabled={!enabled('localshell')} onClick={openLocal}>+ Local shell</button>
                                <button className="action" disabled={!enabled('ssh')} onClick={() => setDialog({type: 'ssh'})}>+ SSH…</button>
                            </div>
                        </div>
                    )}
                    {tabs.map(t => t.kind === 'editor'
                        ? <EditorTab key={t.id} tabId={t.id} sessionId={t.sessionId!} path={t.path!}
                                     active={t.id === active} onDirty={setDirty}/>
                        : <TerminalView key={t.id} id={t.id} active={t.id === active} localEcho={t.localEcho} onExit={onExit}/>
                    )}
                </div>
            </main>

            {dialog?.type === 'serial' && <SerialDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'adb' && <ADBDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'ssh' && <SSHDialog profile={dialog.profile} onOpen={addTab} onSaved={loadProfiles} onClose={() => setDialog(null)}/>}
        </div>
    )
}
