// Helpers for the SSH dialog's draft (the "new SSH session" form kept when
// the dialog is closed before the session was saved). Kept free of React and
// Wails imports so node --test can run them.

export const CLOUDFLARE_PROXY_CMD = 'cloudflared access ssh --hostname %h'

export type ProxyMode = 'none' | 'cloudflare' | 'custom'

// proxyModeOf maps a stored ProxyCommand back to the dialog's dropdown.
export function proxyModeOf(cmd: string | undefined): ProxyMode {
    if (!cmd) return 'none'
    return cmd === CLOUDFLARE_PROXY_CMD ? 'cloudflare' : 'custom'
}

// The fields a draft keeps (a subset of config.SSHProfile, never a password).
export type DraftFields = {
    name?: string, host?: string, port?: number, user?: string,
    keyPath?: string, proxyCommand?: string, forwards?: unknown[],
}

// isEmptyForm: nothing worth keeping was typed (default port 22 doesn't count).
export function isEmptyForm(p: DraftFields): boolean {
    return !p.name?.trim() && !p.host?.trim() && !p.user?.trim() && !p.keyPath?.trim() &&
        !p.proxyCommand?.trim() && !(p.forwards?.length) && (!p.port || p.port === 22)
}
