import {type ReactNode, useEffect, useId, useRef, useState} from 'react'
import {SysMonSample} from '../wailsjs/go/main/App'
import {sysmon} from '../wailsjs/go/models'
import {useI18n} from './i18n'

export type SysMonStyle = 'rings' | 'cards'

type Point = { cpu: number, mem: number, rx: number, tx: number }

const MAX_POINTS = 30
const POLL_MS = 2000

type Props = {
    sessionId: string | null
    visible: boolean // panel is shown in the right rail
    styleMode: SysMonStyle
    onToggleStyle: () => void
    onHide: () => void
}

function fmtBytes(b: number): string {
    if (b >= 1024 ** 3) return `${(b / 1024 ** 3).toFixed(1)} GB`
    if (b >= 1024 ** 2) return `${(b / 1024 ** 2).toFixed(0)} MB`
    if (b >= 1024) return `${(b / 1024).toFixed(0)} KB`
    return `${b} B`
}

function fmtRate(bps: number): string {
    if (bps >= 1024 ** 2) return `${(bps / 1024 ** 2).toFixed(2)} MB/s`
    if (bps >= 1024) return `${(bps / 1024).toFixed(1)} KB/s`
    return `${Math.round(bps)} B/s`
}

function fmtUptime(sec: number): string {
    if (sec < 60) return `${sec}s`
    const d = Math.floor(sec / 86400)
    const h = Math.floor((sec % 86400) / 3600)
    const m = Math.floor((sec % 3600) / 60)
    if (d > 0) return `${d}d ${h}h`
    if (h > 0) return `${h}h ${m}m`
    return `${m}m`
}

function toneColor(pct: number, base: string): string {
    if (pct >= 90) return '#f85149'
    if (pct >= 75) return '#d29922'
    return base
}

function tempColor(c: number): string {
    if (c >= 80) return '#f85149'
    if (c >= 65) return '#d29922'
    return '#3fb950'
}

function TempBadges({cpu, gpu, centered = false}: {
    cpu?: sysmon.TempReading, gpu?: sysmon.TempReading, centered?: boolean
}) {
    if (!cpu && !gpu) return null
    return (
        <div className={'sysmon-temps mono' + (centered ? ' centered' : '')}>
            {cpu && (
                <span className="sysmon-temp-item" title={`CPU: ${cpu.label} (${cpu.tempC.toFixed(1)}°C)`}>
                    <span className="sysmon-temp-dot" style={{background: tempColor(cpu.tempC)}}/>
                    <span style={{color: tempColor(cpu.tempC)}}>{Math.round(cpu.tempC)}°C</span>
                </span>
            )}
            {gpu && (
                <span className="sysmon-temp-item" title={`GPU: ${gpu.label} (${gpu.tempC.toFixed(1)}°C)`}>
                    <span className="sysmon-temp-tag">GPU</span>
                    <span style={{color: tempColor(gpu.tempC)}}>{Math.round(gpu.tempC)}°C</span>
                </span>
            )}
        </div>
    )
}

function DonutRing({pct, color, label, sub, extra}: {
    pct: number, color: string, label: string, sub: string, extra?: ReactNode
}) {
    const r = 28
    const c = 2 * Math.PI * r
    const clamped = Math.max(0, Math.min(100, pct))
    const offset = c * (1 - clamped / 100)
    const stroke = toneColor(clamped, color)
    return (
        <div className="sysmon-ring-card">
            <div className="sysmon-ring-wrap">
                <svg viewBox="0 0 72 72" width="72" height="72">
                    <circle className="sysmon-ring-track" cx="36" cy="36" r={r} strokeWidth="6" fill="none"/>
                    <circle className="sysmon-ring-fill" cx="36" cy="36" r={r} strokeWidth="6" fill="none"
                            stroke={stroke} strokeLinecap="round"
                            strokeDasharray={c} strokeDashoffset={offset}
                            transform="rotate(-90 36 36)"/>
                </svg>
                <div className="sysmon-ring-val">{Math.round(clamped)}<span>%</span></div>
            </div>
            <div className="sysmon-ring-label">{label}</div>
            <div className="sysmon-ring-sub mono">{sub}</div>
            {extra}
        </div>
    )
}

function AreaSparkline({values, max = 100, color, height = 38}: {
    values: number[], max?: number, color: string, height?: number
}) {
    const gid = useId()
    const w = 160
    const h = height
    const pts = values.length > 0 ? values : [0]
    const ceiling = Math.max(max, ...pts, 1)
    const step = pts.length > 1 ? w / (pts.length - 1) : w
    const coords = pts.map((v, i) => {
        const x = pts.length > 1 ? i * step : w
        const y = h - 2 - (Math.max(0, v) / ceiling) * (h - 5)
        return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    const linePath = pts.length > 1 ? `M ${coords.join(' L ')}` : `M 0,${h - 2} L ${w},${h - 2}`
    const areaPath = `${linePath} L ${w},${h} L 0,${h} Z`
    return (
        <svg className="sysmon-spark" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none">
            <defs>
                <linearGradient id={gid} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={color} stopOpacity="0.32"/>
                    <stop offset="100%" stopColor={color} stopOpacity="0.02"/>
                </linearGradient>
            </defs>
            <path d={areaPath} fill={`url(#${gid})`}/>
            <path d={linePath} fill="none" stroke={color} strokeWidth="1.8" strokeLinejoin="round" strokeLinecap="round"/>
        </svg>
    )
}

function DualNetSparkline({rx, tx, height = 40}: { rx: number[], tx: number[], height?: number }) {
    const gidRx = useId()
    const gidTx = useId()
    const w = 300
    const h = height
    const len = Math.max(rx.length, tx.length, 1)
    const ceiling = Math.max(1024, ...rx, ...tx) * 1.15
    const makePaths = (arr: number[]) => {
        const pts = arr.length > 0 ? arr : [0]
        const step = len > 1 ? w / (len - 1) : w
        const coords = pts.map((v, i) => {
            const x = len > 1 ? i * step : w
            const y = h - 2 - (Math.max(0, v) / ceiling) * (h - 5)
            return `${x.toFixed(1)},${y.toFixed(1)}`
        })
        const line = pts.length > 1 ? `M ${coords.join(' L ')}` : `M 0,${h - 2} L ${w},${h - 2}`
        return {line, area: `${line} L ${w},${h} L 0,${h} Z`}
    }
    const pRx = makePaths(rx)
    const pTx = makePaths(tx)
    return (
        <svg className="sysmon-spark" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none">
            <defs>
                <linearGradient id={gidRx} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="#3fb950" stopOpacity="0.28"/>
                    <stop offset="100%" stopColor="#3fb950" stopOpacity="0.02"/>
                </linearGradient>
                <linearGradient id={gidTx} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="#58a6ff" stopOpacity="0.24"/>
                    <stop offset="100%" stopColor="#58a6ff" stopOpacity="0.02"/>
                </linearGradient>
            </defs>
            <path d={pRx.area} fill={`url(#${gidRx})`}/>
            <path d={pTx.area} fill={`url(#${gidTx})`}/>
            <path d={pRx.line} fill="none" stroke="#3fb950" strokeWidth="1.6" strokeLinejoin="round"/>
            <path d={pTx.line} fill="none" stroke="#58a6ff" strokeWidth="1.6" strokeLinejoin="round"/>
        </svg>
    )
}

export default function SysMonPanel({sessionId, visible, styleMode, onToggleStyle, onHide}: Props) {
    const {t} = useI18n()
    const [open, setOpen] = useState(() => localStorage.getItem('fx:sysmonOpen') !== 'false')
    const [snap, setSnap] = useState<sysmon.Snapshot | null>(null)
    const [err, setErr] = useState('')
    const historyRef = useRef(new Map<string, Point[]>())
    const [, bump] = useState(0)

    const toggleOpen = () => setOpen(o => {
        localStorage.setItem('fx:sysmonOpen', String(!o))
        return !o
    })

    // Poll only when the right dock is visible, the panel is expanded, and an SSH session is focused.
    useEffect(() => {
        if (!sessionId) {
            setSnap(null)
            setErr('')
            return
        }
        if (!visible || !open) return
        let alive = true
        let timer: number | undefined

        const poll = async () => {
            try {
                const s = await SysMonSample(sessionId)
                if (!alive) return
                setSnap(s)
                setErr('')
                const arr = historyRef.current.get(sessionId) ?? []
                const next = [...arr, {cpu: s.cpuPct, mem: s.memPct, rx: s.netRxBps, tx: s.netTxBps}].slice(-MAX_POINTS)
                historyRef.current.set(sessionId, next)
                bump(n => n + 1)
            } catch (ex) {
                if (!alive) return
                setErr(String(ex))
            }
            if (alive) timer = window.setTimeout(poll, POLL_MS)
        }
        poll()
        return () => {
            alive = false
            if (timer !== undefined) clearTimeout(timer)
        }
    }, [sessionId, visible, open])

    const pts = sessionId ? (historyRef.current.get(sessionId) ?? []) : []
    const cpuArr = pts.map(p => p.cpu)
    const memArr = pts.map(p => p.mem)
    const rxArr = pts.map(p => p.rx)
    const txArr = pts.map(p => p.tx)

    return (
        <div className={'sysmon' + (open ? ' open' : '')} style={{display: visible ? 'block' : 'none'}}>
            <div className="sysmon-head" onClick={toggleOpen}>
                <span className="history-caret">{open ? '▾' : '▸'}</span>
                <span className="history-title">{t('sysmon.title')}</span>
                {!open && snap && (
                    <span className="sysmon-summary mono">
                        CPU {Math.round(snap.cpuPct)}%{snap.cpuTemp ? ` ${Math.round(snap.cpuTemp.tempC)}°` : ''} · RAM {Math.round(snap.memPct)}%
                    </span>
                )}
                {open && snap && (
                    <span className="sysmon-host" title={snap.hostname}>
                        {snap.distro ? `${snap.distro} · ` : ''}{snap.hostname}
                    </span>
                )}
                <button className="sysmon-style-btn"
                        title={styleMode === 'rings' ? t('sysmon.switchCards') : t('sysmon.switchRings')}
                        onClick={e => { e.stopPropagation(); onToggleStyle() }}>
                    {styleMode === 'rings' ? '∿' : '◎'}
                </button>
                <button className="sysmon-style-btn" title={t('plugins.hide')}
                        onClick={e => { e.stopPropagation(); onHide() }}>×</button>
            </div>

            {open && (
                <div className="sysmon-body">
                    {!sessionId && <div className="sysmon-empty">{t('sysmon.noSSH')}</div>}
                    {sessionId && err && !snap && <div className="sysmon-empty">{err}</div>}
                    {sessionId && !snap && !err && <div className="sysmon-empty">{t('sysmon.loading')}</div>}

                    {sessionId && snap && (
                        <>
                            <div className="sysmon-meta">
                                <span>⏱ {fmtUptime(snap.uptimeSec)}</span>
                                <span>·</span>
                                <span>{t('sysmon.users', {count: snap.users})}</span>
                                <span>·</span>
                                <span>{snap.cpuCores}c</span>
                            </div>

                            {styleMode === 'rings' ? (
                                <div className="sysmon-rings-grid">
                                    <DonutRing pct={snap.cpuPct} color="#58a6ff" label="CPU"
                                               sub={`${snap.cpuCores} cores`}
                                               extra={<TempBadges cpu={snap.cpuTemp} gpu={snap.gpuTemp} centered/>}/>
                                    <DonutRing pct={snap.memPct} color="#a371f7" label="RAM"
                                               sub={`${fmtBytes(snap.memUsed)} / ${fmtBytes(snap.memTotal)}`}/>
                                </div>
                            ) : (
                                <div className="sysmon-cards-grid">
                                    <div className="sysmon-card">
                                        <div className="sysmon-card-top">
                                            <span className="sysmon-card-label">CPU</span>
                                            <span className="sysmon-card-val mono"
                                                  style={{color: toneColor(snap.cpuPct, '#58a6ff')}}>
                                                {snap.cpuPct.toFixed(0)}%
                                            </span>
                                        </div>
                                        <AreaSparkline values={cpuArr} max={100} color={toneColor(snap.cpuPct, '#58a6ff')}/>
                                        <TempBadges cpu={snap.cpuTemp} gpu={snap.gpuTemp}/>
                                    </div>
                                    <div className="sysmon-card">
                                        <div className="sysmon-card-top">
                                            <span className="sysmon-card-label">RAM</span>
                                            <span className="sysmon-card-val mono"
                                                  style={{color: toneColor(snap.memPct, '#a371f7')}}>
                                                {snap.memPct.toFixed(0)}%
                                            </span>
                                        </div>
                                        <AreaSparkline values={memArr} max={100} color={toneColor(snap.memPct, '#a371f7')}/>
                                        <div className="sysmon-card-foot mono">
                                            {fmtBytes(snap.memUsed)} / {fmtBytes(snap.memTotal)}
                                        </div>
                                    </div>
                                </div>
                            )}

                            <div className="sysmon-net-card">
                                <div className="sysmon-card-top">
                                    <span className="sysmon-card-label">NET</span>
                                    <span className="sysmon-net-vals mono">
                                        <span className="tx">↑ {fmtRate(snap.netTxBps)}</span>
                                        <span className="rx">↓ {fmtRate(snap.netRxBps)}</span>
                                    </span>
                                </div>
                                <DualNetSparkline rx={rxArr} tx={txArr} height={styleMode === 'rings' ? 34 : 40}/>
                            </div>

                            {snap.disks && snap.disks.length > 0 && (
                                styleMode === 'rings' ? (
                                    <div className="sysmon-disk-pills">
                                        {snap.disks.map(d => (
                                            <span className="sysmon-disk-pill mono" key={d.mount}
                                                  title={`${d.mount}: ${fmtBytes(d.usedBytes)} / ${fmtBytes(d.totalBytes)}`}>
                                                <span className="sysmon-disk-dot" style={{background: toneColor(d.pct, '#3fb950')}}/>
                                                {d.mount} <b>{Math.round(d.pct)}%</b>
                                            </span>
                                        ))}
                                    </div>
                                ) : (
                                    <div className="sysmon-disks">
                                        {snap.disks.map(d => (
                                            <div className="sysmon-disk-row" key={d.mount}
                                                 title={`${fmtBytes(d.usedBytes)} / ${fmtBytes(d.totalBytes)}`}>
                                                <span className="sysmon-disk-mount mono">{d.mount}</span>
                                                <div className="sysmon-disk-bar">
                                                    <div className="sysmon-disk-fill"
                                                         style={{width: `${d.pct}%`, background: toneColor(d.pct, '#3fb950')}}/>
                                                </div>
                                                <span className="sysmon-disk-pct mono">{Math.round(d.pct)}%</span>
                                            </div>
                                        ))}
                                    </div>
                                )
                            )}
                        </>
                    )}
                </div>
            )}
        </div>
    )
}
