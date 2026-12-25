// Bridge to the Android app. Kotlin adds `TerntermNative` to our own origin
// only (WebViewCompat.addWebMessageListener); see WebBridge.kt for the other
// side. Methods starting with "native." are answered by Kotlin, the rest by
// internal/mobilecore.
import type {config, history, sshterm, terminal, version} from '../../wailsjs/go/models'

type Port = { postMessage(msg: string): void, onmessage: ((e: MessageEvent<string>) => void) | null }
declare global {
    interface Window { TerntermNative?: Port }
}

export type Plain<T> = { [K in keyof T as T[K] extends (...a: any[]) => any ? never : K]: T[K] }
export type Profile = Plain<config.SSHProfile>
export type UIConfig = Plain<config.UIConfig>
export type HostKey = Plain<sshterm.HostKeyPrompt>
export type Info = Plain<terminal.Info>
export type HistoryEntry = Plain<history.Entry>
export type Session = Info & { exited: boolean, reason: string }
export type Output = { data: string, end: number }
export type ImportSummary = { sshCount: number, favoriteCount: number, needKey: number }
export type ConnectOptions = {
    profileId: string, name: string, host: string, port: number, user: string, auth: string, password: string,
    keyPath: string, passphrase: string, proxyCommand: string, acceptHostKey: string, replaceHostKey: string,
    cols: number, rows: number,
}

const port = window.TerntermNative
const waiting = new Map<number, { resolve: (v: any) => void, reject: (e: Error) => void }>()
const listeners = new Map<string, Set<(payload: any) => void>>()
let nextId = 1

if (port) {
    port.onmessage = e => {
        const m = JSON.parse(e.data)
        if (m.event) {
            listeners.get(m.event)?.forEach(f => f(m.payload))
            return
        }
        const w = waiting.get(m.id)
        if (!w) return
        waiting.delete(m.id)
        if (m.reply.error !== undefined) w.reject(new Error(m.reply.error))
        else w.resolve(m.reply.result)
    }
}

function call<T>(method: string, ...args: unknown[]): Promise<T> {
    return new Promise((resolve, reject) => {
        if (!port) {
            reject(new Error('This page only works inside the Ternterm app.'))
            return
        }
        const id = nextId++
        waiting.set(id, {resolve, reject})
        port.postMessage(JSON.stringify({id, method, args}))
    })
}

export function on<T>(event: string, f: (payload: T) => void): () => void {
    let set = listeners.get(event)
    if (!set) listeners.set(event, set = new Set())
    set.add(f)
    return () => { set.delete(f) }
}

export type InputMode = 'off' | 'latin' | 'ime'

export const api = {
    version: () => call<version.Info>('Version'),
    ui: () => call<UIConfig>('UISettings'),
    setUI: (c: UIConfig) => call('SetUI', c),
    profiles: () => call<Profile[] | null>('Profiles').then(l => l ?? []),
    saveProfile: (profile: Profile, password: string, remember: boolean) =>
        call<Profile>('SaveProfile', {profile, password, remember}),
    deleteProfile: (id: string) => call('DeleteProfile', id),
    connect: (o: ConnectOptions) => call<{ session?: Info, hostKey?: HostKey }>('Connect', o),
    cancelLogin: () => call('CancelLogin'),
    sessions: () => call<Session[]>('Sessions'),
    replay: (id: string) => call<Output>('Replay', id),
    write: (id: string, data: string) => call('Write', id, data),
    resize: (id: string, cols: number, rows: number) => call('Resize', id, {cols, rows}),
    closeSession: (id: string) => call('CloseSession', id),
    history: (machine: string) => call<HistoryEntry[]>('History', machine),
    historyAdd: (machine: string, cmd: string) => call('HistoryAdd', machine, cmd),
    historyPin: (machine: string, cmd: string, pin: boolean) => call('HistoryPin', machine, {cmd, fav: pin ? 1 : 0}),
    historyDelete: (machine: string, cmd: string) => call('HistoryDelete', machine, cmd),
    historyClear: (machine: string) => call('HistoryClear', machine),

    // The picked file goes straight from Kotlin to the Go core. null = cancelled.
    pickBackup: () => call<ImportSummary | null>('native.pickBackup'),
    pickKey: () => call<string | null>('native.pickKey'),
    clipboardRead: () => call<string>('native.clipboardRead'),
    clipboardWrite: (s: string) => call('native.clipboardWrite', s),
    openURL: (url: string) => call('native.openURL', url),
    minimize: () => call('native.minimize'),
    // Tells Kotlin whether a terminal has the focus, and which keyboard to ask for.
    inputMode: (m: InputMode) => call('native.inputMode', m),
}
