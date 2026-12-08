import {useEffect, useState} from 'react'
import {
    DisablePlugin, EnablePlugin, LLMModels, LLMSettings, OpenPluginFolder, PluginPermissions, SetLLMSettings,
} from '../../wailsjs/go/main/App'
import {plugin} from '../../wailsjs/go/models'
import {Modal, Row} from '../Dialogs'

/** Plugins list for the Home pane: switch plugins on (after consent) and off. */
export function PluginsSection({plugins, onChange, onOpenLLMSettings, onError}: {
    plugins: plugin.Info[]
    onChange: () => void
    onOpenLLMSettings: () => void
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
        <section>
            <h3>Plugins <span className="count">{plugins.filter(p => p.enabled).length}/{plugins.length}</span></h3>
            {plugins.length === 0 && <div className="empty">No plugins found</div>}
            {plugins.map(p => (
                <label className="module" key={p.id} title={p.error || p.description}>
                    <input type="checkbox" checked={p.enabled} disabled={!!p.error} onChange={() => toggle(p)}/>
                    <span className="grow">{p.icon ? p.icon + ' ' : ''}{p.name}</span>
                    {p.error && <span className="state">error</span>}
                    {!p.error && !p.enabled && (p.missing?.length ?? 0) > 0 && p.granted.length > 0 &&
                        <span className="state">needs OK</span>}
                </label>
            ))}
            <div className="plugin-actions">
                <button className="link" onClick={onOpenLLMSettings}>LLM settings…</button>
                <button className="link" onClick={() => OpenPluginFolder().catch(e => onError(String(e)))}>My plugins folder</button>
            </div>
            {consent && <ConsentDialog p={consent} onClose={() => setConsent(null)} onDone={() => { setConsent(null); onChange() }}/>}
        </section>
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

/** Where the local LLM server is and which model plugins use. */
export function LLMSettingsDialog({onClose}: { onClose: () => void }) {
    const [baseUrl, setBaseUrl] = useState('')
    const [model, setModel] = useState('')
    const [hasKey, setHasKey] = useState(false)
    const [apiKey, setApiKey] = useState('')
    const [clearKey, setClearKey] = useState(false)
    const [models, setModels] = useState<string[]>([])
    const [status, setStatus] = useState('')
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)

    useEffect(() => {
        LLMSettings().then(s => { setBaseUrl(s.baseUrl); setModel(s.model); setHasKey(s.hasKey) })
    }, [])

    // Save the URL first so "Test" talks to what's typed in.
    const test = async () => {
        setBusy(true); setErr(''); setStatus('')
        try {
            await SetLLMSettings({baseUrl, model, hasKey} as any, apiKey, clearKey)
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
        setErr('')
        try {
            await SetLLMSettings({baseUrl, model, hasKey} as any, apiKey, clearKey)
            onClose()
        } catch (e) {
            setErr(String(e))
        }
    }

    return (
        <Modal title="Local LLM" onClose={onClose}>
            <div className="form">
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
                    <button onClick={onClose}>Cancel</button>
                    <button className="primary" onClick={save} disabled={!model.trim()}>Save</button>
                </div>
            </div>
        </Modal>
    )
}
