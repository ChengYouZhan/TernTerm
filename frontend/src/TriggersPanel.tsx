import {useEffect, useState} from 'react'
import {TriggerDelete, TriggerList, TriggerSave, TriggerTest} from '../wailsjs/go/main/App'
import {trigger} from '../wailsjs/go/models'
import {useI18n} from './i18n'

export type TriggerHitEvent = {
    sessionId: string
    ruleId: string
    ruleName: string
    action: string
    color?: string
    message?: string
    line: string
}

const ALL_KINDS = ['local', 'ssh', 'serial', 'adb'] as const
const HIGHLIGHT_COLORS = ['#f0b429', '#f85149', '#3fb950', '#58a6ff', '#bc8cff']

type Draft = {
    id: string
    name: string
    enabled: boolean
    kinds: string[]
    machine: string
    pattern: string
    isRegex: boolean
    ignoreCase: boolean
    cooldownMs: number
    once: boolean
    doSend: boolean
    sendText: string
    sendDelayMs: number
    doNotify: boolean
    notifyMsg: string
    doHighlight: boolean
    highlightColor: string
}

function emptyDraft(): Draft {
    return {
        id: '',
        name: '',
        enabled: true,
        kinds: [],
        machine: '',
        pattern: '',
        isRegex: false,
        ignoreCase: false,
        cooldownMs: 1000,
        once: false,
        doSend: false,
        sendText: '',
        sendDelayMs: 0,
        doNotify: true,
        notifyMsg: '',
        doHighlight: false,
        highlightColor: HIGHLIGHT_COLORS[0],
    }
}

function ruleToDraft(r: trigger.Rule): Draft {
    const send = r.actions?.find(a => a.type === 'send')
    const notify = r.actions?.find(a => a.type === 'notify')
    const hi = r.actions?.find(a => a.type === 'highlight')
    return {
        id: r.id,
        name: r.name,
        enabled: r.enabled,
        kinds: r.kinds ? [...r.kinds] : [],
        machine: r.machine ?? '',
        pattern: r.pattern,
        isRegex: !!r.isRegex,
        ignoreCase: !!r.ignoreCase,
        cooldownMs: r.cooldownMs || 1000,
        once: !!r.once,
        doSend: !!send,
        sendText: send?.text ?? '',
        sendDelayMs: send?.delayMs ?? 0,
        doNotify: !!notify,
        notifyMsg: notify?.message ?? '',
        doHighlight: !!hi,
        highlightColor: hi?.color || HIGHLIGHT_COLORS[0],
    }
}

function draftToRule(d: Draft): trigger.Rule {
    const actions: trigger.Action[] = []
    if (d.doSend) {
        actions.push({type: 'send', text: d.sendText, delayMs: d.sendDelayMs || 0} as trigger.Action)
    }
    if (d.doNotify) {
        actions.push({type: 'notify', message: d.notifyMsg.trim()} as trigger.Action)
    }
    if (d.doHighlight) {
        actions.push({type: 'highlight', color: d.highlightColor} as trigger.Action)
    }
    return {
        id: d.id,
        name: d.name.trim(),
        enabled: d.enabled,
        kinds: d.kinds,
        machine: d.machine.trim(),
        pattern: d.pattern,
        isRegex: d.isRegex,
        ignoreCase: d.ignoreCase,
        actions,
        cooldownMs: d.cooldownMs || 1000,
        once: d.once,
    } as trigger.Rule
}

export default function TriggersPanel({enabled, compact = false, onOpenModules}: {
    enabled: boolean, compact?: boolean, onOpenModules: () => void
}) {
    const {t} = useI18n()
    const [rules, setRules] = useState<trigger.Rule[]>([])
    const [editing, setEditing] = useState<Draft | null>(null)
    const [err, setErr] = useState('')
    const [sample, setSample] = useState('')
    const [testRes, setTestRes] = useState<trigger.TestResult | null>(null)

    const load = () => {
        TriggerList().then(r => setRules(r ?? [])).catch(() => {})
    }
    useEffect(() => { load() }, [])

    if (!enabled) {
        return (
            <div className="settings-section">
                <div className="hint">{t('triggers.off')}</div>
                <div><button onClick={onOpenModules}>{t('settings.openModules')}</button></div>
            </div>
        )
    }

    const saveDraft = async () => {
        if (!editing) return
        setErr('')
        try {
            await TriggerSave(draftToRule(editing))
            setEditing(null)
            setTestRes(null)
            load()
        } catch (ex) {
            setErr(String(ex))
        }
    }

    const toggleRule = async (r: trigger.Rule) => {
        try {
            await TriggerSave({...r, enabled: !r.enabled} as trigger.Rule)
            load()
        } catch (ex) {
            setErr(String(ex))
        }
    }

    const delRule = async (id: string) => {
        await TriggerDelete(id)
        load()
    }

    const runTest = async () => {
        if (!editing) return
        const res = await TriggerTest(draftToRule(editing), sample)
        setTestRes(res)
    }

    if (editing) {
        const set = (patch: Partial<Draft>) => setEditing({...editing, ...patch})
        const toggleKind = (k: string) => {
            set({kinds: editing.kinds.includes(k) ? editing.kinds.filter(x => x !== k) : [...editing.kinds, k]})
        }
        return (
            <div className={'settings-section trigger-editor' + (compact ? ' compact' : '')}>
                <h4>{editing.id ? t('triggers.edit') : t('triggers.new')}</h4>
                <label className="row">
                    <span>{t('triggers.name')}</span>
                    <input value={editing.name} onChange={e => set({name: e.target.value})} placeholder={t('triggers.namePh')}/>
                </label>
                <label className="row">
                    <span>{t('triggers.pattern')}</span>
                    <input className="mono" value={editing.pattern} onChange={e => set({pattern: e.target.value})}
                           placeholder={editing.isRegex ? 'Kernel panic - (.+)' : 'login:'}/>
                </label>
                <div className="checks">
                    <label><input type="checkbox" checked={editing.isRegex} onChange={e => set({isRegex: e.target.checked})}/> Regex</label>
                    <label><input type="checkbox" checked={editing.ignoreCase} onChange={e => set({ignoreCase: e.target.checked})}/> {t('triggers.ignoreCase')}</label>
                    <label><input type="checkbox" checked={editing.once} onChange={e => set({once: e.target.checked})}/> {t('triggers.once')}</label>
                </div>
                <div className="row">
                    <span>{t('triggers.scope')}</span>
                    <div className="trigger-kinds">
                        {ALL_KINDS.map(k => (
                            <button key={k} type="button"
                                    className={'trigger-kind-chip' + (editing.kinds.includes(k) ? ' active' : '')}
                                    onClick={() => toggleKind(k)}>{k}</button>
                        ))}
                        <span className="hint" style={{marginLeft: 4}}>{editing.kinds.length === 0 ? t('triggers.allKinds') : ''}</span>
                    </div>
                </div>
                <label className="row">
                    <span>{t('triggers.machine')}</span>
                    <input value={editing.machine} onChange={e => set({machine: e.target.value})} placeholder={t('triggers.machinePh')}/>
                </label>
                <label className="row">
                    <span>{t('triggers.cooldown')}</span>
                    <input type="number" min={100} step={100} value={editing.cooldownMs}
                           onChange={e => set({cooldownMs: parseInt(e.target.value, 10) || 1000})}/>
                </label>

                <div className="trigger-actions-box">
                    <div className="trigger-action-row">
                        <label><input type="checkbox" checked={editing.doNotify} onChange={e => set({doNotify: e.target.checked})}/> {t('triggers.actNotify')}</label>
                        {editing.doNotify && (
                            <input value={editing.notifyMsg} onChange={e => set({notifyMsg: e.target.value})}
                                   placeholder={t('triggers.notifyPh')}/>
                        )}
                    </div>
                    <div className="trigger-action-row">
                        <label><input type="checkbox" checked={editing.doHighlight} onChange={e => set({doHighlight: e.target.checked})}/> {t('triggers.actHighlight')}</label>
                        {editing.doHighlight && (
                            <div className="trigger-colors">
                                {HIGHLIGHT_COLORS.map(c => (
                                    <button key={c} type="button"
                                            className={'trigger-color-dot' + (editing.highlightColor === c ? ' active' : '')}
                                            style={{background: c}} onClick={() => set({highlightColor: c})}/>
                                ))}
                            </div>
                        )}
                    </div>
                    <div className="trigger-action-row">
                        <label><input type="checkbox" checked={editing.doSend} onChange={e => set({doSend: e.target.checked})}/> {t('triggers.actSend')}</label>
                        {editing.doSend && (
                            <div className="trigger-send-fields">
                                <input className="mono" value={editing.sendText} onChange={e => set({sendText: e.target.value})}
                                       placeholder={'root\\r  (supports \\r \\n \\x03 $1)'}/>
                                <input type="number" min={0} step={50} style={{width: 90}} value={editing.sendDelayMs}
                                       onChange={e => set({sendDelayMs: parseInt(e.target.value, 10) || 0})}
                                       title={t('triggers.delayTip')} placeholder="delay ms"/>
                            </div>
                        )}
                    </div>
                </div>

                <div className="trigger-tester">
                    <div className="trigger-tester-head">
                        <span>{t('triggers.tester')}</span>
                        <button type="button" onClick={runTest}>{t('triggers.testBtn')}</button>
                    </div>
                    <textarea rows={2} className="mono" value={sample} onChange={e => setSample(e.target.value)}
                              placeholder={t('triggers.testPh')}/>
                    {testRes && (
                        <div className={'hint ' + (testRes.error ? 'form-error' : '')}>
                            {testRes.error
                                ? testRes.error
                                : testRes.matched
                                    ? t('triggers.testMatched', {count: testRes.lines?.length ?? 0})
                                    : t('triggers.testNoMatch')}
                        </div>
                    )}
                </div>

                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button type="button" onClick={() => { setEditing(null); setErr(''); setTestRes(null) }}>{t('triggers.cancel')}</button>
                    <button type="button" className="primary" onClick={saveDraft}>{t('triggers.save')}</button>
                </div>
            </div>
        )
    }

    return (
        <div className={'settings-section' + (compact ? ' compact' : '')}>
            <div className="trigger-header">
                <div className="hint">{t('triggers.hint')}</div>
                <button className="primary" onClick={() => setEditing(emptyDraft())}>{t('triggers.add')}</button>
            </div>
            {err && <div className="form-error">{err}</div>}
            {rules.length === 0 && <div className="empty">{t('triggers.empty')}</div>}
            <div className="trigger-list">
                {rules.map(r => (
                    <div className={'trigger-card' + (r.enabled ? '' : ' disabled')} key={r.id}>
                        <input type="checkbox" checked={r.enabled} onChange={() => toggleRule(r)}/>
                        <div className="trigger-card-body grow">
                            <div className="trigger-card-title">
                                <span>{r.name}</span>
                                {r.isRegex && <span className="kind">regex</span>}
                                {r.once && <span className="kind">once</span>}
                                {(r.kinds ?? []).map(k => <span className={'kind kind-' + k} key={k}>{k}</span>)}
                            </div>
                            <div className="trigger-card-sub mono">
                                {r.pattern}
                                {' · '}
                                {(r.actions ?? []).map(a => a.type).join(', ')}
                            </div>
                        </div>
                        <button onClick={() => setEditing(ruleToDraft(r))}>{t('triggers.editBtn')}</button>
                        <button className="close" onClick={() => delRule(r.id)}>×</button>
                    </div>
                ))}
            </div>
        </div>
    )
}
