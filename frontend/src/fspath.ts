// Cross-platform path helpers for FilePanel and EditorTab (supports both
// POSIX paths from SSH/ADB/Linux and Windows paths from local shell).

export function isWindowsPath(p: string): boolean {
    return /^[a-zA-Z]:/.test(p) || p.includes('\\')
}

// parentPath returns the parent directory of p. On Windows, the parent of a
// drive root ("C:\") is "" so the backend lists available drive letters.
export function parentPath(p: string): string {
    if (!p) return ''
    if (p === '/') return '/'
    if (/^[a-zA-Z]:[\\/]*$/.test(p)) return ''
    if (isWindowsPath(p)) {
        const trimmed = p.replace(/[\\/]+$/, '')
        const i = Math.max(trimmed.lastIndexOf('\\'), trimmed.lastIndexOf('/'))
        if (i < 0) return ''
        if (i === 2 && /^[a-zA-Z]:/.test(trimmed)) return trimmed.slice(0, 3)
        return trimmed.slice(0, i)
    }
    const trimmed = p.replace(/\/+$/, '')
    const i = trimmed.lastIndexOf('/')
    return i <= 0 ? '/' : trimmed.slice(0, i)
}

export function joinPath(dir: string, name: string): string {
    if (!dir) return name
    if (isWindowsPath(dir)) {
        return dir.endsWith('\\') || dir.endsWith('/') ? dir + name : dir + '\\' + name
    }
    return dir.endsWith('/') ? dir + name : dir + '/' + name
}

export function baseName(p: string): string {
    const trimmed = p.replace(/[\\/]+$/, '')
    const i = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'))
    return i >= 0 ? trimmed.slice(i + 1) : (trimmed || p)
}
