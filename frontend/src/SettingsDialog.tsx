import {useEffect, useState} from 'react'
import {module, plugin} from '../wailsjs/go/models'
import {LLMSettingsPanel, PluginsPanel} from './plugins/PluginSettings'

export type SettingsTab = 'appearance' | 'modules' | 'plugins' | 'llm'

export const DEFAULT_FONT_SIZE = 14
export const MIN_FONT_SIZE = 8
export const MAX_FONT_SIZE = 32

type Props = {
    initialTab: SettingsTab
    fontSize: number
    wheelZoom: boolean
    sidebarWidth: number
    dockWidth: number
    modules: module.Info[]
    plugins: plugin.Info[]
    pluginsEnabled: boolean
    onFontSizeChange: (size: number) => void
    onWheelZoomChange: (on: boolean) => void
    onResetLayout: () => void
    onToggleModule: (m: module.Info) => void
    onPluginsChange: () => void
    onError: (e: string) => void
    onClose: () => void
}

const TABS: { id: SettingsTab, label: string }[] = [
    {id: 'appearance', label: 'Appearance'},
    {id: 'modules', label: 'Modules'},
    {id: 'plugins', label: 'Plugins'},
    {id: 'llm', label: 'Local LLM'},
]

export default function SettingsDialog({
    initialTab, fontSize, wheelZoom, sidebarWidth, dockWidth,
    modules, plugins, pluginsEnabled,
    onFontSizeChange, onWheelZoomChange, onResetLayout, onToggleModule, onPluginsChange, onError, onClose,
}: Props) {
    const [tab, setTab] = useState<SettingsTab>(initialTab)

    useEffect(() => { setTab(initialTab) }, [initialTab])

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [onClose])

    return (
        <div className="backdrop" onMouseDown={onClose}>
            <div className="modal modal-settings" onMouseDown={e => e.stopPropagation()}>
                <div className="modal-head">
                    <span>Settings</span>
                    <button className="close" onClick={onClose}>×</button>
                </div>
                <div className="settings-body">
                    <nav className="settings-nav">
                        {TABS.map(t => (
                            <button key={t.id} className={'settings-nav-btn' + (tab === t.id ? ' active' : '')}
                                    onClick={() => setTab(t.id)}>
                                {t.label}
                            </button>
                        ))}
                    </nav>
                    <div className="settings-pane">
                        {tab === 'appearance' && (
                            <div className="settings-section">
                                <h4>Terminal &amp; Editor Font Size</h4>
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
                                            disabled={fontSize === DEFAULT_FONT_SIZE}>Reset
                                    </button>
                                </div>
                                <div className="hint">
                                    Applies to terminals, editor, file list and plugins. Shortcuts: <code>Ctrl +</code> / <code>Ctrl -</code> to resize, <code>Ctrl 0</code> to reset.
                                </div>
                                <label className="check">
                                    <input type="checkbox" checked={wheelZoom} onChange={e => onWheelZoomChange(e.target.checked)}/>
                                    Allow <code>Ctrl + Mouse Wheel</code> to adjust font size
                                </label>

                                <h4 style={{marginTop: 12}}>Panel Widths</h4>
                                <div className="hint">
                                    Sidebar: {sidebarWidth}px · Plugin panel: {dockWidth}px. Drag the divider edges to resize, or double-click a divider to reset.
                                </div>
                                <div>
                                    <button className="settings-btn" onClick={onResetLayout}>Reset panel widths</button>
                                </div>
                            </div>
                        )}

                        {tab === 'modules' && (
                            <div className="settings-section">
                                <div className="hint">
                                    Disabled modules do not run in the background. Switching a module off closes its open sessions.
                                </div>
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
                                <PluginsPanel plugins={plugins} onChange={onPluginsChange} onError={onError}/>
                            ) : (
                                <div className="settings-section">
                                    <div className="hint">
                                        The <b>Plugins</b> module is currently turned off. Enable it in the <b>Modules</b> tab to manage plugins.
                                    </div>
                                    <div>
                                        <button className="settings-btn" onClick={() => setTab('modules')}>Open Modules</button>
                                    </div>
                                </div>
                            )
                        )}

                        {tab === 'llm' && <LLMSettingsPanel/>}
                    </div>
                </div>
            </div>
        </div>
    )
}
