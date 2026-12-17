import {CSSProperties, useCallback, useEffect, useMemo, useRef, useState} from 'react'
import './App.css'
import TerminalView, {closeSession, TermAction} from './TerminalView'
import EditorTab, {EditorAction} from './EditorTab'
import ImageTab from './ImageTab'
import {ADBDialog, Opened, SerialDialog, SSHDialog, SSHImportDialog} from './Dialogs'
import FilePanel from './FilePanel'
import TunnelPanel from './TunnelPanel'
import ScriptsPanel from './ScriptsPanel'
import AgentPanel from './AgentPanel'
import SysMonPanel, {SysMonStyle} from './SysMonPanel'
import HistoryPanel from './HistoryPanel'
import ContextMenu from './ContextMenu'
import {formatDroppedPaths, getShell, shellFlavor} from './shellstate'
import {HomeIcon, PhoneIcon, SerialIcon, ServerIcon, SplitLeftIcon, SplitRightIcon, TunnelIcon} from './fileIcons'
import {adbFsId, apiFor, localFsId} from './fileApi'
import {baseName} from './fspath'
import PluginDock from './plugins/PluginDock'
import {LLMSettingsDialog} from './plugins/PluginSettings'
import MenuBar from './MenuBar'
import SettingsDialog, {DEFAULT_FONT_SIZE, MAX_FONT_SIZE, MIN_FONT_SIZE, SettingsTab} from './SettingsDialog'
import {createTranslator, detectLang, I18nContext, Lang} from './i18n'
import {
    DeleteSSHProfile, ListDevices, ListModules, ListPlugins, ListSSHProfiles, MCPStatus, OpenLocalShell, RevealPath,
    SessionLogList, SessionLogStartPick, SessionLogStop, SetModuleEnabled, SetUISettings, SSHForwardList, UISettings,
} from '../wailsjs/go/main/App'
import {EventsOn, OnFileDrop, OnFileDropOff} from '../wailsjs/runtime/runtime'
import {config, device, mcp, module, plugin, sessionlog, sshfwd} from '../wailsjs/go/models'

const DEFAULT_DOCK_WIDTH = 380
const DEFAULT_SIDEBAR_WIDTH = 280

type PaneId = 0 | 1

// A tab is either a terminal session (local/ssh/serial/adb) or an editor for a
// remote file; editors belong to the file panel (fsId, in sessionId) they
// came from: an SSH tab's ID or "adb:<serial>".
type Tab = {
    id: string
    title: string
    kind: string // local | ssh | serial | adb | editor
    pane: PaneId
    exited: boolean
    localEcho: boolean
    sessionId?: string // editor: owning file panel (fsId)
    fsId?: string      // terminal: its file panel (SSH tab ID, adb:<serial>)
    deviceId?: string  // terminal: physical device ID (serial port name)
    machine?: string   // terminal: command history key (terminal.Info.machine)
    path?: string      // editor: remote file
    sudo?: boolean     // editor: opened with sudo
    dirty?: boolean
    agentName?: string // set when opened by an external MCP Agent
    execSessionId?: string // attached AI Exec display session ID
    execView?: 'shell' | 'exec' // active sub-view when execSessionId is attached
}

type DialogState =
    | { type: 'serial', dev: device.Device }
    | { type: 'adb', dev: device.Device }
    | { type: 'ssh', profile?: config.SSHProfile }
    | { type: 'sshImport' }
    | { type: 'settings', tab: SettingsTab }
    | { type: 'llm' }
    | null

type TabMenu = { x: number, y: number, tabId: string } | null

let editorSeq = 0

function clampFont(n: number) {
    return Math.max(MIN_FONT_SIZE, Math.min(MAX_FONT_SIZE, Math.round(n)))
}

export default function App() {
    const [tabs, setTabs] = useState<Tab[]>([])
    const [activePane, setActivePane] = useState<[string | null, string | null]>([null, null]) // null = Home (pane 0)
    const [focusedPane, setFocusedPane] = useState<PaneId>(0)
    const [splitPct, setSplitPct] = useState(50)
    const [dragTab, setDragTab] = useState<string | null>(null)
    const [dragOverTab, setDragOverTab] = useState<string | null>(null)
    const [dragOverSplit, setDragOverSplit] = useState(false)
    const [tabMenu, setTabMenu] = useState<TabMenu>(null)

    const [devices, setDevices] = useState<device.Device[]>([])
    const [busySerial, setBusySerial] = useState<string[]>([])
    const [tunnels, setTunnels] = useState<sshfwd.TunnelStatus[]>([])
    const [logSessions, setLogSessions] = useState<sessionlog.Status[]>([])
    const [sideMode, setSideMode] = useState<'main' | 'tunnels' | 'scripts' | 'agent'>('main')
    const [mcpStatus, setMcpStatus] = useState<mcp.StatusSnapshot | null>(null)
    const [toastTabId, setToastTabId] = useState<string | null>(null)
    const [modules, setModules] = useState<module.Info[]>([])
    const [profiles, setProfiles] = useState<config.SSHProfile[]>([])
    const [sshFilter, setSshFilter] = useState('')
    const [collapsedGroups, setCollapsedGroups] = useState<Set<string>>(() => {
        try { return new Set(JSON.parse(localStorage.getItem('fx:sshCollapsed') || '[]')) }
        catch { return new Set() }
    })
    const toggleSshGroup = (g: string) => setCollapsedGroups(prev => {
        const next = new Set(prev)
        if (next.has(g)) next.delete(g)
        else next.add(g)
        localStorage.setItem('fx:sshCollapsed', JSON.stringify([...next]))
        return next
    })
    const [dialog, setDialog] = useState<DialogState>(null)
    const [error, setError] = useState<string>('')
    const [plugins, setPlugins] = useState<plugin.Info[]>([])
    const [dockOpen, setDockOpen] = useState(false)
    const [sysmonOpen, setSysmonOpen] = useState(false)
    const [toast, setToast] = useState('')
    const [fontSize, setFontSize] = useState(DEFAULT_FONT_SIZE)
    const [theme, setTheme] = useState<'dark' | 'light'>('dark')
    const [wheelZoom, setWheelZoom] = useState(() => localStorage.getItem('fx:wheelZoom') !== 'false')
    // Prefix received terminal lines with their arrival time (View menu).
    const [timestamps, setTimestamps] = useState(() => localStorage.getItem('fx:timestamps') === 'true')
    const toggleTimestamps = useCallback(() => setTimestamps(on => {
        localStorage.setItem('fx:timestamps', String(!on))
        return !on
    }), [])
    const [copyOnSelect, setCopyOnSelect] = useState(() => localStorage.getItem('fx:copyOnSelect') === 'true')
    const [sysmonStyle, setSysmonStyle] = useState<SysMonStyle>(() =>
        localStorage.getItem('fx:sysmonStyle') === 'cards' ? 'cards' : 'rings'
    )
    const updateSysmonStyle = useCallback((next: SysMonStyle) => {
        setSysmonStyle(next)
        localStorage.setItem('fx:sysmonStyle', next)
    }, [])
    const [dockWidth, setDockWidth] = useState(DEFAULT_DOCK_WIDTH)
    const [sidebarWidth, setSidebarWidth] = useState(DEFAULT_SIDEBAR_WIDTH)
    const [lang, setLang] = useState<Lang>(() => detectLang())
    const t = useMemo(() => createTranslator(lang), [lang])
    // The terminal plugins treat as "current": the focused pane's active tab
    // if it is a terminal, else the last terminal that was focused.
    const [lastTerm, setLastTerm] = useState<string | null>(null)

    const mainRef = useRef<HTMLElement>(null)
    const editorActions = useRef(new Map<string, (a: EditorAction) => void>())
    const termActions = useRef(new Map<string, (a: TermAction) => void>())
    const uiRef = useRef({fontSize, dockWidth, sidebarWidth, wheelZoom, language: lang, theme})
    uiRef.current = {fontSize, dockWidth, sidebarWidth, wheelZoom, language: lang, theme}
    const tabsRef = useRef<Tab[]>(tabs)
    tabsRef.current = tabs

    const registerEditorActions = useCallback((tabId: string, handler: ((a: EditorAction) => void) | null) => {
        if (handler) editorActions.current.set(tabId, handler)
        else editorActions.current.delete(tabId)
    }, [])

    const registerTermActions = useCallback((id: string, handler: ((a: TermAction) => void) | null) => {
        if (handler) termActions.current.set(id, handler)
        else termActions.current.delete(id)
    }, [])

    const updateWheelZoom = useCallback((on: boolean) => {
        setWheelZoom(on)
        localStorage.setItem('fx:wheelZoom', String(on))
    }, [])

    const updateCopyOnSelect = useCallback((on: boolean) => {
        setCopyOnSelect(on)
        localStorage.setItem('fx:copyOnSelect', String(on))
    }, [])

    const persistUI = useCallback((next: { fontSize: number, dockWidth: number, sidebarWidth: number, language?: string, theme?: string }) => {
        SetUISettings(next as config.UIConfig).catch(() => {})
    }, [])

    const applyLang = useCallback((nextLang: Lang) => {
        setLang(nextLang)
        persistUI({...uiRef.current, language: nextLang})
    }, [persistUI])

    const applyTheme = useCallback((nextTheme: 'dark' | 'light') => {
        setTheme(nextTheme)
        persistUI({...uiRef.current, theme: nextTheme})
    }, [persistUI])

    const applyFontSize = useCallback((nextSize: number) => {
        const clamped = clampFont(nextSize)
        setFontSize(clamped)
        persistUI({...uiRef.current, fontSize: clamped})
    }, [persistUI])

    const resetLayout = useCallback(() => {
        setSidebarWidth(DEFAULT_SIDEBAR_WIDTH)
        setDockWidth(DEFAULT_DOCK_WIDTH)
        setSplitPct(50)
        persistUI({...uiRef.current, sidebarWidth: DEFAULT_SIDEBAR_WIDTH, dockWidth: DEFAULT_DOCK_WIDTH})
    }, [persistUI])

    const loadProfiles = useCallback(() => { ListSSHProfiles().then(p => setProfiles(p ?? [])) }, [])
    const loadPlugins = useCallback(() => { ListPlugins().then(p => setPlugins(p ?? [])) }, [])

    useEffect(() => {
        ListDevices().then(d => setDevices(d ?? []))
        ListModules().then(setModules)
        SSHForwardList('').then(t => setTunnels(t ?? [])).catch(() => {})
        SessionLogList().then(l => setLogSessions(l ?? [])).catch(() => {})
        MCPStatus().then(setMcpStatus).catch(() => {})
        loadProfiles()
        loadPlugins()
        UISettings().then(u => {
            if (u?.fontSize) setFontSize(clampFont(u.fontSize))
            if (u?.dockWidth) setDockWidth(u.dockWidth)
            if (u?.sidebarWidth) setSidebarWidth(u.sidebarWidth)
            if (u?.language) setLang(detectLang(u.language))
            if (u?.theme === 'light' || u?.theme === 'dark') setTheme(u.theme)
        }).catch(() => {})
        // Pushed by the Go device registry whenever a device appears/disappears.
        const offDev = EventsOn('devices:changed', (list: device.Device[]) => {
            const next = list ?? []
            setDevices(next)
            // Drop stale "busy" hints when a serial port is unplugged.
            const ids = new Set(next.filter(d => d.kind === 'serial').map(d => d.id))
            setBusySerial(prev => prev.filter(id => ids.has(id)))
        })
        const offFwd = EventsOn('sshfwd:changed', (list: sshfwd.TunnelStatus[]) => {
            setTunnels(list ?? [])
        })
        const offLog = EventsOn('sessionlog:changed', (list: sessionlog.Status[]) => {
            setLogSessions(list ?? [])
        })
        const offScriptNotify = EventsOn('scripts:notify', (ev: {script: string, message: string, sessionId?: string}) => {
            setToast(`[${ev.script}] ${ev.message}`)
            if (ev.sessionId) setToastTabId(ev.sessionId)
        })
        const offMcpStatus = EventsOn('mcp:status', (s: mcp.StatusSnapshot) => {
            setMcpStatus(prev => {
                if (s && s.pendingCount > (prev?.pendingCount ?? 0)) {
                    setSideMode('agent')
                }
                return s
            })
        })
        const offTermOpened = EventsOn('term:opened', (ev: {info: {id: string, title: string, kind: string, machine: string}, fsId?: string, deviceId?: string, parentSessionId?: string, origin?: string, agentName?: string}) => {
            if (!ev?.info?.id) return
            const cur = tabsRef.current
            if (cur.some(x => x.id === ev.info.id || x.execSessionId === ev.info.id)) return
            // Attach AI Exec displays to their owning terminal tab when one is open,
            // instead of cluttering the top tab bar with extra bookmarks.
            if (ev.info.kind === 'exec') {
                const parent =
                    (ev.parentSessionId ? cur.find(x => x.id === ev.parentSessionId) : undefined) ??
                    (ev.deviceId ? cur.find(x => x.kind === 'adb' && x.deviceId === ev.deviceId && !x.exited) : undefined) ??
                    (ev.info.machine === 'local' ? cur.find(x => x.kind === 'local' && !x.exited) : undefined)
                if (parent) {
                    const next = cur.map(x => x.id === parent.id ? {...x, execSessionId: ev.info.id, execView: 'exec' as const} : x)
                    tabsRef.current = next
                    setTabs(next)
                    setActivePane(prev => parent.pane === 0 ? [parent.id, prev[1]] : [prev[0], parent.id])
                    setFocusedPane(parent.pane)
                    return
                }
            }
            const fsId = ev.fsId || (ev.info.kind === 'ssh' ? ev.info.id : ev.info.kind === 'local' ? localFsId(ev.info.id) : undefined)
            const next: Tab[] = [...cur, {
                id: ev.info.id,
                title: ev.info.title,
                kind: ev.info.kind,
                pane: 0,
                exited: false,
                localEcho: false,
                fsId,
                deviceId: ev.deviceId,
                machine: ev.info.machine,
                agentName: ev.agentName || 'Agent',
            }]
            tabsRef.current = next
            setTabs(next)
            setActivePane(prev => [ev.info.id, prev[1]])
            setFocusedPane(0)
        })
        return () => { offDev(); offFwd(); offLog(); offScriptNotify(); offMcpStatus(); offTermOpened() }
    }, [loadProfiles, loadPlugins])

    useEffect(() => {
        document.documentElement.style.setProperty('--term-font-size', `${fontSize}px`)
    }, [fontSize])

    useEffect(() => {
        document.documentElement.dataset.theme = theme
    }, [theme])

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

    // Ctrl + Mouse Wheel: prevent WebView2's page zoom and route to app font size
    // when Mouse Wheel Zoom is enabled in View / Settings.
    useEffect(() => {
        const onWheel = (e: WheelEvent) => {
            if (!(e.ctrlKey || e.metaKey)) return
            e.preventDefault()
            if (!uiRef.current.wheelZoom || e.deltaY === 0) return
            applyFontSize(uiRef.current.fontSize + (e.deltaY < 0 ? 1 : -1))
        }
        window.addEventListener('wheel', onWheel, {passive: false, capture: true})
        return () => window.removeEventListener('wheel', onWheel, {capture: true})
    }, [applyFontSize])

    useEffect(() => {
        if (!tabMenu) return
        const close = () => setTabMenu(null)
        window.addEventListener('click', close)
        window.addEventListener('blur', close)
        return () => { window.removeEventListener('click', close); window.removeEventListener('blur', close) }
    }, [tabMenu])

    useEffect(() => {
        if (!toast) { setToastTabId(null); return }
        const t = setTimeout(() => setToast(''), 5000)
        return () => clearTimeout(t)
    }, [toast])

    // Files dragged from the OS: onto a file panel -> upload/copy to that
    // folder; onto a terminal -> insert quoted file path(s) without pressing Enter.
    useEffect(() => {
        OnFileDrop((x, y, paths) => {
            if (!paths?.length) return
            const hit = document.elementFromPoint(x, y)
            const fsEl = hit?.closest<HTMLElement>('[data-fs-id]')
            if (fsEl) {
                apiFor(fsEl.dataset.fsId!).upload(paths, fsEl.dataset.fsCwd!).catch(e => setError(String(e)))
                return
            }
            const termEl = hit?.closest<HTMLElement>('[data-term-id]')
            if (termEl?.dataset.termId) {
                const sh = getShell(termEl.dataset.termId)
                if (!sh) return
                const flavor = termEl.dataset.termKind === 'local' ? shellFlavor(termEl.dataset.termTitle) : 'posix'
                sh.send(formatDroppedPaths(paths, flavor))
            }
        }, true)
        return () => OnFileDropOff()
    }, [])

    const isSplit = tabs.some(t => t.pane === 1)

    const activateTab = useCallback((id: string | null, pane: PaneId) => {
        setActivePane(prev => pane === 0 ? [id, prev[1]] : [prev[0], id])
        setFocusedPane(pane)
    }, [])

    const addTab = useCallback(({info, localEcho, fsId, deviceId}: Opened) => {
        if (info.kind === 'ssh') fsId = info.id
        if (info.kind === 'local') fsId = localFsId(info.id)
        if (deviceId) setBusySerial(prev => prev.filter(id => id !== deviceId))
        const pane: PaneId = tabs.some(t => t.pane === 1) ? focusedPane : 0
        setTabs(t => [...t, {id: info.id, title: info.title, kind: info.kind, pane, exited: false, localEcho: !!localEcho, fsId, deviceId, machine: info.machine}])
        setActivePane(prev => pane === 0 ? [info.id, prev[1]] : [prev[0], info.id])
        setFocusedPane(pane)
        setDialog(null)
        setError('')
    }, [tabs, focusedPane])

    const openLocal = useCallback(async () => {
        try {
            addTab({info: await OpenLocalShell(80, 24)})
        } catch (e) {
            setError(String(e))
        }
    }, [addTab])

    // Opens (or focuses) the built-in editor for a file.
    const openEditor = useCallback((sessionId: string, path: string, sudo = false) => {
        const existing = tabs.find(x => x.kind === 'editor' && x.sessionId === sessionId && x.path === path && !!x.sudo === sudo)
        if (existing) {
            activateTab(existing.id, existing.pane)
            return
        }
        const id = 'ed' + (++editorSeq)
        const pane: PaneId = tabs.some(t => t.pane === 1) ? focusedPane : 0
        setTabs(t => [...t, {id, kind: 'editor', title: (sudo ? 'sudo ' : '') + baseName(path), pane, exited: false, localEcho: false, sessionId, path, sudo}])
        setActivePane(prev => pane === 0 ? [id, prev[1]] : [prev[0], id])
        setFocusedPane(pane)
    }, [tabs, focusedPane, activateTab])

    // Opens (or focuses) the built-in image preview tab.
    const openPreview = useCallback((sessionId: string, path: string) => {
        const existing = tabs.find(x => x.kind === 'image' && x.sessionId === sessionId && x.path === path)
        if (existing) {
            activateTab(existing.id, existing.pane)
            return
        }
        const id = 'img' + (++editorSeq)
        const pane: PaneId = tabs.some(t => t.pane === 1) ? focusedPane : 0
        setTabs(t => [...t, {id, kind: 'image', title: baseName(path), pane, exited: false, localEcho: false, sessionId, path}])
        setActivePane(prev => pane === 0 ? [id, prev[1]] : [prev[0], id])
        setFocusedPane(pane)
    }, [tabs, focusedPane, activateTab])

    const setDirty = useCallback((id: string, dirty: boolean) => {
        setTabs(t => t.map(x => x.id === id && x.dirty !== dirty ? {...x, dirty} : x))
    }, [])

    // Fix active tab pointers whenever tabs are removed or moved between panes.
    const reconcileActive = useCallback((nextTabs: Tab[], preferred?: { pane: PaneId, id: string | null }) => {
        setActivePane(prev => {
            const next: [string | null, string | null] = [prev[0], prev[1]]
            if (preferred) next[preferred.pane] = preferred.id
            for (const p of [0, 1] as PaneId[]) {
                const inPane = nextTabs.filter(t => t.pane === p)
                if (next[p] !== null && !inPane.some(t => t.id === next[p])) {
                    next[p] = inPane.length ? inPane[inPane.length - 1].id : null
                }
            }
            return next
        })
        if (!nextTabs.some(t => t.pane === 1)) setFocusedPane(0)
    }, [])

    const closeTab = (id: string) => {
        const tab = tabs.find(x => x.id === id)
        if (!tab) return
        // Closing the last session of a file panel also closes its editors & previews.
        const lastOfPanel = tab.fsId && !tabs.some(x => x.id !== id && x.fsId === tab.fsId && !x.exited)
        const closing = tabs.filter(x => x.id === id || (lastOfPanel && (x.kind === 'editor' || x.kind === 'image') && x.sessionId === tab.fsId))
        if (closing.some(x => x.dirty) && !confirm(t('tab.discardConfirm'))) return
        if (tab.kind !== 'editor' && tab.kind !== 'image') {
            closeSession(id)
            if (tab.execSessionId) closeSession(tab.execSessionId)
        }
        const rest = tabs.filter(x => !closing.includes(x))
        setTabs(rest)
        reconcileActive(rest)
    }

    // Move a tab to another pane and/or before a target tab ID.
    const moveTab = useCallback((id: string, targetPane: PaneId, beforeId?: string) => {
        setTabs(prev => {
            const src = prev.find(t => t.id === id)
            if (!src) return prev
            const updated: Tab = {...src, pane: targetPane}
            const without = prev.filter(t => t.id !== id)
            let next: Tab[]
            if (beforeId && beforeId !== id) {
                const idx = without.findIndex(t => t.id === beforeId)
                next = idx >= 0 ? [...without.slice(0, idx), updated, ...without.slice(idx)] : [...without, updated]
            } else {
                next = [...without, updated]
            }
            reconcileActive(next, {pane: targetPane, id})
            setFocusedPane(targetPane)
            return next
        })
    }, [reconcileActive])

    const onExit = useCallback((id: string) => {
        setTabs(t => t.map(x => {
            if (x.id === id) return {...x, exited: true}
            if (x.execSessionId === id) return {...x, execSessionId: undefined, execView: 'shell'}
            return x
        }))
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
        if (!confirm(t('ssh.removeConfirm', {name: p.name}))) return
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

    const startDockResize = (e: React.MouseEvent) => {
        e.preventDefault()
        const startX = e.clientX
        const startW = dockWidth
        let latest = startW
        document.body.classList.add('resizing')
        const onMove = (ev: MouseEvent) => {
            const maxW = Math.max(320, Math.min(1200, window.innerWidth - 320))
            latest = Math.max(240, Math.min(maxW, Math.round(startW + (startX - ev.clientX))))
            setDockWidth(latest)
        }
        const onUp = () => {
            document.body.classList.remove('resizing')
            window.removeEventListener('mousemove', onMove)
            window.removeEventListener('mouseup', onUp)
            persistUI({...uiRef.current, dockWidth: latest})
        }
        window.addEventListener('mousemove', onMove)
        window.addEventListener('mouseup', onUp)
    }

    const startSplitResize = (e: React.MouseEvent) => {
        e.preventDefault()
        const rect = mainRef.current?.getBoundingClientRect()
        if (!rect || rect.width <= 0) return
        document.body.classList.add('resizing')
        const onMove = (ev: MouseEvent) => {
            const pct = ((ev.clientX - rect.left) / rect.width) * 100
            setSplitPct(Math.max(20, Math.min(80, Math.round(pct * 10) / 10)))
        }
        const onUp = () => {
            document.body.classList.remove('resizing')
            window.removeEventListener('mousemove', onMove)
            window.removeEventListener('mouseup', onUp)
        }
        window.addEventListener('mousemove', onMove)
        window.addEventListener('mouseup', onUp)
    }

    const serial = devices.filter(d => d.kind === 'serial')
    const adb = devices.filter(d => d.kind === 'adb')
    const enabled = (id: string) => modules.find(m => m.id === id)?.enabled ?? false

    const focusedTabId = activePane[focusedPane]
    const focusedTab = tabs.find(t => t.id === focusedTabId) ?? null
    useEffect(() => {
        if (focusedTab && focusedTab.kind !== 'editor' && focusedTab.kind !== 'image') setLastTerm(focusedTab.id)
    }, [focusedTab])

    const termTabs = tabs.filter(t => t.kind !== 'editor' && t.kind !== 'image')
    const currentTerm = termTabs.some(t => t.id === lastTerm) ? lastTerm : null
    const pluginsOn = enabled('plugins')
    const sysmonOn = enabled('sysmon')
    const showSysmonPanel = sysmonOn && sysmonOpen
    const showPluginsPanel = pluginsOn && dockOpen
    const rightRailVisible = showSysmonPanel || showPluginsPanel
    const activePlugins = pluginsOn ? plugins.filter(p => p.enabled) : []

    // One file panel per SSH tab (needs SFTP), per ADB device with an open
    // shell (needs ADB), and per Local Shell tab (needs Local Shell).
    const panels = new Map<string, string>() // fsId -> title
    for (const t of tabs) {
        if (!t.fsId || t.exited) continue
        if (t.kind === 'ssh' && enabled('sftp')) panels.set(t.fsId, t.title)
        if (t.kind === 'adb' && enabled('adb') && !panels.has(t.fsId)) panels.set(t.fsId, t.title)
        if (t.kind === 'local' && enabled('localshell')) panels.set(t.fsId, t.title)
    }

    // The history panel shows the last focused terminal's machine.
    const historyTab = termTabs.find(t => t.id === currentTerm && !t.exited)

    // The terminal a panel's "cd"/"follow" buttons talk to: the last
    // focused terminal on that panel, else its newest live one.
    const panelTerm = (fsId: string) => {
        const live = termTabs.filter(t => t.fsId === fsId && !t.exited)
        return (live.find(t => t.id === lastTerm) ?? live[live.length - 1])?.id
    }

    // File panel follows whichever pane/tab currently has focus!
    const shownPanel = (() => {
        const id = (focusedTab?.kind === 'editor' || focusedTab?.kind === 'image') ? focusedTab.sessionId : focusedTab?.fsId
        return id && panels.has(id) ? id : null
    })()

    // Live SSH session currently focused (for the Tunnels sidebar view).
    const focusedSSHSession = (() => {
        const id = (focusedTab?.kind === 'editor' || focusedTab?.kind === 'image') ? focusedTab.sessionId : (focusedTab?.kind === 'ssh' && !focusedTab.exited ? focusedTab.id : null)
        return id && tabs.some(x => x.id === id && x.kind === 'ssh' && !x.exited) ? id : null
    })()

    // Session shown in System Monitor: live SSH session, or "local" when on
    // a Local Shell tab (or its editor/preview) or Home.
    const focusedMonitorSession = (() => {
        if (focusedSSHSession) return focusedSSHSession
        if (!focusedTab) return 'local'
        if (focusedTab.kind === 'local' && !focusedTab.exited) return 'local'
        if ((focusedTab.kind === 'editor' || focusedTab.kind === 'image') && focusedTab.sessionId?.startsWith('local:')) return 'local'
        return null
    })()
    const fwdOn = enabled('sshfwd')
    const scriptsOn = enabled('scripts')
    const mcpOn = enabled('mcp')
    const canTunnels = !!focusedSSHSession && fwdOn
    const effectiveSideMode: 'main' | 'tunnels' | 'scripts' | 'agent' =
        sideMode === 'tunnels' && !canTunnels ? 'main' :
        sideMode === 'scripts' && !scriptsOn ? 'main' :
        sideMode
    const showSSHTunnels = canTunnels && effectiveSideMode === 'tunnels'
    const showScripts = scriptsOn && effectiveSideMode === 'scripts'
    const showAgent = effectiveSideMode === 'agent'
    const showHomePane = !shownPanel && !showSSHTunnels && !showScripts && !showAgent
    const showSideTabs = true
    const focusedTunnelCount = focusedSSHSession ? tunnels.filter(x => x.sessionId === focusedSSHSession).length : 0

    const markSerialBusy = useCallback((portId: string, busy: boolean) => {
        setBusySerial(prev => busy ? (prev.includes(portId) ? prev : [...prev, portId]) : prev.filter(id => id !== portId))
    }, [])

    // Clicking an active status pill focuses one of that device/profile's live
    // tabs (cycling through them when multiple tabs are open).
    const focusLiveTab = useCallback((live: Tab[]) => {
        if (live.length === 0) return
        const idx = live.findIndex(x => x.id === focusedTabId)
        const target = live[(idx + 1) % live.length]
        activateTab(target.id, target.pane)
    }, [focusedTabId, activateTab])

    const startSessionLog = useCallback(async (tab: Tab, stripAnsi: boolean, withTimestamps: boolean) => {
        const safe = (tab.title || tab.kind).replace(/[^a-zA-Z0-9._-]+/g, '_')
        const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
        try {
            const st = await SessionLogStartPick(tab.id, `${safe}-${stamp}.log`, stripAnsi, withTimestamps)
            if (st?.path) setToast(t('log.started', {path: st.path}))
        } catch (e) {
            setError(String(e))
        }
    }, [t])

    const stopSessionLog = useCallback(async (tabId: string) => {
        try {
            await SessionLogStop(tabId)
            setToast(t('log.stopped'))
        } catch (e) {
            setError(String(e))
        }
    }, [t])

    const pane0Tabs = tabs.filter(t => t.pane === 0)
    const pane1Tabs = tabs.filter(t => t.pane === 1)

    const paneStyleFor = (pane: PaneId): CSSProperties => {
        if (!isSplit) return {left: 0, width: '100%'}
        if (pane === 0) return {left: 0, width: `calc(${splitPct}% - 2px)`}
        return {left: `calc(${splitPct}% + 2px)`, width: `calc(${100 - splitPct}% - 2px)`}
    }

    const renderTabStrip = (pane: PaneId, list: Tab[]) => {
        const activeId = activePane[pane]
        const isFocused = focusedPane === pane
        return (
            <div className={'tabs' + (isSplit && isFocused ? ' pane-focused' : '')}
                 style={isSplit ? (pane === 0 ? {flex: `0 0 calc(${splitPct}% - 2px)`} : {flex: 1}) : {flex: 1}}
                 onMouseDown={() => setFocusedPane(pane)}
                 onDragOver={e => { if (dragTab) e.preventDefault() }}
                 onDrop={e => {
                     e.preventDefault()
                     if (dragTab) moveTab(dragTab, pane)
                     setDragTab(null); setDragOverTab(null); setDragOverSplit(false)
                 }}>
                {pane === 0 && (
                    <div className={'tab home' + (activeId === null ? ' active' : '')}
                         onClick={() => activateTab(null, 0)}
                         title={t('home.tabTip')}>
                        <HomeIcon/> {t('home.tab')}
                    </div>
                )}
                <div className="tabs-list"
                     onWheel={e => {
                         const el = e.currentTarget
                         if (el.scrollHeight > el.clientHeight) {
                             e.preventDefault()
                             el.scrollTop += e.deltaY
                         }
                     }}>
                {list.map(tab => (
                    <div key={tab.id}
                         draggable
                         className={'tab' + (tab.id === activeId ? ' active' : '') + (tab.exited ? ' exited' : '') +
                             (dragOverTab === tab.id ? ' drag-over' : '')}
                         onClick={() => activateTab(tab.id, pane)}
                         onContextMenu={e => {
                             e.preventDefault()
                             setTabMenu({x: e.clientX, y: e.clientY, tabId: tab.id})
                         }}
                         onDragStart={e => {
                             setDragTab(tab.id)
                             e.dataTransfer.effectAllowed = 'move'
                             e.dataTransfer.setData('text/plain', tab.id)
                         }}
                         onDragOver={e => {
                             if (!dragTab || dragTab === tab.id) return
                             e.preventDefault()
                             e.stopPropagation()
                             setDragOverTab(tab.id)
                         }}
                         onDragLeave={() => { if (dragOverTab === tab.id) setDragOverTab(null) }}
                         onDrop={e => {
                             e.preventDefault()
                             e.stopPropagation()
                             if (dragTab && dragTab !== tab.id) moveTab(dragTab, pane, tab.id)
                             setDragTab(null); setDragOverTab(null); setDragOverSplit(false)
                         }}
                         onDragEnd={() => { setDragTab(null); setDragOverTab(null); setDragOverSplit(false) }}
                         title={tab.path ?? tab.title}>
                        <span className={'kind kind-' + tab.kind}>{tab.kind === 'editor' ? 'edit' : tab.kind === 'image' ? 'img' : tab.kind}</span>
                        {tab.agentName && (
                            <span title={`Opened by ${tab.agentName}`} style={{
                                fontSize: 10, padding: '0 4px', borderRadius: 3, marginRight: 2,
                                background: 'rgba(88,166,255,0.22)', color: '#58a6ff', fontWeight: 600,
                            }}>AI</span>
                        )}
                        {logSessions.some(l => l.sessionId === tab.id) && (
                            <span className="rec-dot" title={t('log.recordingTip', {path: logSessions.find(l => l.sessionId === tab.id)?.path ?? ''})}>●</span>
                        )}
                        {tab.title}
                        {tab.dirty && <span className="dirty" title={t('tab.unsaved')}>●</span>}
                        <button className="close" onClick={e => { e.stopPropagation(); closeTab(tab.id) }}>×</button>
                    </div>
                ))}
                </div>
                {pane === 0 && activeId !== null && (
                    <button className="tab-tool" title={t('tab.splitRight')}
                            onClick={e => { e.stopPropagation(); moveTab(activeId, 1) }}>
                        <SplitRightIcon/>
                    </button>
                )}
                {pane === 1 && activeId !== null && (
                    <button className="tab-tool" title={t('tab.splitLeft')}
                            onClick={e => { e.stopPropagation(); moveTab(activeId, 0) }}>
                        <SplitLeftIcon/>
                    </button>
                )}
            </div>
        )
    }

    const menuTab = tabMenu ? tabs.find(t => t.id === tabMenu.tabId) ?? null : null

    return (
        <I18nContext.Provider value={{lang, setLang: applyLang, t}}>
        <div className="app-shell">
            <MenuBar
                canLocal={enabled('localshell')}
                canSSH={enabled('ssh')}
                canCloseTab={focusedTab !== null}
                canSplit={focusedTab !== null}
                editorFocused={focusedTab?.kind === 'editor'}
                termFocused={focusedTab !== null && focusedTab.kind !== 'editor' && focusedTab.kind !== 'image'}
                pluginsEnabled={pluginsOn}
                activePluginCount={activePlugins.length}
                dockOpen={dockOpen}
                sysmonEnabled={sysmonOn}
                sysmonOpen={sysmonOpen}
                fontSize={fontSize}
                theme={theme}
                wheelZoom={wheelZoom}
                timestamps={timestamps}
                onToggleTimestamps={toggleTimestamps}
                onNewLocal={openLocal}
                onNewSSH={() => setDialog({type: 'ssh'})}
                onCloseTab={() => { if (focusedTab) closeTab(focusedTab.id) }}
                onSplitTab={() => { if (focusedTab) moveTab(focusedTab.id, focusedTab.pane === 0 ? 1 : 0) }}
                onEditorAction={a => { if (focusedTab?.kind === 'editor') editorActions.current.get(focusedTab.id)?.(a) }}
                onTermAction={a => { if (focusedTab && focusedTab.kind !== 'editor' && focusedTab.kind !== 'image') termActions.current.get(focusedTab.id)?.(a) }}
                onToggleDock={() => setDockOpen(o => !o)}
                onToggleSysmon={() => setSysmonOpen(o => !o)}
                onToggleTheme={() => applyTheme(theme === 'dark' ? 'light' : 'dark')}
                onToggleWheelZoom={() => updateWheelZoom(!wheelZoom)}
                onZoomIn={() => applyFontSize(fontSize + 1)}
                onZoomOut={() => applyFontSize(fontSize - 1)}
                onZoomReset={() => applyFontSize(DEFAULT_FONT_SIZE)}
                onOpenSettings={tab => setDialog({type: 'settings', tab})}
            />

            <div className="layout">
                <aside className="sidebar" style={{width: sidebarWidth}}>
                    {showSideTabs && (
                        <div className="sidebar-mode-tabs">
                            <button className={effectiveSideMode === 'main' ? 'active' : ''}
                                    onClick={() => setSideMode('main')}>
                                {shownPanel ? t('side.files') : t('home.tab')}
                            </button>
                            {canTunnels && (
                                <button className={effectiveSideMode === 'tunnels' ? 'active' : ''}
                                        onClick={() => setSideMode('tunnels')}>
                                    {t('side.tunnels')} {focusedTunnelCount > 0 && <span className="count">{focusedTunnelCount}</span>}
                                </button>
                            )}
                            {scriptsOn && (
                                <button className={effectiveSideMode === 'scripts' ? 'active' : ''}
                                        onClick={() => setSideMode('scripts')}>
                                    {t('side.scripts')}
                                </button>
                            )}
                            <button className={effectiveSideMode === 'agent' ? 'active' : ''}
                                    onClick={() => setSideMode('agent')}>
                                {t('side.agent')}
                                {(mcpStatus?.pendingCount ?? 0) > 0 && (
                                    <span className="count" style={{background: '#f0b429', color: '#000'}}>{mcpStatus!.pendingCount}</span>
                                )}
                                {(mcpStatus?.pendingCount ?? 0) === 0 && (mcpStatus?.activeCount ?? 0) > 0 && (
                                    <span className="count">{mcpStatus!.activeCount}</span>
                                )}
                            </button>
                        </div>
                    )}
                    {[...panels].map(([fsId, title]) => (
                        <FilePanel key={fsId} fsId={fsId} title={title} terminalId={panelTerm(fsId)}
                                   visible={shownPanel === fsId && effectiveSideMode === 'main'}
                                   onEdit={openEditor} onPreview={openPreview}/>
                    ))}
                    {canTunnels && (
                        <TunnelPanel sessionId={focusedSSHSession!} tunnels={tunnels}
                                     visible={showSSHTunnels} onNotify={setToast}/>
                    )}
                    {scriptsOn && (
                        <ScriptsPanel terminalId={currentTerm} visible={showScripts} onEdit={openEditor} onNotify={setToast}/>
                    )}
                    <AgentPanel
                        enabled={mcpOn}
                        visible={showAgent}
                        onToggleModule={on => { SetModuleEnabled('mcp', on).then(setModules).catch(e => setError(String(e))) }}
                        onFocusSession={sid => {
                            const target = tabs.find(x => x.id === sid)
                            if (target) { activateTab(target.id, target.pane); return }
                            const owner = tabs.find(x => x.execSessionId === sid)
                            if (owner) {
                                setTabs(prev => prev.map(x => x.id === owner.id ? {...x, execView: 'exec'} : x))
                                activateTab(owner.id, owner.pane)
                            }
                        }}
                        onNotify={setToast}
                    />

                    <div className="home-pane" style={{display: showHomePane ? 'flex' : 'none'}}>
                        <section>
                            <h3>{t('home.sessions')}</h3>
                            <button className="action" disabled={!enabled('localshell')} onClick={openLocal}>{t('home.localShell')}</button>
                            <button className="action" disabled={!enabled('ssh')} onClick={() => setDialog({type: 'ssh'})}>{t('home.ssh')}</button>
                        </section>

                        {enabled('ssh') && (
                            <section>
                                <h3 className="sec-head-row">
                                    <span>{t('home.savedSSH')} <span className="count">{profiles.length}</span></span>
                                    <button className="sec-head-btn" title={t('ssh.importTip')}
                                            onClick={() => setDialog({type: 'sshImport'})}>{t('ssh.importShort')}</button>
                                </h3>
                                {profiles.length > 4 && (
                                    <input className="ssh-search" value={sshFilter} onChange={e => setSshFilter(e.target.value)}
                                           placeholder={t('ssh.searchPh')} spellCheck={false}/>
                                )}
                                {(() => {
                                    const q = sshFilter.trim().toLowerCase()
                                    const shown = q ? profiles.filter(p =>
                                        p.name.toLowerCase().includes(q) ||
                                        p.host.toLowerCase().includes(q) ||
                                        (p.user ?? '').toLowerCase().includes(q) ||
                                        (p.group ?? '').toLowerCase().includes(q) ||
                                        (p.tags ?? []).some(tag => tag.toLowerCase().includes(q))
                                    ) : profiles
                                    const groups = new Map<string, config.SSHProfile[]>()
                                    for (const p of shown) {
                                        const g = p.group?.trim() || ''
                                        const arr = groups.get(g) ?? []
                                        arr.push(p)
                                        groups.set(g, arr)
                                    }
                                    const ordered = [...groups.entries()].sort((a, b) => {
                                        if (a[0] === '') return -1
                                        if (b[0] === '') return 1
                                        return a[0].localeCompare(b[0])
                                    })
                                    const renderProfile = (p: config.SSHProfile) => {
                                        const machine = `${p.user}@${p.host}:${p.port || 22}`
                                        const live = tabs.filter(x => x.kind === 'ssh' && !x.exited && x.machine === machine)
                                        const liveIds = new Set(live.map(x => x.id))
                                        const fwdCount = tunnels.filter(x => liveIds.has(x.sessionId)).length
                                        return (
                                            <div className={'device clickable' + (live.length > 0 ? ' is-active' : '')}
                                                 key={p.id} title={`${p.user}@${p.host}:${p.port || 22} — ${t('home.clickNewTab')}`}
                                                 onClick={() => setDialog({type: 'ssh', profile: p})}>
                                                <ServerIcon/>
                                                <span className="grow ssh-item-label">
                                                    <span>{p.name}</span>
                                                    {p.tags && p.tags.length > 0 && (
                                                        <span className="ssh-tags">
                                                            {p.tags.map(tag => <span key={tag} className="ssh-tag">{tag}</span>)}
                                                        </span>
                                                    )}
                                                </span>
                                                {fwdCount > 0 && (
                                                    <span className="status-pill tunnel" title={t('fwd.activeTip', {count: fwdCount})}>
                                                        <TunnelIcon/>{fwdCount}
                                                    </span>
                                                )}
                                                {live.length > 0 && (
                                                    <button className="status-pill active"
                                                            title={t('home.activeTabsTip', {count: live.length})}
                                                            onClick={e => { e.stopPropagation(); focusLiveTab(live) }}>
                                                        <span className="dot ok"/>{live.length}
                                                    </button>
                                                )}
                                                <button className="close small" title={t('home.remove')}
                                                        onClick={e => { e.stopPropagation(); deleteProfile(p) }}>×</button>
                                            </div>
                                        )
                                    }
                                    return ordered.map(([g, list]) => {
                                        if (!g) return <div key="__ungrouped">{list.map(renderProfile)}</div>
                                        const closed = !q && collapsedGroups.has(g)
                                        return (
                                            <div key={g} className="ssh-group-block">
                                                <button className="ssh-group-head" onClick={() => toggleSshGroup(g)}>
                                                    <span>{closed ? '▸' : '▾'}</span>
                                                    <span className="grow">{g}</span>
                                                    <span className="count">{list.length}</span>
                                                </button>
                                                {!closed && <div className="ssh-group-items">{list.map(renderProfile)}</div>}
                                            </div>
                                        )
                                    })
                                })()}
                            </section>
                        )}

                        {enabled('serial') && (
                            <section>
                                <h3>{t('home.serial')} <span className="count">{serial.length}</span></h3>
                                {serial.length === 0 && <div className="empty">{t('home.noSerial')}</div>}
                                {serial.map(d => {
                                    const live = tabs.filter(x => x.kind === 'serial' && !x.exited && x.deviceId === d.id)
                                    const isBusy = live.length === 0 && busySerial.includes(d.id)
                                    return (
                                        <div className={'device clickable' + (live.length > 0 ? ' is-active' : '')}
                                             key={d.id} title={isBusy ? t('home.serialBusyTip') : t('home.clickConnect')}
                                             onClick={() => setDialog({type: 'serial', dev: d})}>
                                            <SerialIcon/>
                                            <span className="grow">{d.name}</span>
                                            {live.length > 0 && (
                                                <button className="status-pill active"
                                                        title={t('home.activeTabsTip', {count: live.length})}
                                                        onClick={e => { e.stopPropagation(); focusLiveTab(live) }}>
                                                    <span className="dot ok"/>{live.length}
                                                </button>
                                            )}
                                            {isBusy && (
                                                <span className="status-pill warn" title={t('home.serialBusyTip')}>
                                                    {t('home.serialBusy')}
                                                </span>
                                            )}
                                        </div>
                                    )
                                })}
                            </section>
                        )}

                        {enabled('adb') && (
                            <section>
                                <h3>{t('home.adb')} <span className="count">{adb.length}</span></h3>
                                {adb.length === 0 && <div className="empty">{t('home.noADB')}</div>}
                                {adb.map(d => {
                                    const live = tabs.filter(x => x.kind === 'adb' && !x.exited && x.fsId === adbFsId(d.id))
                                    const ready = d.state === 'device'
                                    return (
                                        <div className={'device clickable' + (live.length > 0 ? ' is-active' : '')}
                                             key={d.id} title={t('home.clickOptions')}
                                             onClick={() => setDialog({type: 'adb', dev: d})}>
                                            <PhoneIcon/>
                                            <span className="grow">{d.name}</span>
                                            {!ready && <span className="status-pill warn">{d.state}</span>}
                                            {ready && live.length > 0 && (
                                                <button className="status-pill active"
                                                        title={t('home.activeTabsTip', {count: live.length})}
                                                        onClick={e => { e.stopPropagation(); focusLiveTab(live) }}>
                                                    <span className="dot ok"/>{live.length}
                                                </button>
                                            )}
                                        </div>
                                    )
                                })}
                            </section>
                        )}
                    </div>

                    {enabled('history') && (
                        <HistoryPanel machine={historyTab?.machine}
                                      onType={cmd => { if (historyTab) getShell(historyTab.id)?.type(cmd) }}/>
                    )}
                    <div className="resize-handle right" title={t('resize.tip')}
                         onMouseDown={startSidebarResize}
                         onDoubleClick={() => {
                             setSidebarWidth(DEFAULT_SIDEBAR_WIDTH)
                             persistUI({...uiRef.current, sidebarWidth: DEFAULT_SIDEBAR_WIDTH})
                         }}/>
                </aside>

                <main className="main" ref={mainRef}>
                    <div className="panes-headers">
                        {renderTabStrip(0, pane0Tabs)}
                        {isSplit && <div className="split-header-sep"/>}
                        {isSplit && renderTabStrip(1, pane1Tabs)}
                    </div>
                    {error && <div className="error" onClick={() => setError('')}>{error}</div>}
                    <div className="terms">
                        {activePane[0] === null && (
                            <div className="welcome" style={paneStyleFor(0)} onMouseDown={() => setFocusedPane(0)}>
                                <p>{t('home.welcome')}</p>
                                <div className="welcome-actions">
                                    <button className="action" disabled={!enabled('localshell')} onClick={openLocal}>{t('home.localShell')}</button>
                                    <button className="action" disabled={!enabled('ssh')} onClick={() => setDialog({type: 'ssh'})}>{t('home.ssh')}</button>
                                </div>
                            </div>
                        )}
                        {tabs.map(t => {
                            const visible = activePane[t.pane] === t.id
                            const focused = visible && focusedPane === t.pane
                            const style = paneStyleFor(t.pane)
                            return t.kind === 'editor' ? (
                                <EditorTab key={t.id} tabId={t.id} sessionId={t.sessionId!} path={t.path!} sudo={t.sudo}
                                           visible={visible} focused={focused} theme={theme} style={style}
                                           onFocus={() => setFocusedPane(t.pane)}
                                           onRegisterActions={registerEditorActions}
                                           onDirty={setDirty}/>
                            ) : t.kind === 'image' ? (
                                <ImageTab key={t.id} sessionId={t.sessionId!} path={t.path!}
                                          visible={visible} style={style}
                                          onFocus={() => setFocusedPane(t.pane)}
                                          onEditText={() => openEditor(t.sessionId!, t.path!)}/>
                            ) : (
                                (() => {
                                    const activeLog = logSessions.find(l => l.sessionId === t.id)
                                    const hasExec = Boolean(t.execSessionId)
                                    const showExec = hasExec && t.execView === 'exec'
                                    const innerStyle: CSSProperties = hasExec ? {left: 0, width: '100%'} : style
                                    const shellView = (
                                        <TerminalView key={t.id} id={t.id} title={t.title} kind={t.kind} machine={t.machine} historyOn={enabled('history')}
                                                      logEnabled={enabled('sessionlog')} logPath={activeLog?.path}
                                                      onStartLog={(strip, ts) => startSessionLog(t, strip, ts)}
                                                      onStopLog={() => stopSessionLog(t.id)}
                                                      onRevealLog={activeLog ? () => { RevealPath(activeLog.path).catch(() => {}) } : undefined}
                                                      onNotify={setToast}
                                                      visible={visible && !showExec} focused={focused && !showExec}
                                                      fontSize={fontSize} theme={theme} copyOnSelect={copyOnSelect} timestamps={timestamps} style={innerStyle}
                                                      onFocus={() => setFocusedPane(t.pane)}
                                                      onRegisterActions={registerTermActions}
                                                      localEcho={t.localEcho} onExit={onExit}/>
                                    )
                                    if (!hasExec) return shellView
                                    return (
                                        <div key={t.id} className="term-subwrap"
                                             style={{...style, display: visible ? 'flex' : 'none'}}
                                             onMouseDown={() => setFocusedPane(t.pane)}>
                                            <div className="term-subbar">
                                                <button className={'term-subtab' + (!showExec ? ' active' : '')}
                                                        onClick={() => setTabs(prev => prev.map(x => x.id === t.id ? {...x, execView: 'shell'} : x))}>
                                                    Shell
                                                </button>
                                                <button className={'term-subtab' + (showExec ? ' active' : '')}
                                                        onClick={() => setTabs(prev => prev.map(x => x.id === t.id ? {...x, execView: 'exec'} : x))}>
                                                    <span className="term-subtab-ai">AI</span> Exec
                                                </button>
                                                <span className="tabs-spacer"/>
                                                <button className="close" title="Close AI Exec view"
                                                        onClick={e => {
                                                            e.stopPropagation()
                                                            const eid = t.execSessionId
                                                            if (eid) closeSession(eid)
                                                            setTabs(prev => prev.map(x => x.id === t.id ? {...x, execSessionId: undefined, execView: 'shell'} : x))
                                                        }}>×</button>
                                            </div>
                                            <div className="term-subbody">
                                                {shellView}
                                                <TerminalView key={t.execSessionId} id={t.execSessionId!} title={'AI Exec · ' + t.title} kind="exec" machine={t.machine}
                                                              historyOn={false} logEnabled={false}
                                                              onNotify={setToast}
                                                              visible={visible && showExec} focused={focused && showExec}
                                                              fontSize={fontSize} theme={theme} copyOnSelect={copyOnSelect} timestamps={timestamps} style={innerStyle}
                                                              onFocus={() => setFocusedPane(t.pane)}
                                                              onRegisterActions={registerTermActions}
                                                              localEcho={false} onExit={onExit}/>
                                            </div>
                                        </div>
                                    )
                                })()
                            )
                        })}
                        {isSplit && (
                            <div className="split-divider" style={{left: `calc(${splitPct}% - 2px)`}}
                                 title={t('split.tip')}
                                 onMouseDown={startSplitResize}
                                 onDoubleClick={() => setSplitPct(50)}/>
                        )}
                        {!isSplit && dragTab && (
                            <div className={'split-dropzone' + (dragOverSplit ? ' over' : '')}
                                 onDragOver={e => { e.preventDefault(); setDragOverSplit(true) }}
                                 onDragLeave={() => setDragOverSplit(false)}
                                 onDrop={e => {
                                     e.preventDefault()
                                     if (dragTab) moveTab(dragTab, 1)
                                     setDragTab(null); setDragOverTab(null); setDragOverSplit(false)
                                 }}>
                                {t('tab.dropSplit')}
                            </div>
                        )}
                    </div>
                    {toast && (
                        <div className="toast" onClick={() => {
                            if (toastTabId) {
                                const target = tabs.find(x => x.id === toastTabId)
                                if (target) activateTab(target.id, target.pane)
                            }
                            setToast('')
                        }}>{toast}</div>
                    )}
                </main>

                {(pluginsOn || sysmonOn) && (
                    <aside className="dock" style={{display: rightRailVisible ? 'flex' : 'none', width: dockWidth}}>
                        <div className="resize-handle left" title={t('resize.tip')}
                             onMouseDown={startDockResize}
                             onDoubleClick={() => {
                                 setDockWidth(DEFAULT_DOCK_WIDTH)
                                 persistUI({...uiRef.current, dockWidth: DEFAULT_DOCK_WIDTH})
                             }}/>
                        {sysmonOn && (
                            <SysMonPanel sessionId={focusedMonitorSession} visible={showSysmonPanel}
                                         styleMode={sysmonStyle}
                                         onToggleStyle={() => updateSysmonStyle(sysmonStyle === 'rings' ? 'cards' : 'rings')}
                                         onHide={() => setSysmonOpen(false)}/>
                        )}
                        {pluginsOn && (
                            <PluginDock plugins={activePlugins} visible={showPluginsPanel} fontSize={fontSize} lang={lang} theme={theme} width={dockWidth}
                                        onResize={setDockWidth}
                                        onResizeEnd={w => persistUI({...uiRef.current, dockWidth: w})}
                                        onResetWidth={() => {
                                            setDockWidth(DEFAULT_DOCK_WIDTH)
                                            persistUI({...uiRef.current, dockWidth: DEFAULT_DOCK_WIDTH})
                                        }}
                                        onWheelZoom={delta => { if (uiRef.current.wheelZoom) applyFontSize(uiRef.current.fontSize + delta) }}
                                        onHide={() => setDockOpen(false)}
                                        sessions={termTabs.map(t => ({id: t.id, kind: t.kind, title: t.title, exited: t.exited}))}
                                        activeId={currentTerm}
                                        onOpenLLMSettings={() => setDialog({type: 'llm'})}
                                        onOpenPluginSettings={() => setDialog({type: 'settings', tab: 'plugins'})}
                                        notify={setToast}/>
                        )}
                    </aside>
                )}
            </div>

            {menuTab && tabMenu && (
                <ContextMenu x={tabMenu.x} y={tabMenu.y}>
                    <div onClick={() => moveTab(menuTab.id, menuTab.pane === 0 ? 1 : 0)}>
                        {menuTab.pane === 0 ? t('tab.moveRight') : t('tab.moveLeft')}
                    </div>
                    <div className="sep"/>
                    <div className="danger" onClick={() => closeTab(menuTab.id)}>{t('tab.close')}</div>
                </ContextMenu>
            )}

            {dialog?.type === 'serial' && <SerialDialog dev={dialog.dev} onOpen={addTab} onBusy={markSerialBusy} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'adb' && <ADBDialog dev={dialog.dev} onOpen={addTab} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'ssh' && <SSHDialog profile={dialog.profile} onOpen={addTab} onSaved={loadProfiles} onNotify={setToast} onClose={() => setDialog(null)}/>}
            {dialog?.type === 'sshImport' && (
                <SSHImportDialog
                    existingNames={new Set(profiles.map(p => p.name.toLowerCase()))}
                    onImported={n => { loadProfiles(); setToast(t('ssh.importedToast', {count: n})) }}
                    onClose={() => setDialog(null)}
                />
            )}
            {dialog?.type === 'llm' && <LLMSettingsDialog onClose={() => setDialog(null)}/>}
            {dialog?.type === 'settings' && (
                <SettingsDialog
                    initialTab={dialog.tab}
                    fontSize={fontSize}
                    theme={theme}
                    wheelZoom={wheelZoom}
                    copyOnSelect={copyOnSelect}
                    sysmonStyle={sysmonStyle}
                    sidebarWidth={sidebarWidth}
                    dockWidth={dockWidth}
                    modules={modules}
                    plugins={plugins}
                    pluginsEnabled={pluginsOn}
                    onFontSizeChange={applyFontSize}
                    onThemeChange={applyTheme}
                    onWheelZoomChange={updateWheelZoom}
                    onCopyOnSelectChange={updateCopyOnSelect}
                    onSysmonStyleChange={updateSysmonStyle}
                    onResetLayout={resetLayout}
                    onToggleModule={toggleModule}
                    onPluginsChange={loadPlugins}
                    onOpenLLMSettings={() => setDialog({type: 'llm'})}
                    onBackupImported={() => {
                        loadProfiles()
                        UISettings().then(u => {
                            if (u?.fontSize) setFontSize(clampFont(u.fontSize))
                            if (u?.dockWidth) setDockWidth(u.dockWidth)
                            if (u?.sidebarWidth) setSidebarWidth(u.sidebarWidth)
                            if (u?.language) setLang(detectLang(u.language))
                            if (u?.theme === 'light' || u?.theme === 'dark') setTheme(u.theme)
                        }).catch(() => {})
                    }}
                    onError={setError}
                    onClose={() => setDialog(null)}
                />
            )}
        </div>
        </I18nContext.Provider>
    )
}
