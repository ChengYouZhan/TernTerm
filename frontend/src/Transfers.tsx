import {RevealPath} from '../wailsjs/go/main/App'

// Same shape as Go's xfer.Transfer (kept local so SFTP and ADB panels share it).
export type Transfer = {
    id: string
    sessionId: string
    direction: 'upload' | 'download'
    name: string
    src: string
    dst: string
    bytes: number
    total: number
    state: 'queued' | 'running' | 'done' | 'error' | 'canceled'
    error?: string
    note?: string
    engine: string
    started: number
    finished?: number
}

const ENGINE_LABEL: Record<string, string> = {
    'sftp': 'SFTP',
    'tar+ssh': 'tar',
    'adb-sync': 'ADB',
    'tar+adb': 'tar',
}

export function fmtBytes(n: number): string {
    if (n < 1024) return n + ' B'
    const u = ['KB', 'MB', 'GB', 'TB']
    let i = -1
    do { n /= 1024; i++ } while (n >= 1024 && i < u.length - 1)
    return n.toFixed(n < 10 ? 1 : 0) + ' ' + u[i]
}

/** Transfer queue list shown at the bottom of a file panel. */
export function TransferList({transfers, onCancel, onClear}: {
    transfers: Transfer[]
    onCancel: (id: string) => void
    onClear: () => void
}) {
    if (transfers.length === 0) return null
    const finished = transfers.filter(t => t.state === 'done' || t.state === 'error' || t.state === 'canceled')
    return (
        <div className="xfers">
            <div className="xfers-head">
                <span>Transfers</span>
                {finished.length > 0 && <button onClick={onClear}>Clear done</button>}
            </div>
            {transfers.slice(-8).map(t => {
                const live = t.state === 'running' || t.state === 'queued'
                // Folder sizes from `du` are estimates: never show 100% before it's done.
                const pct = t.state === 'done' ? 100
                    : t.total > 0 ? Math.min(99, Math.round(t.bytes * 100 / t.total)) : 0
                const status = !live ? t.state
                    : t.total > 0 ? pct + '%' : fmtBytes(t.bytes)
                const tip = [t.error, t.note, `${t.src} → ${t.dst}`].filter(Boolean).join('\n')
                return (
                    <div key={t.id} className={'xfer ' + t.state} title={tip}>
                        <div className="xfer-line">
                            <span className="dir">{t.direction === 'upload' ? '⇧' : '⇩'}</span>
                            <span className="name">{t.name}</span>
                            <span className="engine" title={t.engine.startsWith('tar') ? 'Folder sent as one tar stream' : ''}>
                                {ENGINE_LABEL[t.engine] ?? t.engine}
                            </span>
                            <span className="pct">{status}{t.note ? ' ⚠' : ''}</span>
                            {live && <button className="close" title="Cancel" onClick={() => onCancel(t.id)}>×</button>}
                            {t.state === 'done' && t.direction === 'download' &&
                                <button className="close" title="Show in folder" onClick={() => RevealPath(t.dst)}>↗</button>}
                        </div>
                        <div className={'bar' + (live && t.total === 0 && t.state === 'running' ? ' indeterminate' : '')}>
                            <div style={{width: pct + '%'}}/>
                        </div>
                    </div>
                )
            })}
        </div>
    )
}
