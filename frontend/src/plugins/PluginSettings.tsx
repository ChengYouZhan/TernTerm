import {useEffect, useState} from 'react'
import {
    DisablePlugin, EnablePlugin, LLMModels, LLMSettings, OpenPluginFolder, PluginPermissions, SetLLMSettings,
} from '../../wailsjs/go/main/App'
import {plugin} from '../../wailsjs/go/models'
import {Modal, Row} from '../Dialogs'

/** Plugins management panel inside Settings: switch plugins on (after consent) and off. */
export function PluginsPanel({plugins, onChange, onError}: {
    plugins: plugin.Info[]
    onChange: () => void
    onError: (e: string) => void
}) {
    const [consent, setConsent] = useState<plugin.Info | null>(null)

    const toggle = async (p: plugin.Info) => {
        if (p.enabled) {
            await DisablePlugin(p.id).catch(e => onError(String(e)))
            onChange()
        } else {
            setConsent(p)
        }
    }

    return (
        <div className="settings-section">
            <div className="hint">
                Plugins run inside a sandboxed iframe with no network access. Enable a plugin to grant its requested permissions.
            </div>
            <div className="settings-list">
                {plugins.length === 0 && <div className="empty">No plugins found</div>}
                {plugins.map(p => (
                    <label className="settings-item" key={p.id} title={p.error || p.description}>
                        <input type="checkbox" checked={p.enabled} disabled={!!p.error} onChange={() => toggle(p)}/>
                        <div className="settings-item-body">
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
                    </label>
                ))}
            </div>
            <div className="plugin-actions">
                <button className="link" onClick={() => OpenPluginFolder().catch(e => onError(String(e)))}>
                    Open my plugins folder…
                </button>
            </div>
            {consent && <ConsentDialog p={consent} onClose={() => setConsent(null)} onDone={() => { setConsent(null); onChange() }}/>}
        </div>
    )
}

function ConsentDialog({p, onClose, onDone}: { p: plugin.Info, onClose: () => void, onDone: () => void }) {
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
        <Modal title={`Enable ${p.name}?`} onClose={onClose}>
            <div className="form">
                {p.description && <div>{p.description}</div>}
                <div className="hint">
                    {p.source === 'user' ? 'From your plugins folder. ' : 'Comes with FreeXtern. '}
                    {(p.permissions ?? []).length ? 'It asks to:' : 'It asks for no permissions.'}
                </div>
                <ul className="perms">
                    {(p.permissions ?? []).map(x => <li key={x}><b>{texts[x] ?? x}</b> <span className="muted">({x})</span></li>)}
                </ul>
                <div className="hint">Plugins run sandboxed with no network access; LLM prompts go only to the server in LLM settings.</div>
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button onClick={onClose}>Cancel</button>
                    <button className="primary" onClick={enable}>Allow and enable</button>
                </div>
            </div>
        </Modal>
    )
}

/** Local LLM configuration form embedded inside the Settings dialog. */
export function LLMSettingsPanel() {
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
        LLMSettings().then(s => { setBaseUrl(s.baseUrl); setModel(s.model); setThink(s.think || ''); setHasKey(s.hasKey) })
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
            setStatus('Saved.')
        } catch (e) {
            setErr(String(e))
        }
    }

    return (
        <div className="form settings-form">
            <div className="hint">
                Any OpenAI-compatible server: Ollama (<code>http://localhost:11434/v1</code>),
                LM Studio (<code>http://localhost:1234/v1</code>), llama.cpp server, vLLM…
            </div>
            <Row label="Server URL">
                <input value={baseUrl} onChange={e => setBaseUrl(e.target.value)} spellCheck={false}
                       placeholder="http://localhost:11434/v1"/>
            </Row>
            <Row label="Model">
                <input value={model} onChange={e => setModel(e.target.value)} list="llm-models" spellCheck={false}
                       placeholder="click Test to list models"/>
                <datalist id="llm-models">{models.map(m => <option key={m} value={m}/>)}</datalist>
            </Row>
            <Row label="Thinking">
                <select value={think} onChange={e => setThink(e.target.value)}>
                    <option value="">Auto (model default)</option>
                    <option value="off">Off (faster, skip reasoning)</option>
                    <option value="low">Low</option>
                    <option value="medium">Medium</option>
                    <option value="high">High</option>
                </select>
            </Row>
            <Row label="API key">
                <input type="password" value={apiKey} onChange={e => { setApiKey(e.target.value); setClearKey(false) }}
                       placeholder={hasKey && !clearKey ? 'Saved — leave blank to keep it' : 'Usually not needed for local servers'}/>
            </Row>
            {hasKey && (
                <label className="check">
                    <input type="checkbox" checked={clearKey} onChange={e => setClearKey(e.target.checked)}/> Remove the saved key
                </label>
            )}
            {status && <div className="hint ok">{status}</div>}
            {err && <div className="form-error">{err}</div>}
            <div className="buttons">
                <button onClick={test} disabled={busy}>{busy ? 'Testing…' : 'Test'}</button>
                <button className="primary" onClick={save} disabled={!model.trim()}>Save</button>
            </div>
        </div>
    )
}
