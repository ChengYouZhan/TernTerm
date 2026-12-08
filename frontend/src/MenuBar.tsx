import {useEffect, useRef, useState} from 'react'
import {SettingsTab} from './SettingsDialog'
import {EditorAction} from './EditorTab'

export type MenuBarProps = {
    canLocal: boolean
    canSSH: boolean
    canCloseTab: boolean
    canSplit: boolean
    editorFocused: boolean
    pluginsEnabled: boolean
    dockOpen: boolean
    fontSize: number
    wheelZoom: boolean
    onNewLocal: () => void
    onNewSSH: () => void
    onCloseTab: () => void
    onSplitTab: () => void
    onEditorAction: (a: EditorAction) => void
    onToggleDock: () => void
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
    const [open, setOpen] = useState<string | null>(null)
    const ref = useRef<HTMLDivElement>(null)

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

    const menus: MenuDef[] = [
        {
            id: 'file',
            label: 'File',
            items: [
                {label: 'New Local Shell', disabled: !p.canLocal, onClick: p.onNewLocal},
                {label: 'New SSH…', disabled: !p.canSSH, onClick: p.onNewSSH},
                {sep: true},
                {label: 'Save File', shortcut: 'Ctrl+S', disabled: !p.editorFocused, onClick: ed('save')},
                {sep: true},
                {label: 'Close Tab', disabled: !p.canCloseTab, onClick: p.onCloseTab},
            ],
        },
        {
            id: 'edit',
            label: 'Edit',
            items: [
                {label: 'Undo', shortcut: 'Ctrl+Z', disabled: !p.editorFocused, onClick: ed('undo')},
                {label: 'Redo', shortcut: 'Ctrl+Y', disabled: !p.editorFocused, onClick: ed('redo')},
                {sep: true},
                {label: 'Cut', shortcut: 'Ctrl+X', disabled: !p.editorFocused, onClick: ed('cut')},
                {label: 'Copy', shortcut: 'Ctrl+C', disabled: !p.editorFocused, onClick: ed('copy')},
                {label: 'Paste', shortcut: 'Ctrl+V', disabled: !p.editorFocused, onClick: ed('paste')},
                {label: 'Select All', shortcut: 'Ctrl+A', disabled: !p.editorFocused, onClick: ed('selectAll')},
                {sep: true},
                {label: 'Find / Replace', shortcut: 'Ctrl+F', disabled: !p.editorFocused, onClick: ed('find')},
                {label: 'Go to Line…', shortcut: 'Alt+G', disabled: !p.editorFocused, onClick: ed('gotoLine')},
                {sep: true},
                {label: 'Toggle Comment', shortcut: 'Ctrl+/', disabled: !p.editorFocused, onClick: ed('comment')},
                {label: 'Indent', shortcut: 'Tab', disabled: !p.editorFocused, onClick: ed('indent')},
                {label: 'Outdent', shortcut: 'Shift+Tab', disabled: !p.editorFocused, onClick: ed('outdent')},
                {label: 'Toggle Word Wrap', disabled: !p.editorFocused, onClick: ed('wrap')},
            ],
        },
        {
            id: 'view',
            label: 'View',
            items: [
                {label: 'Move Tab to Other Pane', disabled: !p.canSplit, onClick: p.onSplitTab},
                {label: 'Plugin Panel', checked: p.dockOpen, disabled: !p.pluginsEnabled, onClick: p.onToggleDock},
                {sep: true},
                {label: 'Increase Font Size', shortcut: 'Ctrl++', onClick: p.onZoomIn},
                {label: 'Decrease Font Size', shortcut: 'Ctrl+-', onClick: p.onZoomOut},
                {label: `Reset Font Size (${p.fontSize}px)`, shortcut: 'Ctrl+0', onClick: p.onZoomReset},
                {sep: true},
                {label: 'Mouse Wheel Zoom', shortcut: 'Ctrl+Wheel', checked: p.wheelZoom, onClick: p.onToggleWheelZoom},
            ],
        },
        {
            id: 'settings',
            label: 'Settings',
            items: [
                {label: 'Appearance…', shortcut: 'Ctrl+,', onClick: () => p.onOpenSettings('appearance')},
                {label: 'Modules…', onClick: () => p.onOpenSettings('modules')},
                {label: 'Plugins…', onClick: () => p.onOpenSettings('plugins')},
                {label: 'Local LLM…', onClick: () => p.onOpenSettings('llm')},
            ],
        },
    ]

    return (
        <header className="menubar" ref={ref}>
            <span className="menubar-brand">FreeXtern</span>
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
        </header>
    )
}
