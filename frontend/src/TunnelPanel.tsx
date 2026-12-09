import {useState} from 'react'
import {SSHForwardAdd, SSHForwardRemove} from '../wailsjs/go/main/App'
import {config, sshfwd} from '../wailsjs/go/models'
import {useI18n} from './i18n'

type Props = {
    sessionId: string
    tunnels: sshfwd.TunnelStatus[]
    visible: boolean
    onNotify?: (msg: string) => void
}

function fmtBytes(n: number): string {
    if (n < 1024) return `${n} B`
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
    return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

export default function TunnelPanel({sessionId, tunnels, visible, onNotify}: Props) {
    const {t} = useI18n()
    const [kind, setKind] = useState<'local' | 'remote' | 'dynamic'>('local')
    const [name, setName] = useState('')
    const [bindHost, setBindHost] = useState('127.0.0.1')
    const [bindPort, setBindPort] = useState('')
    const [targetHost, setTargetHost] = useState('127.0.0.1')
    const [targetPort, setTargetPort] = useState('')
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)

    const mine = tunnels.filter(x => x.sessionId === sessionId)

    const add = async (e: React.FormEvent) => {
        e.preventDefault()
        setErr('')
        const bp = parseInt(bindPort, 10)
        const tp = parseInt(targetPort, 10)
        if (!bp || bp < 1 || bp > 65535) {
            setErr(t('fwd.badPort'))
            return
        }
        if (kind !== 'dynamic' && (!tp || tp < 1 || tp > 65535)) {
            setErr(t('fwd.badTargetPort'))
            return
        }
        setBusy(true)
        try {
            await SSHForwardAdd(sessionId, {
                id: '',
                name: name.trim(),
                kind,
                bindHost: bindHost.trim() || '127.0.0.1',
                bindPort: bp,
                targetHost: kind === 'dynamic' ? '' : (targetHost.trim() || '127.0.0.1'),
                targetPort: kind === 'dynamic' ? 0 : tp,
                autoStart: false,
            } as config.ForwardRule)
            setName('')
            setBindPort('')
            setTargetPort('')
        } catch (ex) {
            setErr(String(ex))
        } finally {
            setBusy(false)
        }
    }

    const remove = async (id: string) => {
        try {
            await SSHForwardRemove(id)
        } catch (ex) {
            setErr(String(ex))
        }
    }

    const copyAddr = (rule: config.ForwardRule) => {
        const addr = `${rule.bindHost || '127.0.0.1'}:${rule.bindPort}`
        navigator.clipboard?.writeText(addr).then(() => {
            onNotify?.(t('fwd.copied', {addr}))
        }).catch(() => {})
    }

    return (
        <div className="tunnel-panel" style={{display: visible ? 'flex' : 'none'}}>
            <form className="tunnel-form" onSubmit={add}>
                <div className="tunnel-kind-row">
                    {(['local', 'remote', 'dynamic'] as const).map(k => (
                        <button key={k} type="button"
                                className={'tunnel-kind-btn' + (kind === k ? ' active' : '')}
                                onClick={() => setKind(k)}>
                            {k === 'local' ? '-L Local' : k === 'remote' ? '-R Remote' : '-D SOCKS5'}
                        </button>
                    ))}
                </div>
                <input className="tunnel-input" value={name} onChange={e => setName(e.target.value)}
                       placeholder={t('fwd.namePlaceholder')}/>
                <div className="tunnel-pair">
                    <input className="tunnel-input host" value={bindHost} onChange={e => setBindHost(e.target.value)}
                           placeholder="127.0.0.1" title={t('fwd.bindHost')}/>
                    <span className="tunnel-colon">:</span>
                    <input className="tunnel-input port" type="number" value={bindPort} onChange={e => setBindPort(e.target.value)}
                           placeholder={t('fwd.bindPort')} min={1} max={65535}/>
                </div>
                {kind !== 'dynamic' && (
                    <div className="tunnel-pair">
                        <input className="tunnel-input host" value={targetHost} onChange={e => setTargetHost(e.target.value)}
                               placeholder="127.0.0.1" title={t('fwd.targetHost')}/>
                        <span className="tunnel-colon">:</span>
                        <input className="tunnel-input port" type="number" value={targetPort} onChange={e => setTargetPort(e.target.value)}
                               placeholder={t('fwd.targetPort')} min={1} max={65535}/>
                    </div>
                )}
                {err && <div className="form-error">{err}</div>}
                <button className="action" type="submit" disabled={busy}>
                    {busy ? t('fwd.starting') : t('fwd.add')}
                </button>
            </form>

            <div className="tunnel-list">
                {mine.length === 0 && <div className="empty">{t('fwd.empty')}</div>}
                {mine.map(item => {
                    const r = item.rule
                    const badge = r.kind === 'local' ? 'L' : r.kind === 'remote' ? 'R' : 'D'
                    const bind = `${r.bindHost || '127.0.0.1'}:${r.bindPort}`
                    const target = r.kind === 'dynamic' ? 'SOCKS5' : `${r.targetHost || '127.0.0.1'}:${r.targetPort}`
                    return (
                        <div className={'tunnel-item' + (item.state === 'error' ? ' is-error' : '')} key={item.id}>
                            <div className="tunnel-item-top">
                                <span className={'tunnel-badge ' + r.kind}>{badge}</span>
                                <span className="tunnel-title grow" title={r.name || bind}>{r.name || bind}</span>
                                <span className={'dot ' + (item.state === 'listening' ? 'ok' : 'warn')}
                                      title={item.error || item.state}/>
                                <button className="close" title={t('fwd.stop')} onClick={() => remove(item.id)}>×</button>
                            </div>
                            <div className="tunnel-route mono" onClick={() => copyAddr(r)} title={t('fwd.clickCopy')}>
                                {bind} → {target}
                            </div>
                            {item.error && <div className="tunnel-err">{item.error}</div>}
                            {(item.activeConns > 0 || item.bytesIn > 0 || item.bytesOut > 0) && (
                                <div className="tunnel-stats">
                                    {item.activeConns > 0 && <span>{item.activeConns} conn</span>}
                                    <span>↑{fmtBytes(item.bytesOut)} ↓{fmtBytes(item.bytesIn)}</span>
                                </div>
                            )}
                        </div>
                    )
                })}
            </div>
        </div>
    )
}
