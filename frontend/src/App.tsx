import {useCallback, useEffect, useState} from 'react'
import './App.css'
import TerminalView, {closeSession} from './TerminalView'
import {ADBDialog, Opened, SerialDialog, SSHDialog} from './Dialogs'
import SFTPPanel from './SFTPPanel'
import {
    DeleteSSHProfile, ListDevices, ListModules, ListSSHProfiles, OpenLocalShell, SetModuleEnabled, SFTPUpload,
} from '../wailsjs/go/main/App'
import {EventsOn, OnFileDrop, OnFileDropOff} from '../wailsjs/runtime/runtime'
import {config, device, module} from '../wailsjs/go/models'

type Tab = { id: string, title: string, kind: string, exited: boolean, localEcho: boolean }

type DialogState =
    | { type: 'serial', dev: device.Device }
    | { type: 'adb', dev: device.Device }
    | { type: 'ssh', profile?: config.SSHProfile }
    | null

export default function App() {
    const [tabs, setTabs] = useState<Tab[]>([])
    const [active, setActive] = useState<string | null>(null)
    const [devices, setDevices] = useState<device.Device[]>([])
    const [modules, setModules] = useState<module.Info[]>([])
    const [profiles, setProfiles] = useState<config.SSHProfile[]>([])
    const [dialog, setDialog] = useState<DialogState>(null)
    const [error, setError] = useState<string>('')
    const [showFiles, setShowFiles] = useState(true)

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

    const closeTab = (id: string) => {
        closeSession(id)
        const rest = tabs.filter(x => x.id !== id)
        setTabs(rest)
        if (active === id) setActive(rest.length ? rest[rest.length - 1].id : null)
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
    const filesAvailable = enabled('sftp') && activeTab?.kind === 'ssh' && !activeTab.exited

    return (
        <div className="layout">
            <aside className="sidebar">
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
            </aside>

            <main className="main">
                <div className="tabs">
                    {tabs.map(t => (
                        <div key={t.id} className={'tab' + (t.id === active ? ' active' : '') + (t.exited ? ' exited' : '')}
                             onClick={() => setActive(t.id)}>
                            <span className={'kind kind-' + t.kind}>{t.kind}</span>
                            {t.title}
                            <button className="close" onClick={e => { e.stopPropagation(); closeTab(t.id) }}>×</button>
                        </div>
                    ))}
                    <div className="tabs-spacer"/>
                    {filesAvailable && (
                        <button className={'tab-tool' + (showFiles ? ' on' : '')} onClick={() => setShowFiles(v => !v)}
                                title="Show/hide the SFTP file panel">Files</button>
                    )}
                </div>
                {error && <div className="error" onClick={() => setError('')}>{error}</div>}
                <div className="work">
                {enabled('sftp') && sshTabs.map(t => (
                    <SFTPPanel key={t.id} sessionId={t.id} visible={showFiles && t.id === active}/>
                ))}
                <div className="terms">
                    {tabs.length === 0 && (
                        <div className="welcome">
                            <p>Open a session, or click a device on the left.</p>
                            <div className="welcome-actions">
                                <button className="action" disabled={!enabled('localshell')} onClick={openLocal}>+ Local shell</button>
                                <button className="action" disabled={!enabled('ssh')} onClick={() => setDialog({type: 'ssh'})}>+ SSH…</button>
                            </div>
                        </div>
                    )}
                    {tabs.map(t => (
                        <TerminalView key={t.id} id={t.id} active={t.id === active} localEcho={t.localEcho} onExit={onExit}/>
                    ))}
                </div>
                </div>
            </main>

            {dialog?.type === 'serial' && <SerialDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'adb' && <ADBDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'ssh' && <SSHDialog profile={dialog.profile} onOpen={addTab} onSaved={loadProfiles} onClose={() => setDialog(null)}/>}
        </div>
    )
}
