import {useCallback, useEffect, useMemo, useState} from 'react'
import {
    MCPActivity, MCPClearActivity, MCPExecutablePath, MCPRegenerateToken,
    MCPResolveApproval, MCPSetMode, MCPSetPaused, MCPStatus, TermClose,
} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {mcp} from '../wailsjs/go/models'
import {useI18n} from './i18n'

type Props = {
    enabled: boolean
    visible: boolean
    onToggleModule: (on: boolean) => void
    onFocusSession: (sessionId: string) => void
    onNotify: (msg: string) => void
}

function fmtTime(ts: number): string {
    if (!ts) return ''
    const d = new Date(ts * 1000)
    return d.toTimeString().slice(0, 8)
}

export default function AgentPanel({enabled, visible, onToggleModule, onFocusSession, onNotify}: Props) {
    const {t} = useI18n()
    const [status, setStatus] = useState<mcp.StatusSnapshot | null>(null)
    const [activity, setActivity] = useState<mcp.ActivitySnapshot | null>(null)
    const [exePath, setExePath] = useState('ternterm')
    const [filter, setFilter] = useState('')
    const [showSetup, setShowSetup] = useState(false)
    const [customInputs, setCustomInputs] = useState<Record<string, string>>({})
    const [customOpen, setCustomOpen] = useState<Record<string, boolean>>({})

    const refresh = useCallback(() => {
        MCPStatus().then(setStatus).catch(() => {})
        MCPActivity().then(a => setActivity(a ?? null)).catch(() => {})
    }, [])

    useEffect(() => {
        refresh()
        MCPExecutablePath().then(p => { if (p) setExePath(p) }).catch(() => {})
        const offSt = EventsOn('mcp:status', (s: mcp.StatusSnapshot) => setStatus(s))
        const offAct = EventsOn('mcp:activity', (a: mcp.ActivitySnapshot) => {
            setActivity(a ?? null)
        })
        return () => { offSt(); offAct() }
    }, [refresh])

    useEffect(() => {
        if (visible) refresh()
    }, [visible, refresh])

    const filteredEntries = useMemo(() => {
        const q = filter.trim().toLowerCase()
        const list = activity?.entries ?? []
        if (!q) return list
        return list.filter(e =>
            (e.command || '').toLowerCase().includes(q) ||
            (e.target || '').toLowerCase().includes(q) ||
            (e.tool || '').toLowerCase().includes(q) ||
            (e.agentName || '').toLowerCase().includes(q)
        )
    }, [activity?.entries, filter])

    const agentPromptMessage = useMemo(() => {
        const addr = status?.listenAddr || `127.0.0.1:${status?.port || 24680}`
        const tok = status?.token || '<token>'
        const mode = status?.mode || 'semi-auto'
        return [
            'You can operate my running Ternterm application via its built-in MCP (Model Context Protocol) server.',
            '',
            '## Where & How to Connect',
            `- **Streamable HTTP MCP endpoint**: POST http://${addr}/mcp`,
            `- **SSE MCP endpoint**: GET http://${addr}/sse`,
            `- **Authorization Header**: Authorization: Bearer ${tok}`,
            `- **Stdio MCP command (alternative)**: \`${exePath} --mcp-stdio\``,
            '',
            'If your client supports MCP config JSON:',
            '```json',
            JSON.stringify({mcpServers: {ternterm: {command: exePath, args: ['--mcp-stdio']}}}, null, 2),
            '```',
            '',
            '## How to Use Ternterm',
            '1. Call `initialize`, then `tools/list` (or read resource `ternterm://instructions` for full details).',
            '2. Always discover first: `list_devices`, `list_ssh_profiles`, `list_sessions`.',
            '3. Open sessions with `open_local_shell`, `connect_ssh` (prefer saved `profileId`), `open_serial`, or `open_adb_shell` — tabs appear live in my Ternterm window.',
            '4. Run commands with `send_input` (include `\\r` to press Enter) or `send_hex`, and inspect results with `wait_for_output` or `read_output`.',
            '5. You can also use `fs_list`/`fs_read_text`/`fs_write_text`/`fs_remove`, `ssh_forward_*`, `sysmon_sample`, and `script_list`/`script_run`/`script_stop`.',
            '',
            `## Current Security Mode: ${mode}`,
            '- Every device you connect to and every command you send is visible in my Ternterm Agent panel.',
            '- In `semi-auto` mode, sensitive commands pause for my confirmation; if I reply with alternative instructions, follow them instead of retrying the blocked command.',
        ].join('\n')
    }, [status, exePath])

    const stdioConfigJSON = useMemo(() => JSON.stringify({
        mcpServers: {
            ternterm: {
                command: exePath,
                args: ['--mcp-stdio'],
            },
        },
    }, null, 2), [exePath])

    const httpConfigJSON = useMemo(() => JSON.stringify({
        mcpServers: {
            ternterm: {
                url: `http://${status?.listenAddr || `127.0.0.1:${status?.port || 24680}`}/mcp`,
                headers: {
                    Authorization: `Bearer ${status?.token || '<token>'}`,
                },
            },
        },
    }, null, 2), [status])

    const copyText = (text: string, label: string) => {
        navigator.clipboard?.writeText(text).then(() => onNotify(t('agent.copied', {label}))).catch(() => {})
    }

    const resolve = async (id: string, decision: 'approve' | 'deny' | 'custom') => {
        const note = decision === 'custom' ? (customInputs[id] || '').trim() : ''
        if (decision === 'custom' && !note) return
        try {
            await MCPResolveApproval(id, decision, note)
            setCustomInputs(prev => { const n = {...prev}; delete n[id]; return n })
            setCustomOpen(prev => { const n = {...prev}; delete n[id]; return n })
        } catch (e) {
            onNotify(String(e))
        }
    }

    const pending = activity?.pending ?? []
    const sessions = activity?.sessions ?? []

    return (
        <div className="sidebar-pane" style={{display: visible ? 'flex' : 'none', flexDirection: 'column', height: '100%', overflow: 'hidden', padding: 8, gap: 8}}>
            {!enabled ? (
                <div style={{display: 'flex', flexDirection: 'column', gap: 10, padding: '6px 2px', fontSize: 12, lineHeight: 1.55}}>
                    <div style={{fontWeight: 600, fontSize: 13}}>{t('agent.offTitle')}</div>
                    <div style={{opacity: 0.85}}>{t('agent.offDesc')}</div>
                    <ol style={{margin: 0, paddingLeft: 18, opacity: 0.85, display: 'flex', flexDirection: 'column', gap: 4}}>
                        <li>{t('agent.step1')}</li>
                        <li>{t('agent.step2')}</li>
                        <li>{t('agent.step3')}</li>
                    </ol>
                    <button className="action primary" onClick={() => onToggleModule(true)}>
                        {t('agent.enableBtn')}
                    </button>
                </div>
            ) : (
                <>
                    {/* Header status + Kill Switch */}
                    <div style={{display: 'flex', flexDirection: 'column', gap: 6, padding: 6, borderRadius: 6, background: 'var(--bg-elev, rgba(255,255,255,0.04))'}}>
                        <div style={{display: 'flex', alignItems: 'center', gap: 6, fontSize: 12}}>
                            <span style={{
                                width: 8, height: 8, borderRadius: '50%', flexShrink: 0,
                                background: status?.paused ? '#d29922' : status?.running ? '#3fb950' : '#8b949e',
                            }}/>
                            <span style={{fontWeight: 600, flex: 1}}>
                                {status?.paused ? t('agent.paused') : status?.running ? t('agent.running') : t('agent.stopped')}
                            </span>
                            <button
                                className={'mini ' + (status?.paused ? 'primary' : 'danger')}
                                title={t('agent.killSwitchTip')}
                                onClick={() => MCPSetPaused(!status?.paused)}
                            >
                                {status?.paused ? t('agent.resume') : t('agent.pause')}
                            </button>
                            <button className="mini" title={t('agent.disableBtn')} onClick={() => onToggleModule(false)}>
                                ⏻
                            </button>
                        </div>

                        <div style={{display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, fontSize: 11}}>
                            <span style={{opacity: 0.8}}>{t('agent.modeLabel')}</span>
                            <select
                                value={status?.mode || 'semi-auto'}
                                onChange={e => MCPSetMode(e.target.value).catch(err => onNotify(String(err)))}
                                style={{fontSize: 11, padding: '2px 4px', flex: 1}}
                            >
                                <option value="semi-auto">{t('agent.modeSemi')}</option>
                                <option value="manual">{t('agent.modeManual')}</option>
                                <option value="full-auto">{t('agent.modeFull')}</option>
                            </select>
                        </div>

                        <div style={{display: 'flex', gap: 4}}>
                            <button className="mini primary" style={{flex: 1}} onClick={() => copyText(agentPromptMessage, t('agent.promptLabel'))}>
                                📋 {t('agent.copyPrompt')}
                            </button>
                            <button className="mini" onClick={() => setShowSetup(s => !s)}>
                                {showSetup ? t('agent.hideSetup') : t('agent.showSetup')}
                            </button>
                        </div>
                    </div>

                    {/* Setup guide collapsible */}
                    {showSetup && (
                        <div style={{
                            padding: 6, borderRadius: 6, fontSize: 11, lineHeight: 1.45,
                            background: 'var(--bg-deep, rgba(0,0,0,0.25))',
                            display: 'flex', flexDirection: 'column', gap: 6, maxHeight: 220, overflowY: 'auto',
                        }}>
                            <div style={{opacity: 0.9}}>{t('agent.setupHint')}</div>
                            <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'center'}}>
                                <strong>Stdio (Claude / Cursor / Antigravity)</strong>
                                <button className="mini" onClick={() => copyText(stdioConfigJSON, 'Stdio JSON')}>{t('agent.copy')}</button>
                            </div>
                            <pre style={{margin: 0, fontSize: 10, overflowX: 'auto'}}>{stdioConfigJSON}</pre>
                            <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'center'}}>
                                <strong>HTTP / SSE ({status?.listenAddr})</strong>
                                <div style={{display: 'flex', gap: 4}}>
                                    <button className="mini" onClick={() => copyText(httpConfigJSON, 'HTTP JSON')}>{t('agent.copy')}</button>
                                    <button className="mini" onClick={() => MCPRegenerateToken().then(() => onNotify(t('agent.tokenRotated')))}>{t('agent.rotateToken')}</button>
                                </div>
                            </div>
                            <pre style={{margin: 0, fontSize: 10, overflowX: 'auto'}}>{httpConfigJSON}</pre>
                        </div>
                    )}

                    {/* Pending Approvals (Semi-auto sensitive commands or Manual mode) */}
                    {pending.length > 0 && (
                        <div style={{display: 'flex', flexDirection: 'column', gap: 6}}>
                            <div style={{fontSize: 11, fontWeight: 600, color: '#f0b429'}}>
                                ⚠ {t('agent.pendingTitle')} ({pending.length})
                            </div>
                            {pending.map(req => (
                                <div key={req.id} style={{
                                    padding: 8, borderRadius: 6,
                                    border: '1px solid #f0b429',
                                    background: 'rgba(240, 180, 41, 0.10)',
                                    display: 'flex', flexDirection: 'column', gap: 6, fontSize: 11,
                                }}>
                                    <div style={{display: 'flex', justifyContent: 'space-between', gap: 4}}>
                                        <strong>{req.agentName}</strong>
                                        <span style={{opacity: 0.8}}>{req.target || req.tool}</span>
                                    </div>
                                    <div style={{opacity: 0.85}}>{req.reason}</div>
                                    {req.command && (
                                        <pre style={{
                                            margin: 0, padding: '4px 6px', borderRadius: 4,
                                            background: 'rgba(0,0,0,0.35)', fontSize: 11,
                                            whiteSpace: 'pre-wrap', wordBreak: 'break-all',
                                        }}>{req.command}</pre>
                                    )}
                                    <div style={{display: 'flex', gap: 4}}>
                                        <button className="mini primary" style={{flex: 1}} onClick={() => resolve(req.id, 'approve')}>
                                            ✓ {t('agent.approve')}
                                        </button>
                                        <button className="mini danger" style={{flex: 1}} onClick={() => resolve(req.id, 'deny')}>
                                            ✕ {t('agent.deny')}
                                        </button>
                                        <button className="mini" onClick={() => setCustomOpen(p => ({...p, [req.id]: !p[req.id]}))}>
                                            {t('agent.other')}
                                        </button>
                                    </div>
                                    {customOpen[req.id] && (
                                        <div style={{display: 'flex', gap: 4}}>
                                            <input
                                                autoFocus
                                                value={customInputs[req.id] || ''}
                                                onChange={e => setCustomInputs(p => ({...p, [req.id]: e.target.value}))}
                                                onKeyDown={e => { if (e.key === 'Enter') resolve(req.id, 'custom') }}
                                                placeholder={t('agent.otherPh')}
                                                style={{flex: 1, minWidth: 0, fontSize: 11}}
                                            />
                                            <button className="mini primary" onClick={() => resolve(req.id, 'custom')}>
                                                {t('agent.sendAlt')}
                                            </button>
                                        </div>
                                    )}
                                </div>
                            ))}
                        </div>
                    )}

                    {/* Connected Devices / Sessions */}
                    <div style={{display: 'flex', flexDirection: 'column', gap: 4}}>
                        <div style={{fontSize: 11, fontWeight: 600, opacity: 0.8}}>
                            {t('agent.devicesTitle')} ({sessions.length})
                        </div>
                        {sessions.length === 0 ? (
                            <div style={{fontSize: 11, opacity: 0.6, padding: '2px 0'}}>{t('agent.noDevices')}</div>
                        ) : (
                            <div style={{display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 130, overflowY: 'auto'}}>
                                {sessions.map(s => (
                                    <div key={s.sessionId} onClick={() => s.active && onFocusSession(s.sessionId)} style={{
                                        padding: '5px 6px', borderRadius: 4, fontSize: 11,
                                        cursor: s.active ? 'pointer' : 'default',
                                        opacity: s.active ? 1 : 0.55,
                                        background: 'var(--bg-elev, rgba(255,255,255,0.04))',
                                        display: 'flex', flexDirection: 'column', gap: 2,
                                    }}>
                                        <div style={{display: 'flex', alignItems: 'center', gap: 5}}>
                                            <span style={{width: 6, height: 6, borderRadius: '50%', background: s.active ? '#3fb950' : '#8b949e'}}/>
                                            <strong style={{flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap'}}>{s.title}</strong>
                                            <span style={{opacity: 0.7}}>{s.kind}</span>
                                            {s.active && (
                                                <button className="mini danger" title={t('tab.close')}
                                                        onClick={e => { e.stopPropagation(); TermClose(s.sessionId).catch(() => {}) }}>
                                                    ×
                                                </button>
                                            )}
                                        </div>
                                        <div style={{display: 'flex', justifyContent: 'space-between', opacity: 0.7, fontSize: 10}}>
                                            <span>{s.agentName} · {t('agent.cmdCount', {count: s.commandCount})}</span>
                                            <span>{fmtTime(s.connectedAt)}</span>
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>

                    {/* Command & Action Audit Log */}
                    <div style={{flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column', gap: 4, borderTop: '1px solid var(--border, #30363d)', paddingTop: 6}}>
                        <div style={{display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11, fontWeight: 600, opacity: 0.8}}>
                            <span>{t('agent.logTitle')} ({filteredEntries.length})</span>
                            <button className="mini" onClick={() => MCPClearActivity()}>{t('scripts.clear')}</button>
                        </div>
                        <input
                            value={filter}
                            onChange={e => setFilter(e.target.value)}
                            placeholder={t('agent.filterPh')}
                            style={{fontSize: 11, padding: '3px 6px'}}
                        />
                        <div style={{flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 4}}>
                            {filteredEntries.length === 0 ? (
                                <div style={{fontSize: 11, opacity: 0.6, padding: '4px 0'}}>{t('agent.noLogs')}</div>
                            ) : filteredEntries.map(e => (
                                <div key={e.id} onClick={() => e.sessionId && onFocusSession(e.sessionId)} style={{
                                    padding: '4px 6px', borderRadius: 4, fontSize: 11,
                                    cursor: e.sessionId ? 'pointer' : 'default',
                                    background: 'var(--bg-deep, rgba(0,0,0,0.22))',
                                    borderLeft: `2px solid ${e.status === 'ok' ? '#3fb950' : e.status === 'custom' ? '#58a6ff' : e.status === 'pending' ? '#f0b429' : '#f85149'}`,
                                    display: 'flex', flexDirection: 'column', gap: 2,
                                }}>
                                    <div style={{display: 'flex', justifyContent: 'space-between', gap: 4, fontSize: 10, opacity: 0.75}}>
                                        <span>{fmtTime(e.timestamp)} · {e.target || e.tool}</span>
                                        <span>{e.tool} ({e.status})</span>
                                    </div>
                                    {e.command && (
                                        <code style={{fontSize: 11, wordBreak: 'break-all', color: 'var(--fg, #e6edf3)'}}>
                                            $ {e.command}
                                        </code>
                                    )}
                                    {e.userNote && (
                                        <div style={{fontSize: 10, color: '#58a6ff'}}>↳ {e.userNote}</div>
                                    )}
                                    {e.status === 'error' && e.detail && (
                                        <div style={{fontSize: 10, color: '#f85149'}}>{e.detail}</div>
                                    )}
                                </div>
                            ))}
                        </div>
                    </div>
                </>
            )}
        </div>
    )
}
