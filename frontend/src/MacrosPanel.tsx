import {useCallback, useEffect, useMemo, useState} from 'react'
import {MacroDelete, MacroList, MacroRun, MacroSave, MacroStop} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {macro} from '../wailsjs/go/models'
import {useI18n} from './i18n'
import {Modal, Row} from './Dialogs'
import {focusTerminal} from './plugins/bus'

type RunState = {
    sessionId: string
    macroId: string
    macroName: string
    step: number
    total: number
    running: boolean
    error?: string
}

type Props = {
    terminalId: string | null
    visible: boolean
    onNotify?: (msg: string) => void
}

type MacroDraft = {
    id: string
    name: string
    group?: string
    steps: macro.Step[]
}

const emptyStep = (): macro.Step => ({kind: 'send', text: '', enter: true, delayMs: 500, regex: false, timeoutMs: 15000})

export default function MacrosPanel({terminalId, visible, onNotify}: Props) {
    const {t} = useI18n()
    const [items, setItems] = useState<macro.Macro[]>([])
    const [filter, setFilter] = useState('')
    const [editing, setEditing] = useState<MacroDraft | null>(null)
    const [runState, setRunState] = useState<RunState | null>(null)
    const [err, setErr] = useState('')

    const reload = useCallback(() => {
        MacroList().then(l => setItems(l ?? [])).catch(e => setErr(String(e)))
    }, [])

    useEffect(() => { reload() }, [reload])
    useEffect(() => EventsOn('macro:state', (st: RunState) => {
        setRunState(st)
        if (!st.running && st.error && st.error !== 'canceled' && onNotify) {
            onNotify(`[${st.macroName}] ${st.error}`)
        }
    }), [onNotify])

    const filtered = useMemo(() => {
        const q = filter.trim().toLowerCase()
        if (!q) return items
        return items.filter(m =>
            m.name.toLowerCase().includes(q) ||
            (m.group ?? '').toLowerCase().includes(q) ||
            m.steps.some(s => (s.text ?? '').toLowerCase().includes(q))
        )
    }, [items, filter])

    const run = async (m: macro.Macro) => {
        if (!terminalId) { setErr(t('macro.noTerminal')); return }
        setErr('')
        try {
            await MacroRun(terminalId, m.id)
            focusTerminal(terminalId)
        } catch (e) {
            setErr(String(e))
        }
    }

    const save = async () => {
        if (!editing) return
        setErr('')
        try {
            await MacroSave(editing as macro.Macro)
            setEditing(null)
            reload()
        } catch (e) {
            setErr(String(e))
        }
    }

    const del = async (m: macro.Macro) => {
        if (!confirm(t('macro.deleteConfirm', {name: m.name}))) return
        await MacroDelete(m.id).catch(e => setErr(String(e)))
        reload()
    }

    const updateStep = (idx: number, patch: Partial<macro.Step>) => {
        if (!editing) return
        const steps = editing.steps.slice()
        steps[idx] = {...steps[idx], ...patch}
        setEditing({...editing, steps})
    }

    const activeOnCurrent = runState?.running && runState.sessionId === terminalId

    return (
        <div className="macro-pane" style={{display: visible ? 'flex' : 'none'}}>
            <div className="macro-head">
                <input className="sftp-filter-input" value={filter} onChange={e => setFilter(e.target.value)}
                       placeholder={t('macro.filter')} spellCheck={false}/>
                <button className="settings-btn" onClick={() => {
                    setErr('')
                    setEditing({id: '', name: '', group: '', steps: [emptyStep()]})
                }}>{t('macro.new')}</button>
            </div>

            {err && <div className="sftp-error" onClick={() => setErr('')}>{err}</div>}

            {activeOnCurrent && runState && (
                <div className="macro-running">
                    <span className="grow mono">{runState.macroName} ({runState.step}/{runState.total})</span>
                    <button className="settings-btn" onClick={() => MacroStop(runState.sessionId)}>{t('macro.stop')}</button>
                </div>
            )}

            <div className="macro-list">
                {filtered.length === 0 && <div className="empty">{t('macro.empty')}</div>}
                {filtered.map(m => (
                    <div key={m.id} className="macro-row">
                        <div className="macro-row-main" onClick={() => run(m)} title={t('macro.runTip')}>
                            <div className="macro-row-name">
                                <span className="macro-play">▶</span>
                                <span>{m.name}</span>
                                {m.group && <span className="macro-group">{m.group}</span>}
                            </div>
                            <div className="macro-row-sub mono">
                                {m.steps.length === 1 && m.steps[0].kind === 'send'
                                    ? m.steps[0].text
                                    : t('macro.stepsCount', {count: m.steps.length})}
                            </div>
                        </div>
                        <button className="macro-icon-btn" title={t('triggers.editBtn')}
                                onClick={() => { setErr(''); setEditing({...m, steps: m.steps.map(s => ({...s}))}) }}>✎</button>
                        <button className="macro-icon-btn danger" title={t('home.remove')}
                                onClick={() => del(m)}>×</button>
                    </div>
                ))}
            </div>

            {editing && (
                <Modal title={editing.id ? t('macro.editTitle') : t('macro.newTitle')} onClose={() => setEditing(null)}>
                    <div className="form">
                        <Row label={t('triggers.name')}>
                            <input value={editing.name} onChange={e => setEditing({...editing, name: e.target.value})}
                                   placeholder={t('macro.namePh')} autoFocus/>
                        </Row>
                        <Row label={t('macro.group')}>
                            <input value={editing.group ?? ''} onChange={e => setEditing({...editing, group: e.target.value})}
                                   placeholder={t('macro.groupPh')}/>
                        </Row>
                        <div className="macro-steps-head">
                            <span>{t('macro.steps')}</span>
                            <button type="button" className="settings-btn" onClick={() => setEditing({...editing, steps: [...editing.steps, emptyStep()]})}>
                                {t('macro.addStep')}
                            </button>
                        </div>
                        <div className="macro-steps-edit">
                            {editing.steps.map((s, i) => (
                                <div key={i} className="macro-step-card">
                                    <select value={s.kind} onChange={e => updateStep(i, {kind: e.target.value})}>
                                        <option value="send">{t('macro.kindSend')}</option>
                                        <option value="delay">{t('macro.kindDelay')}</option>
                                        <option value="wait">{t('macro.kindWait')}</option>
                                    </select>
                                    {s.kind === 'send' && (
                                        <>
                                            <input className="grow mono" value={s.text ?? ''} placeholder="command…"
                                                   onChange={e => updateStep(i, {text: e.target.value})}/>
                                            <label className="macro-chk" title="Enter">
                                                <input type="checkbox" checked={!!s.enter}
                                                       onChange={e => updateStep(i, {enter: e.target.checked})}/>
                                                ↵
                                            </label>
                                        </>
                                    )}
                                    {s.kind === 'delay' && (
                                        <input type="number" min={0} step={100} className="grow mono"
                                               value={s.delayMs ?? 500}
                                               onChange={e => updateStep(i, {delayMs: Number(e.target.value) || 0})}/>
                                    )}
                                    {s.kind === 'wait' && (
                                        <>
                                            <input className="grow mono" value={s.text ?? ''} placeholder={t('macro.waitPh')}
                                                   onChange={e => updateStep(i, {text: e.target.value})}/>
                                            <label className="macro-chk" title="Regex">
                                                <input type="checkbox" checked={!!s.regex}
                                                       onChange={e => updateStep(i, {regex: e.target.checked})}/>
                                                .*
                                            </label>
                                        </>
                                    )}
                                    <button type="button" className="macro-icon-btn danger"
                                            disabled={editing.steps.length <= 1}
                                            onClick={() => setEditing({...editing, steps: editing.steps.filter((_, j) => j !== i)})}>×</button>
                                </div>
                            ))}
                        </div>
                        {err && <div className="settings-item-err">{err}</div>}
                        <div className="actions">
                            <button type="button" onClick={() => setEditing(null)}>{t('triggers.cancel')}</button>
                            <button type="button" className="primary" onClick={save}>{t('triggers.save')}</button>
                        </div>
                    </div>
                </Modal>
            )}
        </div>
    )
}
