import {useEffect, useState} from 'react'
import {module, plugin} from '../wailsjs/go/models'
import {LLMSettingsPanel, PluginsPanel} from './plugins/PluginSettings'
import {Lang, LANG_LABELS, useI18n} from './i18n'

export type SettingsTab = 'appearance' | 'modules' | 'plugins' | 'llm'

export const DEFAULT_FONT_SIZE = 14
export const MIN_FONT_SIZE = 8
export const MAX_FONT_SIZE = 32

type Props = {
    initialTab: SettingsTab
    fontSize: number
    theme: 'dark' | 'light'
    wheelZoom: boolean
    copyOnSelect: boolean
    sidebarWidth: number
    dockWidth: number
    modules: module.Info[]
    plugins: plugin.Info[]
    pluginsEnabled: boolean
    onFontSizeChange: (size: number) => void
    onThemeChange: (theme: 'dark' | 'light') => void
    onWheelZoomChange: (on: boolean) => void
    onCopyOnSelectChange: (on: boolean) => void
    onResetLayout: () => void
    onToggleModule: (m: module.Info) => void
    onPluginsChange: () => void
    onError: (e: string) => void
    onClose: () => void
}

type MainTab = 'appearance' | 'modules' | 'plugins'

export default function SettingsDialog({
    initialTab, fontSize, theme, wheelZoom, copyOnSelect, sidebarWidth, dockWidth,
    modules, plugins, pluginsEnabled,
    onFontSizeChange, onThemeChange, onWheelZoomChange, onCopyOnSelectChange, onResetLayout,
    onToggleModule, onPluginsChange, onError, onClose,
}: Props) {
    const {lang, setLang, t} = useI18n()
    const [tab, setTab] = useState<MainTab>(initialTab === 'llm' ? 'plugins' : initialTab)
    const [pluginSub, setPluginSub] = useState<'installed' | 'llm'>(initialTab === 'llm' ? 'llm' : 'installed')

    useEffect(() => {
        if (initialTab === 'llm') {
            setTab('plugins')
            setPluginSub('llm')
        } else {
            setTab(initialTab)
        }
    }, [initialTab])

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [onClose])

    const tabs: { id: MainTab, label: string }[] = [
        {id: 'appearance', label: t('settings.tab.appearance')},
        {id: 'modules', label: t('settings.tab.modules')},
        {id: 'plugins', label: t('settings.tab.plugins')},
    ]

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

                                <h4 style={{marginTop: 8}}>{t('settings.panelWidths')}</h4>
                                <div className="hint">
                                    {t('settings.panelWidthsHint', {sidebar: sidebarWidth, dock: dockWidth})}
                                </div>
                                <div>
                                    <button className="settings-btn" onClick={onResetLayout}>{t('settings.resetWidths')}</button>
                                </div>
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
                                <div className="settings-section">
                                    <div className="settings-subtabs">
                                        <button className={'settings-subtab' + (pluginSub === 'installed' ? ' active' : '')}
                                                onClick={() => setPluginSub('installed')}>
                                            {t('settings.plugins.installed')}
                                        </button>
                                        <button className={'settings-subtab' + (pluginSub === 'llm' ? ' active' : '')}
                                                onClick={() => setPluginSub('llm')}>
                                            {t('settings.plugins.llm')}
                                        </button>
                                    </div>
                                    {pluginSub === 'installed'
                                        ? <PluginsPanel plugins={plugins} onChange={onPluginsChange} onError={onError}/>
                                        : <LLMSettingsPanel/>}
                                </div>
                            ) : (
                                <div className="settings-section">
                                    <div className="hint">{t('settings.pluginsOff')}</div>
                                    <div>
                                        <button className="settings-btn" onClick={() => setTab('modules')}>{t('settings.openModules')}</button>
                                    </div>
                                </div>
                            )
                        )}
                    </div>
                </div>
            </div>
        </div>
    )
}
