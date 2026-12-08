import {useCallback, useEffect, useRef, useState} from 'react'
import './App.css'
import TerminalView, {closeSession} from './TerminalView'
import EditorTab from './EditorTab'
import {ADBDialog, Opened, SerialDialog, SSHDialog} from './Dialogs'
import FilePanel from './FilePanel'
import {apiFor} from './fileApi'
import PluginDock from './plugins/PluginDock'
import MenuBar from './MenuBar'
import SettingsDialog, {DEFAULT_FONT_SIZE, MAX_FONT_SIZE, MIN_FONT_SIZE, SettingsTab} from './SettingsDialog'
import {
    DeleteSSHProfile, ListDevices, ListModules, ListPlugins, ListSSHProfiles, OpenLocalShell,
    SetModuleEnabled, SetUISettings, UISettings,
} from '../wailsjs/go/main/App'
import {EventsOn, OnFileDrop, OnFileDropOff} from '../wailsjs/runtime/runtime'
import {config, device, module, plugin} from '../wailsjs/go/models'

const DEFAULT_DOCK_WIDTH = 380
const DEFAULT_SIDEBAR_WIDTH = 280

// A tab is either a terminal session (local/ssh/serial/adb) or an editor for a
// remote file; editors belong to the file panel (fsId, in sessionId) they
// came from: an SSH tab's ID or "adb:<serial>".
type Tab = {
    id: string
    title: string
    kind: string // local | ssh | serial | adb | editor
    exited: boolean
    localEcho: boolean
    sessionId?: string // editor: owning file panel (fsId)
    fsId?: string      // terminal: its file panel (SSH tab ID, adb:<serial>)
    path?: string      // editor: remote file
    dirty?: boolean
}

type DialogState =
    | { type: 'serial', dev: device.Device }
    | { type: 'adb', dev: device.Device }
    | { type: 'ssh', profile?: config.SSHProfile }
    | { type: 'settings', tab: SettingsTab }
    | null

let editorSeq = 0

function clampFont(n: number) {
    return Math.max(MIN_FONT_SIZE, Math.min(MAX_FONT_SIZE, Math.round(n)))
}

export default function App() {
    const [tabs, setTabs] = useState<Tab[]>([])
    const [active, setActive] = useState<string | null>(null) // null = Home
    const [devices, setDevices] = useState<device.Device[]>([])
    const [modules, setModules] = useState<module.Info[]>([])
    const [profiles, setProfiles] = useState<config.SSHProfile[]>([])
    const [dialog, setDialog] = useState<DialogState>(null)
    const [error, setError] = useState<string>('')
    const [plugins, setPlugins] = useState<plugin.Info[]>([])
    const [dockOpen, setDockOpen] = useState(false)
    const [toast, setToast] = useState('')
    const [fontSize, setFontSize] = useState(DEFAULT_FONT_SIZE)
    const [dockWidth, setDockWidth] = useState(DEFAULT_DOCK_WIDTH)
    const [sidebarWidth, setSidebarWidth] = useState(DEFAULT_SIDEBAR_WIDTH)
    // The terminal plugins treat as "current": the active tab if it is a
    // terminal, else the last terminal that was active.
    const [lastTerm, setLastTerm] = useState<string | null>(null)

    const uiRef = useRef({fontSize, dockWidth, sidebarWidth})
    uiRef.current = {fontSize, dockWidth, sidebarWidth}

    const persistUI = useCallback((next: { fontSize: number, dockWidth: number, sidebarWidth: number }) => {
        SetUISettings(next as config.UIConfig).catch(() => {})
    }, [])

    const applyFontSize = useCallback((nextSize: number) => {
        const clamped = clampFont(nextSize)
        setFontSize(clamped)
        persistUI({...uiRef.current, fontSize: clamped})
    }, [persistUI])

    const resetLayout = useCallback(() => {
        setSidebarWidth(DEFAULT_SIDEBAR_WIDTH)
        setDockWidth(DEFAULT_DOCK_WIDTH)
        persistUI({...uiRef.current, sidebarWidth: DEFAULT_SIDEBAR_WIDTH, dockWidth: DEFAULT_DOCK_WIDTH})
    }, [persistUI])

    const loadProfiles = useCallback(() => { ListSSHProfiles().then(p => setProfiles(p ?? [])) }, [])
    const loadPlugins = useCallback(() => { ListPlugins().then(p => setPlugins(p ?? [])) }, [])

    useEffect(() => {
        ListDevices().then(d => setDevices(d ?? []))
        ListModules().then(setModules)
        loadProfiles()
        loadPlugins()
        UISettings().then(u => {
            if (u?.fontSize) setFontSize(clampFont(u.fontSize))
            if (u?.dockWidth) setDockWidth(u.dockWidth)
            if (u?.sidebarWidth) setSidebarWidth(u.sidebarWidth)
        }).catch(() => {})
        // Pushed by the Go device registry whenever a device appears/disappears.
        return EventsOn('devices:changed', (list: device.Device[]) => setDevices(list ?? []))
    }, [loadProfiles, loadPlugins])

    useEffect(() => {
        document.documentElement.style.setProperty('--term-font-size', `${fontSize}px`)
    }, [fontSize])

    // Global shortcuts: Ctrl++/Ctrl+-/Ctrl+0 for font size, Ctrl+, for Settings.
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            if (!(e.ctrlKey || e.metaKey) || e.altKey) return
            if (e.key === '=' || e.key === '+' || e.code === 'Equal' || e.code === 'NumpadAdd') {
                e.preventDefault()
                applyFontSize(uiRef.current.fontSize + 1)
            } else if (e.key === '-' || e.key === '_' || e.code === 'Minus' || e.code === 'NumpadSubtract') {
                e.preventDefault()
                applyFontSize(uiRef.current.fontSize - 1)
            } else if (e.key === '0' || e.code === 'Digit0' || e.code === 'Numpad0') {
                e.preventDefault()
                applyFontSize(DEFAULT_FONT_SIZE)
            } else if (e.key === ',' || e.code === 'Comma') {
                e.preventDefault()
                setDialog({type: 'settings', tab: 'appearance'})
            }
        }
        window.addEventListener('keydown', onKey, {capture: true})
        return () => window.removeEventListener('keydown', onKey, {capture: true})
    }, [applyFontSize])

    useEffect(() => {
        if (!toast) return
        const t = setTimeout(() => setToast(''), 5000)
        return () => clearTimeout(t)
    }, [toast])

    // Files dragged from the OS onto a file panel are uploaded to the folder
    // it shows. The panel element carries its fsId and folder as data-*.
    useEffect(() => {
        OnFileDrop((x, y, paths) => {
            const el = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-fs-id]')
            if (!el || !paths?.length) return
            apiFor(el.dataset.fsId!).upload(paths, el.dataset.fsCwd!).catch(e => setError(String(e)))
        }, true)
        return () => OnFileDropOff()
    }, [])

    const addTab = useCallback(({info, localEcho, fsId}: Opened) => {
        if (info.kind === 'ssh') fsId = info.id
        setTabs(t => [...t, {id: info.id, title: info.title, kind: info.kind, exited: false, localEcho: !!localEcho, fsId}])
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
        // Closing the last session of a file panel also closes its editors.
        const lastOfPanel = tab.fsId && !tabs.some(x => x.id !== id && x.fsId === tab.fsId && !x.exited)
        const closing = tabs.filter(x => x.id === id || (lastOfPanel && x.kind === 'editor' && x.sessionId === tab.fsId))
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
            loadPlugins()
        } catch (e) {
            setError(String(e))
        }
    }

    const deleteProfile = async (p: config.SSHProfile) => {
        if (!confirm(`Remove saved session "${p.name}"?`)) return
        await DeleteSSHProfile(p.id)
        loadProfiles()
    }

    const startSidebarResize = (e: React.MouseEvent) => {
        e.preventDefault()
        const startX = e.clientX
        const startW = sidebarWidth
        let latest = startW
        document.body.classList.add('resizing')
        const onMove = (ev: MouseEvent) => {
            const maxW = Math.max(240, Math.min(640, window.innerWidth - 360))
            latest = Math.max(180, Math.min(maxW, Math.round(startW + (ev.clientX - startX))))
            setSidebarWidth(latest)
        }
        const onUp = () => {
            document.body.classList.remove('resizing')
            window.removeEventListener('mousemove', onMove)
            window.removeEventListener('mouseup', onUp)
            persistUI({...uiRef.current, sidebarWidth: latest})
        }
        window.addEventListener('mousemove', onMove)
        window.addEventListener('mouseup', onUp)
    }

    const serial = devices.filter(d => d.kind === 'serial')
    const adb = devices.filter(d => d.kind === 'adb')
    const enabled = (id: string) => modules.find(m => m.id === id)?.enabled ?? false
    const activeTab = tabs.find(t => t.id === active)
    useEffect(() => {
        if (activeTab && activeTab.kind !== 'editor') setLastTerm(activeTab.id)
    }, [activeTab])
    const termTabs = tabs.filter(t => t.kind !== 'editor')
    const currentTerm = termTabs.some(t => t.id === lastTerm) ? lastTerm : null
    const pluginsOn = enabled('plugins')
    const activePlugins = pluginsOn ? plugins.filter(p => p.enabled) : []
    // One file panel per SSH tab (needs the SFTP module) and per ADB device
    // with an open shell (needs the ADB module).
    const panels = new Map<string, string>() // fsId -> title
    for (const t of tabs) {
        if (!t.fsId || t.exited) continue
        if (t.kind === 'ssh' && enabled('sftp')) panels.set(t.fsId, t.title)
        if (t.kind === 'adb' && enabled('adb') && !panels.has(t.fsId)) panels.set(t.fsId, t.title)
    }

    // The panel the sidebar shows: the active tab's, or the one an active
    // editor belongs to. Otherwise the sidebar shows the session/device
    // lists (also what the Home tab shows).
    const shownPanel = (() => {
        const id = activeTab?.kind === 'editor' ? activeTab.sessionId : activeTab?.fsId
        return id && panels.has(id) ? id : null
    })()

    return (
        <div className="app-shell">
            <MenuBar
                canLocal={enabled('localshell')}
                canSSH={enabled('ssh')}
                canCloseTab={active !== null}
                pluginsEnabled={pluginsOn}
                dockOpen={dockOpen}
                fontSize={fontSize}
                onNewLocal={openLocal}
                onNewSSH={() => setDialog({type: 'ssh'})}
                onCloseTab={() => { if (active) closeTab(active) }}
                onToggleDock={() => setDockOpen(o => !o)}
                onZoomIn={() => applyFontSize(fontSize + 1)}
                onZoomOut={() => applyFontSize(fontSize - 1)}
                onZoomReset={() => applyFontSize(DEFAULT_FONT_SIZE)}
                onOpenSettings={tab => setDialog({type: 'settings', tab})}
            />

            <div className="layout">
                <aside className="sidebar" style={{width: sidebarWidth}}>
                    {[...panels].map(([fsId, title]) => (
                        <FilePanel key={fsId} fsId={fsId} title={title}
                                   visible={shownPanel === fsId} onEdit={openEditor}/>
                    ))}

                    <div className="home-pane" style={{display: shownPanel ? 'none' : 'flex'}}>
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
                    </div>

                    <div className="resize-handle right" title="Drag to resize (double-click to reset)"
                         onMouseDown={startSidebarResize}
                         onDoubleClick={() => {
                             setSidebarWidth(DEFAULT_SIDEBAR_WIDTH)
                             persistUI({...uiRef.current, sidebarWidth: DEFAULT_SIDEBAR_WIDTH})
                         }}/>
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
                        <span className="tabs-spacer"/>
                        {pluginsOn && (
                            <button className={'tab-tool' + (dockOpen ? ' on' : '')} title="Show or hide the plugin panel"
                                    onClick={() => setDockOpen(o => !o)}>
                                🧩 Plugins{activePlugins.length ? ` (${activePlugins.length})` : ''}
                            </button>
                        )}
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
                            : <TerminalView key={t.id} id={t.id} active={t.id === active} fontSize={fontSize}
                                            localEcho={t.localEcho} onExit={onExit}/>
                        )}
                    </div>
                    {toast && <div className="toast" onClick={() => setToast('')}>{toast}</div>}
                </main>

                {pluginsOn && (
                    <PluginDock plugins={activePlugins} visible={dockOpen} width={dockWidth}
                                onResize={setDockWidth}
                                onResizeEnd={w => persistUI({...uiRef.current, dockWidth: w})}
                                onResetWidth={() => {
                                    setDockWidth(DEFAULT_DOCK_WIDTH)
                                    persistUI({...uiRef.current, dockWidth: DEFAULT_DOCK_WIDTH})
                                }}
                                onHide={() => setDockOpen(false)}
                                sessions={termTabs.map(t => ({id: t.id, kind: t.kind, title: t.title, exited: t.exited}))}
                                activeId={currentTerm}
                                onOpenLLMSettings={() => setDialog({type: 'settings', tab: 'llm'})}
                                onOpenPluginSettings={() => setDialog({type: 'settings', tab: 'plugins'})}
                                notify={setToast}/>
                )}
            </div>

            {dialog?.type === 'serial' && <SerialDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'adb' && <ADBDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'ssh' && <SSHDialog profile={dialog.profile} onOpen={addTab} onSaved={loadProfiles} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'settings' && (
                <SettingsDialog
                    initialTab={dialog.tab}
                    fontSize={fontSize}
                    sidebarWidth={sidebarWidth}
                    dockWidth={dockWidth}
                    modules={modules}
                    plugins={plugins}
                    pluginsEnabled={pluginsOn}
                    onFontSizeChange={applyFontSize}
                    onResetLayout={resetLayout}
                    onToggleModule={toggleModule}
                    onPluginsChange={loadPlugins}
                    onError={setError}
                    onClose={() => setDialog(null)}
                />
            )}
        </div>
    )
}
