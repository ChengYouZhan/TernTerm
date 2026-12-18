import {useEffect, useState} from 'react'
import {ApplyUpdate, AppVersion, BackupExportPick, BackupImportPick, CheckForUpdate, CLIPathStatus, DisableCLIPath, EnableCLIPath} from '../wailsjs/go/main/App'
import {BrowserOpenURL, EventsOn} from '../wailsjs/runtime/runtime'
import {clipath, module, plugin, updater, version} from '../wailsjs/go/models'
import {fmtBytes} from './Transfers'
import {PluginsPanel} from './plugins/PluginSettings'
import {SysMonStyle} from './SysMonPanel'
import {Lang, LANG_LABELS, useI18n} from './i18n'
import logo from './assets/logo.svg'

export type SettingsTab = 'appearance' | 'modules' | 'plugins' | 'about'

export const DEFAULT_FONT_SIZE = 14
export const MIN_FONT_SIZE = 8
export const MAX_FONT_SIZE = 32

type Props = {
    initialTab: SettingsTab
    fontSize: number
    theme: 'dark' | 'light'
    wheelZoom: boolean
    copyOnSelect: boolean
    sysmonStyle: SysMonStyle
    sidebarWidth: number
    dockWidth: number
    modules: module.Info[]
    plugins: plugin.Info[]
    pluginsEnabled: boolean
    onFontSizeChange: (size: number) => void
    onThemeChange: (theme: 'dark' | 'light') => void
    onWheelZoomChange: (on: boolean) => void
    onCopyOnSelectChange: (on: boolean) => void
    onSysmonStyleChange: (style: SysMonStyle) => void
    onResetLayout: () => void
    onToggleModule: (m: module.Info) => void
    onPluginsChange: () => void
    onOpenLLMSettings: () => void
    onBackupImported?: () => void
    onError: (e: string) => void
    onClose: () => void
}

type UpdateProgress = {
    stage: string
    bytes: number
    total: number
    message?: string
}

export default function SettingsDialog({
    initialTab, fontSize, theme, wheelZoom, copyOnSelect, sysmonStyle, sidebarWidth, dockWidth,
    modules, plugins, pluginsEnabled,
    onFontSizeChange, onThemeChange, onWheelZoomChange, onCopyOnSelectChange, onSysmonStyleChange, onResetLayout,
    onToggleModule, onPluginsChange, onOpenLLMSettings, onBackupImported, onError, onClose,
}: Props) {
    const {lang, setLang, t} = useI18n()
    const [tab, setTab] = useState<SettingsTab>(initialTab)
    const [ver, setVer] = useState<version.Info | null>(null)
    const [copied, setCopied] = useState(false)
    const [checking, setChecking] = useState(false)
    const [updateInfo, setUpdateInfo] = useState<updater.CheckResult | null>(null)
    const [updateErr, setUpdateErr] = useState('')
    const [updating, setUpdating] = useState(false)
    const [updateProg, setUpdateProg] = useState<UpdateProgress | null>(null)
    const [backupMsg, setBackupMsg] = useState('')
    const [backupErr, setBackupErr] = useState('')
    const [cliPath, setCliPath] = useState<clipath.Status | null>(null)
    const [cliBusy, setCliBusy] = useState(false)
    const [cliErr, setCliErr] = useState('')

    useEffect(() => { CLIPathStatus().then(setCliPath).catch(() => {}) }, [])

    const toggleCLIPath = async (enable: boolean) => {
        setCliBusy(true); setCliErr('')
        try {
            setCliPath(enable ? await EnableCLIPath() : await DisableCLIPath())
        } catch (e) {
            setCliErr(String(e))
            CLIPathStatus().then(setCliPath).catch(() => {})
        } finally {
            setCliBusy(false)
        }
    }

    const exportBackup = async () => {
        setBackupMsg(''); setBackupErr('')
        try {
            const p = await BackupExportPick()
            if (p) setBackupMsg(t('backup.exported', {path: p}))
        } catch (e) {
            setBackupErr(String(e))
        }
    }

    const importBackup = async (merge: boolean) => {
        if (!merge && !confirm(t('backup.overwriteConfirm'))) return
        setBackupMsg(''); setBackupErr('')
        try {
            const sum = await BackupImportPick(merge)
            if (sum && (sum.sshCount || sum.favoriteCount)) {
                setBackupMsg(t('backup.imported', {
                    ssh: sum.sshCount, favs: sum.favoriteCount,
                }))
                onBackupImported?.()
            }
        } catch (e) {
            setBackupErr(String(e))
        }
    }

    useEffect(() => { setTab(initialTab) }, [initialTab])
    useEffect(() => { AppVersion().then(setVer).catch(() => {}) }, [])
    useEffect(() => EventsOn('updater:progress', (p: UpdateProgress) => setUpdateProg(p)), [])

    const checkUpdate = async () => {
        setChecking(true)
        setUpdateErr('')
        setUpdateProg(null)
        try {
            const res = await CheckForUpdate()
            setUpdateInfo(res)
        } catch (e) {
            setUpdateErr(String(e))
        } finally {
            setChecking(false)
        }
    }

    const installUpdate = async () => {
        if (!updateInfo) return
        setUpdating(true)
        setUpdateErr('')
        try {
            await ApplyUpdate(updateInfo)
        } catch (e) {
            setUpdateErr(String(e))
            setUpdating(false)
        }
    }

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [onClose])

    const tabs: { id: SettingsTab, label: string }[] = [
        {id: 'appearance', label: t('settings.tab.appearance')},
        {id: 'modules', label: t('settings.tab.modules')},
        {id: 'plugins', label: t('settings.tab.plugins')},
        {id: 'about', label: t('settings.tab.about')},
    ]

    const copyVersion = () => {
        if (!ver) return
        const lines = [
            `Ternterm v${ver.version}`,
            ver.commit ? `Commit: ${ver.commit}${ver.dirty ? ' (dirty)' : ''}` : '',
            ver.buildTime ? `Build: ${ver.buildTime}` : '',
            `Runtime: ${ver.goVersion} (${ver.os}/${ver.arch})`,
        ].filter(Boolean).join('\n')
        navigator.clipboard?.writeText(lines).then(() => {
            setCopied(true)
            setTimeout(() => setCopied(false), 2000)
        }).catch(() => {})
    }

    return (
        <div className="backdrop" onMouseDown={onClose}>
            <div className="modal modal-settings" onMouseDown={e => e.stopPropagation()}>
                <div className="modal-head">
                    <span>{t('settings.title')}</span>
                    <button className="close" onClick={onClose}>×</button>
                </div>
                <div className="settings-body">
                    <nav className="settings-nav">
                        {tabs.map(x => (
                            <button key={x.id} className={'settings-nav-btn' + (tab === x.id ? ' active' : '')}
                                    onClick={() => setTab(x.id)}>
                                {x.label}
                            </button>
                        ))}
                        {ver && <div className="settings-nav-ver">v{ver.version}</div>}
                    </nav>
                    <div className="settings-pane">
                        {tab === 'appearance' && (
                            <div className="settings-section">
                                <h4>{t('settings.theme')}</h4>
                                <div className="font-control">
                                    <button className={theme === 'dark' ? 'settings-subtab active' : 'settings-subtab'}
                                            onClick={() => onThemeChange('dark')}>
                                        🌙 {t('settings.themeDark')}
                                    </button>
                                    <button className={theme === 'light' ? 'settings-subtab active' : 'settings-subtab'}
                                            onClick={() => onThemeChange('light')}>
                                        ☀ {t('settings.themeLight')}
                                    </button>
                                </div>

                                <h4 style={{marginTop: 8}}>{t('settings.language')}</h4>
                                <div className="font-control">
                                    <select className="settings-select" value={lang}
                                            onChange={e => setLang(e.target.value as Lang)}>
                                        {(Object.entries(LANG_LABELS) as [Lang, string][]).map(([k, label]) => (
                                            <option key={k} value={k}>{label}</option>
                                        ))}
                                    </select>
                                </div>

                                <h4 style={{marginTop: 8}}>{t('settings.fontSize')}</h4>
                                <div className="font-control">
                                    <button onClick={() => onFontSizeChange(fontSize - 1)}
                                            disabled={fontSize <= MIN_FONT_SIZE}>−
                                    </button>
                                    <input type="range" min={MIN_FONT_SIZE} max={MAX_FONT_SIZE} value={fontSize}
                                           onChange={e => onFontSizeChange(Number(e.target.value))}/>
                                    <button onClick={() => onFontSizeChange(fontSize + 1)}
                                            disabled={fontSize >= MAX_FONT_SIZE}>+
                                    </button>
                                    <span className="font-value">{fontSize} px</span>
                                    <button onClick={() => onFontSizeChange(DEFAULT_FONT_SIZE)}
                                            disabled={fontSize === DEFAULT_FONT_SIZE}>{t('settings.reset')}
                                    </button>
                                </div>
                                <div className="hint">{t('settings.fontHint')}</div>
                                <label className="check">
                                    <input type="checkbox" checked={wheelZoom} onChange={e => onWheelZoomChange(e.target.checked)}/>
                                    {t('settings.wheelZoom')}
                                </label>
                                <label className="check">
                                    <input type="checkbox" checked={copyOnSelect} onChange={e => onCopyOnSelectChange(e.target.checked)}/>
                                    {t('settings.copyOnSelect')}
                                </label>

                                <h4 style={{marginTop: 8}}>{t('sysmon.styleTitle')}</h4>
                                <div className="font-control">
                                    <button className={sysmonStyle === 'rings' ? 'settings-subtab active' : 'settings-subtab'}
                                            onClick={() => onSysmonStyleChange('rings')}>
                                        ◎ {t('sysmon.styleRings')}
                                    </button>
                                    <button className={sysmonStyle === 'cards' ? 'settings-subtab active' : 'settings-subtab'}
                                            onClick={() => onSysmonStyleChange('cards')}>
                                        ∿ {t('sysmon.styleCards')}
                                    </button>
                                </div>

                                <h4 style={{marginTop: 8}}>{t('settings.panelWidths')}</h4>
                                <div className="hint">
                                    {t('settings.panelWidthsHint', {sidebar: sidebarWidth, dock: dockWidth})}
                                </div>
                                <div>
                                    <button className="settings-btn" onClick={onResetLayout}>{t('settings.resetWidths')}</button>
                                </div>

                                <h4 style={{marginTop: 8}}>{t('backup.title')}</h4>
                                <div className="hint">{t('backup.hint')}</div>
                                <div className="about-actions">
                                    <button className="settings-btn" onClick={exportBackup}>{t('backup.export')}</button>
                                    <button className="settings-btn" onClick={() => importBackup(true)}>{t('backup.importMerge')}</button>
                                    <button className="settings-btn" onClick={() => importBackup(false)}>{t('backup.importOverwrite')}</button>
                                </div>
                                {backupMsg && <div className="hint ok">{backupMsg}</div>}
                                {backupErr && <div className="settings-item-err">{backupErr}</div>}

                                <h4 style={{marginTop: 8}}>{t('cliPath.title')}</h4>
                                <div className="hint">{t('cliPath.hint', {dir: cliPath?.binDir ?? '…'})}</div>
                                {cliPath && (cliPath.appDirOnPath ? (
                                    <div className="hint ok">{t('cliPath.viaInstaller')}</div>
                                ) : !cliPath.sourceFound && !cliPath.installed ? (
                                    <div className="hint">{t('cliPath.noSource')}</div>
                                ) : (
                                    <>
                                        <div className="about-actions">
                                            {cliPath.installed ? (
                                                <button className="settings-btn" disabled={cliBusy} onClick={() => toggleCLIPath(false)}>
                                                    {t('cliPath.disable')}
                                                </button>
                                            ) : (
                                                <button className="settings-btn" disabled={cliBusy} onClick={() => toggleCLIPath(true)}>
                                                    {t('cliPath.enable')}
                                                </button>
                                            )}
                                        </div>
                                        {cliPath.installed && cliPath.onPath && (
                                            <div className="hint ok">{t('cliPath.enabled')}</div>
                                        )}
                                        {cliPath.installed && !cliPath.onPath && cliPath.pathHint && (
                                            <div className="hint">{t('cliPath.addManually')} <code>{cliPath.pathHint}</code></div>
                                        )}
                                    </>
                                ))}
                                {cliErr && <div className="settings-item-err">{cliErr}</div>}
                            </div>
                        )}

                        {tab === 'modules' && (
                            <div className="settings-section">
                                <div className="hint">{t('settings.modulesHint')}</div>
                                <div className="settings-list">
                                    {modules.map(m => (
                                        <label className="settings-item" key={m.id} title={m.error || ''}>
                                            <input type="checkbox" checked={m.enabled} onChange={() => onToggleModule(m)}/>
                                            <div className="settings-item-body">
                                                <div className="settings-item-title">
                                                    <span>{m.name}</span>
                                                    <span className="muted small">({m.id})</span>
                                                    {m.error && <span className="state">error</span>}
                                                </div>
                                                {m.error && <div className="settings-item-err">{m.error}</div>}
                                            </div>
                                        </label>
                                    ))}
                                </div>
                            </div>
                        )}

                        {tab === 'plugins' && (
                            pluginsEnabled ? (
                                <PluginsPanel plugins={plugins} onChange={onPluginsChange}
                                              onOpenLLMSettings={onOpenLLMSettings} onError={onError}/>
                            ) : (
                                <div className="settings-section">
                                    <div className="hint">{t('settings.pluginsOff')}</div>
                                    <div>
                                        <button className="settings-btn" onClick={() => setTab('modules')}>{t('settings.openModules')}</button>
                                    </div>
                                </div>
                            )
                        )}

                        {tab === 'about' && (
                            <div className="settings-section about-panel">
                                <div className="about-hero">
                                    <img src={logo} alt="Ternterm" width={48} height={48} draggable={false}/>
                                    <div>
                                        <div className="about-name">Ternterm</div>
                                        <div className="about-ver">v{ver?.version ?? '…'}</div>
                                    </div>
                                </div>
                                <div className="hint">{t('about.desc')}</div>
                                {ver && (
                                    <table className="props">
                                        <tbody>
                                        <tr><td>{t('about.version')}</td><td className="mono">v{ver.version}</td></tr>
                                        {ver.commit && (
                                            <tr><td>{t('about.commit')}</td><td className="mono">{ver.commit}{ver.dirty ? ' (modified)' : ''}</td></tr>
                                        )}
                                        {ver.buildTime && (
                                            <tr><td>{t('about.buildTime')}</td><td className="mono">{ver.buildTime}</td></tr>
                                        )}
                                        <tr><td>{t('about.runtime')}</td><td className="mono">{ver.goVersion}</td></tr>
                                        <tr><td>{t('about.platform')}</td><td className="mono">{ver.os} / {ver.arch}</td></tr>
                                        <tr><td>{t('about.license')}</td><td>Apache-2.0</td></tr>
                                        </tbody>
                                    </table>
                                )}
                                <div className="about-actions">
                                    <button className="settings-btn" disabled={checking || updating} onClick={checkUpdate}>
                                        {checking ? t('about.checking') : t('about.checkUpdate')}
                                    </button>
                                    <button className="settings-btn" onClick={copyVersion}>
                                        {copied ? t('about.copied') : t('about.copy')}
                                    </button>
                                    <button className="settings-btn"
                                            onClick={() => BrowserOpenURL('https://github.com/ChengYouZhan/TernTerm/releases')}>
                                        {t('about.releases')}
                                    </button>
                                </div>

                                {updateErr && <div className="settings-item-err">{updateErr}</div>}

                                {updateInfo && !updateInfo.hasUpdate && (
                                    <div className="hint ok">
                                        {t('about.upToDate', {version: updateInfo.currentVersion})}
                                    </div>
                                )}

                                {updateInfo && updateInfo.hasUpdate && (
                                    <div className="update-box">
                                        <div className="update-head">
                                            <span>{t('about.newVersion', {version: updateInfo.latestVersion})}</span>
                                            {(updateInfo.assetSize ?? 0) > 0 && (
                                                <span className="muted small mono">{fmtBytes(updateInfo.assetSize!)}</span>
                                            )}
                                        </div>
                                        {updateInfo.releaseNotes && (
                                            <pre className="update-notes">{updateInfo.releaseNotes}</pre>
                                        )}
                                        {updateProg && updating && (
                                            <div className="update-progress">
                                                <div className="update-progress-text mono">
                                                    {updateProg.stage === 'downloading' && updateProg.total > 0
                                                        ? `${t('about.stage.downloading')} ${Math.min(100, Math.round((updateProg.bytes / updateProg.total) * 100))}% (${fmtBytes(updateProg.bytes)} / ${fmtBytes(updateProg.total)})`
                                                        : t(`about.stage.${updateProg.stage}` as Parameters<typeof t>[0])}
                                                </div>
                                                {updateProg.stage === 'downloading' && updateProg.total > 0 && (
                                                    <div className="update-bar">
                                                        <div className="update-bar-fill" style={{width: `${Math.min(100, (updateProg.bytes / updateProg.total) * 100)}%`}}/>
                                                    </div>
                                                )}
                                            </div>
                                        )}
                                        <div className="about-actions">
                                            {updateInfo.canAutoApply ? (
                                                <button className="settings-btn primary" disabled={updating} onClick={installUpdate}>
                                                    {updating ? t('about.updating') : t('about.downloadRestart')}
                                                </button>
                                            ) : (
                                                <button className="settings-btn" onClick={() => BrowserOpenURL(updateInfo.releaseUrl)}>
                                                    {t('about.openRelease')}
                                                </button>
                                            )}
                                        </div>
                                    </div>
                                )}
                            </div>
                        )}
                    </div>
                </div>
            </div>
        </div>
    )
}
