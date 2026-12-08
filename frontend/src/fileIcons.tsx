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
