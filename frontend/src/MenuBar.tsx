import {useEffect, useRef, useState} from 'react'
import {Quit, WindowIsMaximised, WindowMinimise, WindowToggleMaximise} from '../wailsjs/runtime/runtime'
import {SettingsTab} from './SettingsDialog'
import {EditorAction} from './EditorTab'
import {useI18n} from './i18n'

export type MenuBarProps = {
    canLocal: boolean
    canSSH: boolean
    canCloseTab: boolean
    canSplit: boolean
    editorFocused: boolean
    termFocused: boolean
    pluginsEnabled: boolean
    activePluginCount: number
    dockOpen: boolean
    fontSize: number
    theme: 'dark' | 'light'
    wheelZoom: boolean
    onNewLocal: () => void
    onNewSSH: () => void
    onCloseTab: () => void
    onSplitTab: () => void
    onEditorAction: (a: EditorAction) => void
    onTermAction: (a: 'copy' | 'paste' | 'selectAll' | 'find') => void
    onToggleDock: () => void
    onToggleTheme: () => void
    onToggleWheelZoom: () => void
    onZoomIn: () => void
    onZoomOut: () => void
    onZoomReset: () => void
    onOpenSettings: (tab: SettingsTab) => void
}

type MenuItem =
    | { sep: true }
    | { label: string, shortcut?: string, checked?: boolean, disabled?: boolean, onClick: () => void }

type MenuDef = { id: string, label: string, items: MenuItem[] }

export default function MenuBar(p: MenuBarProps) {
    const {t} = useI18n()
    const [open, setOpen] = useState<string | null>(null)
    const [maximised, setMaximised] = useState(false)
    const ref = useRef<HTMLDivElement>(null)

    useEffect(() => {
        const sync = () => { WindowIsMaximised().then(setMaximised).catch(() => {}) }
        sync()
        window.addEventListener('resize', sync)
        return () => window.removeEventListener('resize', sync)
    }, [])

    useEffect(() => {
        if (!open) return
        const onDown = (e: MouseEvent) => {
            if (!ref.current?.contains(e.target as Node)) setOpen(null)
        }
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(null) }
        const onBlur = () => setOpen(null)
        window.addEventListener('mousedown', onDown)
        window.addEventListener('keydown', onKey)
        window.addEventListener('blur', onBlur)
        return () => {
            window.removeEventListener('mousedown', onDown)
            window.removeEventListener('keydown', onKey)
            window.removeEventListener('blur', onBlur)
        }
    }, [open])

    const ed = (a: EditorAction) => () => p.onEditorAction(a)
    const editOrTerm = (ea: EditorAction, ta: 'copy' | 'paste' | 'selectAll' | 'find') => () => {
        if (p.editorFocused) p.onEditorAction(ea)
        else if (p.termFocused) p.onTermAction(ta)
    }
    const canCopyPaste = p.editorFocused || p.termFocused

    const toggleMax = () => {
        WindowToggleMaximise()
        setTimeout(() => { WindowIsMaximised().then(setMaximised).catch(() => {}) }, 80)
    }

    const menus: MenuDef[] = [
        {
            id: 'file',
            label: t('menu.file'),
            items: [
                {label: t('menu.newLocal'), disabled: !p.canLocal, onClick: p.onNewLocal},
                {label: t('menu.newSSH'), disabled: !p.canSSH, onClick: p.onNewSSH},
                {sep: true},
                {label: t('menu.saveFile'), shortcut: 'Ctrl+S', disabled: !p.editorFocused, onClick: ed('save')},
                {sep: true},
                {label: t('menu.closeTab'), disabled: !p.canCloseTab, onClick: p.onCloseTab},
                {label: t('menu.quit'), onClick: () => Quit()},
            ],
        },
        {
            id: 'edit',
            label: t('menu.edit'),
            items: [
                {label: t('menu.undo'), shortcut: 'Ctrl+Z', disabled: !p.editorFocused, onClick: ed('undo')},
                {label: t('menu.redo'), shortcut: 'Ctrl+Y', disabled: !p.editorFocused, onClick: ed('redo')},
                {sep: true},
                {label: t('menu.cut'), shortcut: 'Ctrl+X', disabled: !p.editorFocused, onClick: ed('cut')},
                {label: t('menu.copy'), shortcut: 'Ctrl+C', disabled: !canCopyPaste, onClick: editOrTerm('copy', 'copy')},
                {label: t('menu.paste'), shortcut: 'Ctrl+V', disabled: !canCopyPaste, onClick: editOrTerm('paste', 'paste')},
                {label: t('menu.selectAll'), shortcut: 'Ctrl+A', disabled: !canCopyPaste, onClick: editOrTerm('selectAll', 'selectAll')},
                {sep: true},
                {label: t('menu.findReplace'), shortcut: p.termFocused ? 'Ctrl+Shift+F' : 'Ctrl+F', disabled: !canCopyPaste, onClick: editOrTerm('find', 'find')},
                {label: t('menu.gotoLine'), shortcut: 'Alt+G', disabled: !p.editorFocused, onClick: ed('gotoLine')},
                {sep: true},
                {label: t('menu.toggleComment'), shortcut: 'Ctrl+/', disabled: !p.editorFocused, onClick: ed('comment')},
                {label: t('menu.indent'), shortcut: 'Tab', disabled: !p.editorFocused, onClick: ed('indent')},
                {label: t('menu.outdent'), shortcut: 'Shift+Tab', disabled: !p.editorFocused, onClick: ed('outdent')},
                {label: t('menu.wordWrap'), disabled: !p.editorFocused, onClick: ed('wrap')},
            ],
        },
        {
            id: 'view',
            label: t('menu.view'),
            items: [
                {label: t('menu.moveOtherPane'), disabled: !p.canSplit, onClick: p.onSplitTab},
                {label: t('menu.pluginPanel'), checked: p.dockOpen, disabled: !p.pluginsEnabled, onClick: p.onToggleDock},
                {sep: true},
                {label: t('menu.zoomIn'), shortcut: 'Ctrl++', onClick: p.onZoomIn},
                {label: t('menu.zoomOut'), shortcut: 'Ctrl+-', onClick: p.onZoomOut},
                {label: t('menu.zoomReset', {size: p.fontSize}), shortcut: 'Ctrl+0', onClick: p.onZoomReset},
                {sep: true},
                {label: t('menu.wheelZoom'), shortcut: 'Ctrl+Wheel', checked: p.wheelZoom, onClick: p.onToggleWheelZoom},
                {label: t('menu.lightMode'), checked: p.theme === 'light', onClick: p.onToggleTheme},
            ],
        },
        {
            id: 'settings',
            label: t('menu.settings'),
            items: [
                {label: t('menu.appearance'), shortcut: 'Ctrl+,', onClick: () => p.onOpenSettings('appearance')},
                {label: t('menu.modules'), onClick: () => p.onOpenSettings('modules')},
                {label: t('menu.plugins'), onClick: () => p.onOpenSettings('plugins')},
            ],
        },
    ]

    return (
        <header className="menubar" ref={ref}>
            <span className="menubar-brand" onDoubleClick={toggleMax}>FreeXtern</span>
            {menus.map(m => (
                <div className="menubar-item" key={m.id}>
                    <button
                        className={'menubar-btn' + (open === m.id ? ' open' : '')}
                        onClick={() => setOpen(o => o === m.id ? null : m.id)}
                        onMouseEnter={() => { if (open && open !== m.id) setOpen(m.id) }}
                    >
                        {m.label}
                    </button>
                    {open === m.id && (
                        <div className="menubar-dropdown">
                            {m.items.map((item, idx) => 'sep' in item ? (
                                <div className="menubar-sep" key={idx}/>
                            ) : (
                                <button
                                    key={item.label}
                                    className="menubar-entry"
                                    disabled={item.disabled}
                                    onClick={() => { setOpen(null); item.onClick() }}
                                >
                                    <span className="menubar-check">{item.checked ? '✓' : ''}</span>
                                    <span className="menubar-label">{item.label}</span>
                                    {item.shortcut && <span className="menubar-shortcut">{item.shortcut}</span>}
                                </button>
                            ))}
                        </div>
                    )}
                </div>
            ))}

            <div className="menubar-drag" onDoubleClick={toggleMax}/>

            <div className="menubar-right">
                {p.pluginsEnabled && (
                    <button className={'menubar-plugin-btn' + (p.dockOpen ? ' on' : '')}
                            title={t('win.pluginsTip')}
                            onClick={p.onToggleDock}>
                        🧩 {t('win.plugins')}{p.activePluginCount ? ` (${p.activePluginCount})` : ''}
                    </button>
                )}
                <div className="win-controls">
                    <button className="win-btn" title={t('win.minimize')} onClick={() => WindowMinimise()}>─</button>
                    <button className="win-btn" title={maximised ? t('win.restore') : t('win.maximize')} onClick={toggleMax}>
                        {maximised ? '❐' : '□'}
                    </button>
                    <button className="win-btn close" title={t('win.close')} onClick={() => Quit()}>×</button>
                </div>
            </div>
        </header>
    )
}
