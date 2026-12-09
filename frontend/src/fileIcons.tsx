import {Icon, addCollection} from '@iconify/react'
import vscodeIcons from 'virtual:vscode-file-icons'
import uiIcons from 'virtual:ui-icons'
import iconMap from './fileIcons.json'

addCollection(vscodeIcons)
addCollection(uiIcons)

const NAMES = iconMap.names as Record<string, string>
const EXTS = iconMap.extensions as Record<string, string>

export function fileIconName(name: string, isDir: boolean): string {
    if (isDir) return 'vscode-icons:' + iconMap.defaultFolder
    const lower = name.toLowerCase()
    if (NAMES[lower]) return 'vscode-icons:' + NAMES[lower]
    if (lower.startsWith('dockerfile.')) return 'vscode-icons:file-type-docker2'
    if (lower.startsWith('.env.')) return 'vscode-icons:file-type-dotenv'
    const dot = lower.lastIndexOf('.')
    if (dot > 0 && dot < lower.length - 1) {
        const ext = lower.slice(dot + 1)
        if (EXTS[ext]) return 'vscode-icons:' + EXTS[ext]
    }
    return 'vscode-icons:' + iconMap.defaultFile
}

export function FileIcon({name, isDir}: { name: string, isDir: boolean }) {
    return <Icon className="file-icon" icon={fileIconName(name, isDir)} width="1.15em" height="1.15em"/>
}

export function HomeIcon() {
    return <Icon className="ui-icon" icon="lucide:house" width="1.05em" height="1.05em"/>
}

export function ServerIcon() {
    return <Icon className="device-icon" icon="lucide:server" width="1em" height="1em"/>
}

export function SerialIcon() {
    return <Icon className="device-icon" icon="lucide:usb" width="1em" height="1em"/>
}

export function PhoneIcon() {
    return <Icon className="device-icon" icon="lucide:smartphone" width="1em" height="1em"/>
}

export function TunnelIcon() {
    return <Icon className="ui-icon" icon="lucide:arrow-left-right" width="0.95em" height="0.95em"/>
}

export function TriggerIcon() {
    return <Icon className="ui-icon" icon="lucide:zap" width="0.95em" height="0.95em"/>
}

export function MonitorIcon() {
    return <Icon className="ui-icon" icon="lucide:activity" width="1.1em" height="1.1em"/>
}

export function PluginsIcon() {
    return <Icon className="ui-icon" icon="lucide:puzzle" width="1.1em" height="1.1em"/>
}

export function SplitRightIcon() {
    return <Icon className="ui-icon" icon="lucide:panel-right" width="1.25em" height="1.25em"/>
}

export function SplitLeftIcon() {
    return <Icon className="ui-icon" icon="lucide:panel-left" width="1.25em" height="1.25em"/>
}
