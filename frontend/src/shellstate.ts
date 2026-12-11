// What the UI knows about the shell inside each terminal tab, so the file
// panel can follow the terminal's folder and send it a `cd`.
//
// The folder comes from OSC 7 ("\e]7;file://host/path\a"), which fish and
// many bash/zsh setups print after every command. When a shell never does,
// the panel types CWD_PROBE once: a printf that makes the shell print that
// same sequence for its current folder (you see the command in the terminal).
// Pure helpers are exported for node tests.

export type Cwd = {
    host: string
    path: string
    // true when the shell reports by itself (after every prompt), so the
    // last report is current; false when it came from our probe.
    auto: boolean
}

export type ShellHandle = {
    cwd(): Cwd | null
    // A full-screen program (vim, less, top) owns the screen: typing a
    // command would go into it.
    busy(): boolean
    send(data: string): void
    // Type text for the user without pressing Enter (history panel).
    type(text: string): void
    // Resolves with the next OSC 7 report, or null after timeoutMs.
    nextCwd(timeoutMs: number): Promise<Cwd | null>
}

const shells = new Map<string, ShellHandle>()

export function registerShell(id: string, h: ShellHandle): () => void {
    shells.set(id, h)
    return () => { if (shells.get(id) === h) shells.delete(id) }
}

export function getShell(id: string | undefined): ShellHandle | undefined {
    return id ? shells.get(id) : undefined
}

// parseOsc7 reads the OSC 7 payload "file://host/path". Shells that follow
// the spec percent-encode the path; our probe sends it raw, so decoding is
// best-effort. Windows paths arrive as "/C:/Users/..." and are normalized to
// "C:\Users\...".
export function parseOsc7(data: string): { host: string, path: string } | null {
    const m = /^file:\/\/([^/]*)(\/.*)$/.exec(data)
    if (!m) return null
    let path = m[2]
    if (/%[0-9a-f]{2}/i.test(path)) {
        try { path = decodeURIComponent(path) } catch { /* keep raw */ }
    }
    if (/^\/[a-zA-Z]:(\/|$)/.test(path)) {
        path = path.slice(1).replace(/\//g, '\\')
        if (path.length === 2) path += '\\'
    }
    return {host: m[1], path}
}

export type ShellFlavor = 'posix' | 'pwsh' | 'cmd'

export function shellFlavor(title?: string): ShellFlavor {
    const t = (title ?? '').trim().toLowerCase()
    if (t === 'pwsh' || t === 'pwsh.exe' || t === 'powershell' || t === 'powershell.exe') return 'pwsh'
    if (t === 'cmd' || t === 'cmd.exe') return 'cmd'
    return 'posix'
}

// Ctrl+E then Ctrl+U: move to the end of the line and erase it, so a
// half-typed command doesn't get glued to ours. The leading space keeps the
// command out of the shell's history (HISTCONTROL=ignorespace, the default
// on most distros) and out of Ternterm's command history.
const CLEAR_LINE = '\x05\x15'

export function shQuote(s: string): string {
    return "'" + s.replace(/'/g, `'\\''`) + "'"
}

export function psQuote(s: string): string {
    return "'" + s.replace(/'/g, "''") + "'"
}

// quotePathForShell quotes a file path only when it contains spaces or shell
// metacharacters, matching the target terminal's shell syntax.
export function quotePathForShell(path: string, flavor: ShellFlavor = 'posix'): string {
    if (/^[a-zA-Z0-9_./:\\-]+$/.test(path)) return path
    if (flavor === 'pwsh') return psQuote(path)
    if (flavor === 'cmd') return '"' + path.replace(/"/g, '') + '"'
    return shQuote(path)
}

export function formatDroppedPaths(paths: string[], flavor: ShellFlavor = 'posix'): string {
    return paths.map(p => quotePathForShell(p, flavor)).join(' ')
}

export function cdCommand(path: string, flavor: ShellFlavor = 'posix'): string {
    if (flavor === 'pwsh') {
        return `\x1b Set-Location -LiteralPath ${psQuote(path)}\r`
    }
    if (flavor === 'cmd') {
        return `\x1b cd /d "${path.replace(/"/g, '')}"\r`
    }
    return `${CLEAR_LINE} cd -- ${shQuote(path)}\r`
}

// Same hostname fallback as the backend's sftpfs.HostnameCmd, so the two
// names compare.
export const CWD_PROBE = `${CLEAR_LINE} printf '\\033]7;file://%s%s\\007' "$(hostname 2>/dev/null || uname -n)" "$PWD"\r`

export const PWSH_CWD_PROBE = `\x1b [Console]::Write("$([char]27)]7;file://$env:COMPUTERNAME/$((Get-Location).Path -replace '\\\\','/')$([char]7)")\r`

export function cwdProbe(flavor: ShellFlavor = 'posix'): string {
    if (flavor === 'pwsh') return PWSH_CWD_PROBE
    return CWD_PROBE
}

// sameHost compares the short names, case-insensitively: OSC 7 may carry
// "box.lan" where `hostname` printed "box". An empty name can't be checked.
export function sameHost(a: string, b: string): boolean {
    const short = (h: string) => h.trim().toLowerCase().split('.')[0]
    if (!short(a) || !short(b)) return true
    return short(a) === short(b)
}
