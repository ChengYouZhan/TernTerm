import {useEffect, useState} from 'react'
import {
    DisablePlugin, EnablePlugin, LLMModels, LLMSettings, OpenPluginFolder, PluginPermissions, SetLLMSettings,
} from '../../wailsjs/go/main/App'
import {plugin} from '../../wailsjs/go/models'
import {Modal, Row} from '../Dialogs'
import {ComboBox} from '../ComboBox'
import {useI18n} from '../i18n'

/** Plugins management panel inside Settings: switch plugins on (after consent) and off. */
export function PluginsPanel({plugins, onChange, onOpenLLMSettings, onError}: {
    plugins: plugin.Info[]
    onChange: () => void
    onOpenLLMSettings: () => void
    onError: (e: string) => void
}) {
    const {t} = useI18n()
    const [consent, setConsent] = useState<plugin.Info | null>(null)
    const [localErr, setLocalErr] = useState('')

    const toggle = async (p: plugin.Info) => {
        setLocalErr('')
        if (p.enabled) {
            await DisablePlugin(p.id).catch(e => { setLocalErr(String(e)); onError(String(e)) })
            onChange()
        } else {
            setConsent(p)
        }
    }

    const openFolder = async () => {
        setLocalErr('')
        try {
            await OpenPluginFolder()
        } catch (e) {
            setLocalErr(String(e))
            onError(String(e))
        }
    }

    return (
        <div className="settings-section">
            <div className="hint">{t('plugins.hint')}</div>
            <div className="settings-list">
                {plugins.length === 0 && <div className="empty">{t('plugins.none')}</div>}
                {plugins.map(p => {
                    const hasLLM = p.enabled && (p.granted?.includes('llm') ?? false)
                    return (
                        <div className="settings-item" key={p.id} title={p.error || p.description}>
                            <input type="checkbox" checked={p.enabled} disabled={!!p.error} onChange={() => toggle(p)}/>
                            <div className="settings-item-body" onClick={() => !p.error && toggle(p)}>
                                <div className="settings-item-title">
                                    <span>{p.icon ? p.icon + ' ' : ''}{p.name}</span>
                                    <span className="muted small">v{p.version}</span>
                                    {p.error && <span className="state">error</span>}
                                    {!p.error && !p.enabled && (p.missing?.length ?? 0) > 0 && p.granted.length > 0 &&
                                        <span className="state">needs OK</span>}
                                </div>
                                {p.description && <div className="settings-item-desc">{p.description}</div>}
                                {p.error && <div className="settings-item-err">{p.error}</div>}
                            </div>
                            {hasLLM && (
                                <button className="dock-tool" title={t('plugins.settings')}
                                        onClick={e => { e.stopPropagation(); onOpenLLMSettings() }}>
                                    ⚙
                                </button>
                            )}
                        </div>
                    )
                })}
            </div>
            {localErr && <div className="form-error">{localErr}</div>}
            <div className="plugin-actions">
                <button className="link" onClick={openFolder}>
                    {t('plugins.openFolder')}
                </button>
            </div>
            {consent && <ConsentDialog p={consent} onClose={() => setConsent(null)} onDone={() => { setConsent(null); onChange() }}/>}
        </div>
    )
}

function ConsentDialog({p, onClose, onDone}: { p: plugin.Info, onClose: () => void, onDone: () => void }) {
    const {t} = useI18n()
    const [texts, setTexts] = useState<Record<string, string>>({})
    const [err, setErr] = useState('')
    useEffect(() => { PluginPermissions().then(setTexts) }, [])

    const enable = async () => {
        try {
            await EnablePlugin(p.id, p.permissions ?? [])
            onDone()
        } catch (e) {
            setErr(String(e))
        }
    }

    return (
        <Modal title={t('plugins.enableTitle', {name: p.name})} onClose={onClose}>
            <div className="form">
                {p.description && <div>{p.description}</div>}
                <div className="hint">
                    {p.source === 'user' ? t('plugins.fromUser') : t('plugins.bundled')}
                    {(p.permissions ?? []).length ? t('plugins.asksTo') : t('plugins.noPerms')}
                </div>
                <ul className="perms">
                    {(p.permissions ?? []).map(x => <li key={x}><b>{texts[x] ?? x}</b> <span className="muted">({x})</span></li>)}
                </ul>
                <div className="hint">{t('plugins.sandboxNote')}</div>
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button onClick={onClose}>{t('llm.cancel')}</button>
                    <button className="primary" onClick={enable}>{t('plugins.allowEnable')}</button>
                </div>
            </div>
        </Modal>
    )
}

/** Standalone modal for Local LLM settings, opened from a plugin's gear button. */
export function LLMSettingsDialog({onClose}: { onClose: () => void }) {
    const {t} = useI18n()
    return (
        <Modal title={t('settings.tab.llm')} onClose={onClose}>
            <div style={{padding: '14px 16px 16px'}}>
                <LLMSettingsPanel onSaved={onClose}/>
            </div>
        </Modal>
    )
}

/** Local LLM configuration form. */
export function LLMSettingsPanel({onSaved}: { onSaved?: () => void } = {}) {
    const {t} = useI18n()
    const [baseUrl, setBaseUrl] = useState('')
    const [model, setModel] = useState('')
    const [think, setThink] = useState('')
    const [hasKey, setHasKey] = useState(false)
    const [apiKey, setApiKey] = useState('')
    const [clearKey, setClearKey] = useState(false)
    const [models, setModels] = useState<string[]>([])
    const [status, setStatus] = useState('')
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)

    useEffect(() => {
        let live = true
        LLMSettings().then(s => {
            if (!live) return
            setBaseUrl(s.baseUrl); setModel(s.model); setThink(s.think || ''); setHasKey(s.hasKey)
            // Fill the model menu from the saved server without making the
            // user press Test; a server that is down just leaves it empty.
            if (s.baseUrl) LLMModels().then(l => { if (live) setModels(l ?? []) }).catch(() => {})
        })
        return () => { live = false }
    }, [])

    // Save the URL first so "Test" talks to what's typed in.
    const test = async () => {
        setBusy(true); setErr(''); setStatus('')
        try {
            await SetLLMSettings({baseUrl, model, think, hasKey} as any, apiKey, clearKey)
            const list = (await LLMModels()) ?? []
            setModels(list)
            setStatus(list.length ? `Connected: ${list.length} model(s) available.` : 'Connected, but the server lists no models.')
            if (!model && list.length) setModel(list[0])
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    const save = async () => {
        setErr(''); setStatus('')
        try {
            await SetLLMSettings({baseUrl, model, think, hasKey} as any, apiKey, clearKey)
            const s = await LLMSettings()
            setHasKey(s.hasKey)
            setApiKey('')
            setClearKey(false)
            setStatus(t('llm.saved'))
            if (onSaved) onSaved()
        } catch (e) {
            setErr(String(e))
        }
    }

    return (
        <div className="form settings-form">
            <div className="hint">{t('llm.hint')}</div>
            <Row label={t('llm.serverUrl')}>
                <input value={baseUrl} onChange={e => setBaseUrl(e.target.value)} spellCheck={false}
                       placeholder="http://localhost:11434/v1"/>
            </Row>
            <Row label={t('llm.model')}>
                <ComboBox value={model} onChange={setModel} options={models} buttonLabel={t('llm.model')}
                          inputProps={{spellCheck: false, placeholder: t('llm.modelPlaceholder')}}/>
            </Row>
            <Row label={t('llm.thinking')}>
                <select value={think} onChange={e => setThink(e.target.value)}>
                    <option value="">{t('llm.thinkAuto')}</option>
                    <option value="off">{t('llm.thinkOff')}</option>
                    <option value="low">{t('llm.thinkLow')}</option>
                    <option value="medium">{t('llm.thinkMedium')}</option>
                    <option value="high">{t('llm.thinkHigh')}</option>
                </select>
            </Row>
            <Row label={t('llm.apiKey')}>
                <input type="password" value={apiKey} onChange={e => { setApiKey(e.target.value); setClearKey(false) }}
                       placeholder={hasKey && !clearKey ? t('llm.keySaved') : t('llm.keyOptional')}/>
            </Row>
            {hasKey && (
                <label className="check">
                    <input type="checkbox" checked={clearKey} onChange={e => setClearKey(e.target.checked)}/> {t('llm.removeKey')}
                </label>
            )}
            {status && <div className="hint ok">{status}</div>}
            {err && <div className="form-error">{err}</div>}
            <div className="buttons">
                <button onClick={test} disabled={busy}>{busy ? t('llm.testing') : t('llm.test')}</button>
                <button className="primary" onClick={save} disabled={!model.trim()}>{t('llm.save')}</button>
            </div>
        </div>
    )
}
