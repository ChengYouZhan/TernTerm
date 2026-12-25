import {ReactNode, useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {detectLang, Lang, LANG_LABELS} from '../i18n'
import {CLOUDFLARE_PROXY_CMD, proxyModeOf} from '../sshdraft'
import {api, HostKey, on, Profile, Session, UIConfig} from './api'
import {T, translator} from './strings'
import Term from './Term'

const STORED_KEY = 'secret:' // sshterm.StoredKeyPrefix
const hasKey = (p: Profile) => !!p.keyPath?.startsWith(STORED_KEY)
const title = (p: Profile) => p.name || p.host
const message = (e: unknown) => e instanceof Error ? e.message : String(e)
const NEW: Profile = {id: '', name: '', host: '', port: 22, user: '', auth: 'password'}

// What one connection attempt still needs from the user.
type Attempt = {
    profile: Profile
    password: string
    passphrase: string
    remember: boolean
    accept: string
    replace: string
}
type Step =
    | { kind: 'busy' }
    | { kind: 'access', url: string }
    | { kind: 'password' | 'passphrase', error: string }
    | { kind: 'key', error: string }
    | { kind: 'hostKey', hostKey: HostKey }
    | { kind: 'error', error: string }

function Sheet({title, children}: { title: string, children: ReactNode }) {
    return (
        <div className="backdrop">
            <div className="card" role="dialog" aria-label={title}>
                <h2>{title}</h2>
                {children}
            </div>
        </div>
    )
}

function Field({label, children}: { label: string, children: ReactNode }) {
    return <label className="field"><span>{label}</span>{children}</label>
}

function Connect({profile, t, onOpen, onClose}: {
    profile: Profile, t: T, onOpen: (s: Session) => void, onClose: () => void
}) {
    const [a, setA] = useState<Attempt>({
        profile, password: '', passphrase: '', remember: !!profile.hasPassword, accept: '', replace: '',
    })
    const [step, setStep] = useState<Step>({kind: 'busy'})
    const alive = useRef(true)
    const name = title(profile)

    const run = useCallback(async (at: Attempt) => {
        const p = at.profile
        setA(at)
        if (p.auth === 'key' ? !hasKey(p) : !p.hasPassword && !at.password) {
            setStep(p.auth === 'key' ? {kind: 'key', error: ''} : {kind: 'password', error: ''})
            return
        }
        setStep({kind: 'busy'})
        try {
            const r = await api.connect({
                profileId: p.id, name: p.name, host: p.host, port: p.port, user: p.user, auth: p.auth,
                password: at.password, keyPath: p.keyPath ?? '', passphrase: at.passphrase,
                proxyCommand: p.proxyCommand ?? '', acceptHostKey: at.accept, replaceHostKey: at.replace,
                cols: 80, rows: 24, // the terminal reports its real size when it opens
            })
            if (r.hostKey) {
                if (alive.current) setStep({kind: 'hostKey', hostKey: r.hostKey})
                return
            }
            if (!alive.current) { // the user gave up while it was connecting
                api.closeSession(r.session!.id)
                return
            }
            if (at.password && at.remember) await api.saveProfile(p, at.password, true).catch(() => {})
            onOpen({...r.session!, exited: false, reason: ''})
        } catch (e) {
            if (!alive.current) return
            const error = message(e)
            if (error.includes('enter its passphrase') || error.includes('decryption password incorrect')) {
                setStep({kind: 'passphrase', error: at.passphrase ? error : ''})
            } else if (p.auth !== 'key' && error.includes('unable to authenticate')) {
                setStep({kind: 'password', error})
            } else {
                setStep({kind: 'error', error})
            }
        }
    }, [onOpen])

    useEffect(() => {
        alive.current = true
        const off = on<string>('access:login', url => setStep(url ? {kind: 'access', url} : {kind: 'busy'}))
        run(a)
        return () => { alive.current = false; off() }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [])

    const cancel = () => { api.cancelLogin(); onClose() }
    const addKey = async () => {
        try {
            const keyPath = await api.pickKey()
            if (keyPath) run({...a, profile: await api.saveProfile({...a.profile, keyPath}, '', false)})
        } catch (e) {
            setStep({kind: 'key', error: message(e)})
        }
    }

    const cancelButton = <button type="button" onClick={cancel}>{t('cancel')}</button>
    switch (step.kind) {
        case 'busy':
            return <Sheet title={t('connecting', {n: name})}><div className="spinner"/><footer>{cancelButton}</footer></Sheet>
        case 'access':
            return (
                <Sheet title="Cloudflare Access">
                    <p>{t('accessWait')}</p>
                    <div className="spinner"/>
                    <footer>{cancelButton}<button onClick={() => api.openURL(step.url)}>{t('accessReopen')}</button></footer>
                </Sheet>
            )
        case 'password':
        case 'passphrase': {
            const field = step.kind
            return (
                <Sheet title={name}>
                    <form onSubmit={e => { e.preventDefault(); run(a) }}>
                        {step.error && <p className="error">{step.error}</p>}
                        <Field label={t(field)}>
                            <input type="password" autoFocus autoComplete="off" value={a[field]}
                                   onChange={e => setA({...a, [field]: e.target.value})}/>
                        </Field>
                        {field === 'password' && profile.id && (
                            <label className="check">
                                <input type="checkbox" checked={a.remember} onChange={e => setA({...a, remember: e.target.checked})}/>
                                {t('remember')}
                            </label>
                        )}
                        <footer>{cancelButton}<button className="primary" disabled={!a[field]}>{t('connect')}</button></footer>
                    </form>
                </Sheet>
            )
        }
        case 'key':
            return (
                <Sheet title={name}>
                    <p>{t('keyMissing')}</p>
                    <p className="hint">{t('keyNote')}</p>
                    {step.error && <p className="error">{step.error}</p>}
                    <footer>{cancelButton}<button className="primary" onClick={addKey}>{t('chooseKey')}</button></footer>
                </Sheet>
            )
        case 'hostKey': {
            const k = step.hostKey
            return (
                <Sheet title={t(k.changed ? 'changedHost' : 'unknownHost')}>
                    <p className={k.changed ? 'error' : ''}>{t(k.changed ? 'changedHostText' : 'unknownHostText', {h: k.host})}</p>
                    {k.oldFingerprints?.map(f => <p key={f}>{t('oldKey')}<code className="fp">{f}</code></p>)}
                    <p>{k.changed ? t('newKey') : k.keyType}<code className="fp">{k.fingerprint}</code></p>
                    <footer>
                        {cancelButton}
                        {k.changed
                            ? <button className="danger" onClick={() => run({...a, replace: k.fingerprint})}>{t('replaceKey')}</button>
                            : <button className="primary" onClick={() => run({...a, accept: k.fingerprint})}>{t('trust')}</button>}
                    </footer>
                </Sheet>
            )
        }
        case 'error':
            return (
                <Sheet title={name}>
                    <p className="error">{step.error}</p>
                    <footer>{cancelButton}<button className="primary" onClick={() => run({...a, accept: '', replace: ''})}>{t('connect')}</button></footer>
                </Sheet>
            )
    }
}

function Edit({profile, t, onDone, onClose}: { profile: Profile, t: T, onDone: () => void, onClose: () => void }) {
    const [p, setP] = useState(profile)
    const [password, setPassword] = useState('')
    const [remember, setRemember] = useState(!!profile.hasPassword)
    const [error, setError] = useState('')
    const proxy = proxyModeOf(p.proxyCommand)
    const set = (patch: Partial<Profile>) => setP({...p, ...patch})
    const plain = {autoCapitalize: 'none', autoCorrect: 'off', autoComplete: 'off', spellCheck: false}

    const save = async () => {
        if (!p.host.trim() || !p.user.trim()) { setError(t('hostRequired')); return }
        try {
            await api.saveProfile({...p, host: p.host.trim(), user: p.user.trim(), port: p.port || 22}, password, remember)
            onDone()
        } catch (e) { setError(message(e)) }
    }
    const remove = async () => {
        if (!confirm(t('confirmDelete', {n: title(profile)}))) return
        try { await api.deleteProfile(p.id); onDone() } catch (e) { setError(message(e)) }
    }
    const pickKey = () => api.pickKey().then(k => { if (k) set({keyPath: k}) }).catch(e => setError(message(e)))

    return (
        <div className="page">
            <header className="bar">
                <button onClick={onClose} aria-label={t('cancel')}>←</button>
                <h1>{t(p.id ? 'edit' : 'add')}</h1>
                <button className="primary" onClick={save}>{t('save')}</button>
            </header>
            <form className="scroll form" onSubmit={e => { e.preventDefault(); save() }}>
                {error && <p className="error">{error}</p>}
                <Field label={t('name')}><input value={p.name} onChange={e => set({name: e.target.value})}/></Field>
                <Field label={t('host')}><input {...plain} inputMode="url" value={p.host} onChange={e => set({host: e.target.value})}/></Field>
                <Field label={t('port')}><input inputMode="numeric" value={p.port || ''}
                    onChange={e => set({port: Math.min(65535, Number(e.target.value.replace(/\D/g, '')))})}/></Field>
                <Field label={t('user')}><input {...plain} value={p.user} onChange={e => set({user: e.target.value})}/></Field>
                <Field label={t('group')}><input value={p.group ?? ''} onChange={e => set({group: e.target.value})}/></Field>
                <Field label={t('auth')}>
                    <select value={p.auth || 'password'} onChange={e => set({auth: e.target.value})}>
                        <option value="password">{t('password')}</option>
                        <option value="key">{t('key')}</option>
                    </select>
                </Field>
                {p.auth === 'key' ? <>
                    <button type="button" onClick={pickKey}>{t('chooseKey')}{hasKey(p) && ` ✓ ${t('keyReady')}`}</button>
                    <p className="hint">{t('keyNote')}</p>
                </> : <>
                    <label className="check">
                        <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)}/>{t('remember')}
                    </label>
                    {remember && <Field label={t('password')}>
                        <input type="password" autoComplete="off" value={password} placeholder={p.hasPassword ? t('keepPassword') : ''}
                               onChange={e => setPassword(e.target.value)}/>
                    </Field>}
                </>}
                {proxy === 'custom' ? <p className="hint">{t('proxyUnsupported', {c: p.proxyCommand!})}</p> : (
                    <label className="check">
                        <input type="checkbox" checked={proxy === 'cloudflare'}
                               onChange={e => set({proxyCommand: e.target.checked ? CLOUDFLARE_PROXY_CMD : ''})}/>
                        {t('viaCloudflare')}
                    </label>
                )}
                {p.id && <button type="button" className="danger" onClick={remove}>{t('remove')}</button>}
            </form>
        </div>
    )
}

function Settings({ui, lang, t, onUI, onImport, onClose}: {
    ui: UIConfig, lang: Lang, t: T, onUI: (u: UIConfig) => void, onImport: () => void, onClose: () => void
}) {
    const [version, setVersion] = useState('')
    useEffect(() => { api.version().then(v => setVersion(v.commit ? `${v.version} (${v.commit})` : v.version)) }, [])
    const font = (d: number) => onUI({...ui, fontSize: Math.min(32, Math.max(8, (ui.fontSize || 14) + d))})
    return (
        <div className="page">
            <header className="bar"><button onClick={onClose} aria-label={t('close')}>←</button><h1>{t('settings')}</h1></header>
            <div className="scroll form">
                <button onClick={onImport}>{t('import')}</button>
                <p className="hint">{t('importHint')}</p>
                <div className="field"><span>{t('fontSize')}</span>
                    <div className="stepper">
                        <button aria-label="-" onClick={() => font(-1)}>−</button><b>{ui.fontSize}</b><button aria-label="+" onClick={() => font(1)}>+</button>
                    </div>
                </div>
                <Field label={t('language')}>
                    <select value={lang} onChange={e => onUI({...ui, language: e.target.value})}>
                        {Object.entries(LANG_LABELS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                    </select>
                </Field>
                <p className="hint">{t('version')} {version}</p>
            </div>
        </div>
    )
}

type Page = { kind: 'list' } | { kind: 'edit', profile: Profile } | { kind: 'settings' } | { kind: 'term', id: string }

export default function App() {
    const [ui, setUI] = useState<UIConfig | null>(null)
    const [profiles, setProfiles] = useState<Profile[]>([])
    const [sessions, setSessions] = useState<Session[]>([])
    const [page, setPage] = useState<Page>({kind: 'list'})
    const [connecting, setConnecting] = useState<Profile | null>(null)
    const [query, setQuery] = useState('')
    const [notice, setNotice] = useState('')
    const lang = detectLang(ui?.language)
    const t = useMemo(() => translator(lang), [lang])

    const reload = useCallback(() => api.profiles().then(setProfiles).catch(e => setNotice(message(e))), [])
    useEffect(() => {
        api.ui().then(setUI).catch(e => setNotice(message(e)))
        reload()
        // Sessions outlive this page: Android may recreate it at any time.
        api.sessions().then(l => {
            setSessions(l)
            if (l.length) setPage({kind: 'term', id: l[l.length - 1].id})
        }).catch(() => {})
    }, [reload])
    useEffect(() => { document.documentElement.lang = lang }, [lang])

    useEffect(() => on('app:back', () => {
        if (connecting) { api.cancelLogin(); setConnecting(null) }
        else if (page.kind !== 'list') setPage({kind: 'list'})
        else api.minimize()
    }), [page, connecting])

    const opened = useCallback((s: Session) => {
        setSessions(l => [...l, s])
        setConnecting(null)
        setPage({kind: 'term', id: s.id})
        reload() // the password or key may have been saved
    }, [reload])

    const closeTab = (s: Session) => {
        if (!s.exited && !confirm(t('confirmClose', {n: s.title}))) return
        api.closeSession(s.id).catch(() => {})
        const rest = sessions.filter(x => x.id !== s.id)
        setSessions(rest)
        if (page.kind === 'term' && page.id === s.id) {
            setPage(rest.length ? {kind: 'term', id: rest[rest.length - 1].id} : {kind: 'list'})
        }
    }
    const importBackup = () => api.pickBackup().then(s => {
        if (!s) return
        setNotice(t('imported', {n: s.sshCount, f: s.favoriteCount}) + (s.needKey ? ' ' + t('needKey', {n: s.needKey}) : ''))
        setPage({kind: 'list'})
        reload()
    }).catch(e => setNotice(message(e)))
    const changeUI = (u: UIConfig) => { setUI(u); api.setUI(u).catch(e => setNotice(message(e))) }
    const saved = () => { reload(); setPage({kind: 'list'}) }

    const groups = useMemo(() => {
        const q = query.trim().toLowerCase()
        const m = new Map<string, Profile[]>()
        for (const p of profiles) {
            if (q && ![p.name, p.host, p.user, p.group, ...(p.tags ?? [])].some(s => s?.toLowerCase().includes(q))) continue
            const g = p.group ?? ''
            m.set(g, [...(m.get(g) ?? []), p])
        }
        return [...m].sort(([a], [b]) => a.localeCompare(b))
    }, [profiles, query])

    if (!ui) return <div className="page">{notice ? <p className="error">{notice}</p> : <div className="spinner"/>}</div>
    const current = page.kind === 'term' ? page.id : ''

    return <>
        {page.kind === 'list' && (
            <div className="page">
                <header className="bar">
                    <h1>Ternterm</h1>
                    <button aria-label={t('settings')} onClick={() => setPage({kind: 'settings'})}>⚙</button>
                    <button className="primary" aria-label={t('add')} onClick={() => setPage({kind: 'edit', profile: NEW})}>＋</button>
                </header>
                {notice && <p className="notice" onClick={() => setNotice('')}>{notice}</p>}
                <div className="scroll">
                    {sessions.length > 0 && <ul className="list">
                        {sessions.map(s => (
                            <li key={s.id}>
                                <button className="main" onClick={() => setPage({kind: 'term', id: s.id})}>
                                    <b><i className={s.exited ? 'dot off' : 'dot'}/>{s.title}</b><small>{s.machine}</small>
                                </button>
                                <button aria-label={t('close')} onClick={() => closeTab(s)}>×</button>
                            </li>
                        ))}
                    </ul>}
                    {profiles.length > 0 && <input className="search" type="search" placeholder={t('search')} value={query}
                                                   onChange={e => setQuery(e.target.value)}/>}
                    {profiles.length === 0 && <div className="empty"><p>{t('empty')}</p>
                        <button className="primary" onClick={importBackup}>{t('import')}</button></div>}
                    {profiles.length > 0 && groups.length === 0 && <p className="hint">{t('noMatch')}</p>}
                    {groups.map(([g, list]) => (
                        <section key={g}>
                            {g && <h3>{g}</h3>}
                            <ul className="list">
                                {list.map(p => (
                                    <li key={p.id}>
                                        <button className="main" onClick={() => setConnecting(p)}>
                                            <b>{title(p)}</b>
                                            <small>{p.user}@{p.host}{p.port !== 22 && `:${p.port}`}{p.proxyCommand && ' ☁'}</small>
                                        </button>
                                        <button aria-label={`${t('edit')} ${title(p)}`} onClick={() => setPage({kind: 'edit', profile: p})}>✎</button>
                                    </li>
                                ))}
                            </ul>
                        </section>
                    ))}
                </div>
            </div>
        )}
        {page.kind === 'edit' && <Edit key={page.profile.id} profile={page.profile} t={t} onDone={saved} onClose={() => setPage({kind: 'list'})}/>}
        {page.kind === 'settings' && <Settings ui={ui} lang={lang} t={t} onUI={changeUI} onImport={importBackup} onClose={() => setPage({kind: 'list'})}/>}
        {/* Every terminal stays mounted, so switching tabs keeps its screen. */}
        <div className="page" style={{display: page.kind === 'term' ? 'flex' : 'none'}}>
            <header className="bar tabs">
                <button onClick={() => setPage({kind: 'list'})} aria-label={t('sessions')}>☰</button>
                <nav>
                    {sessions.map(s => (
                        <button key={s.id} className={s.id === current ? 'tab on' : 'tab'}
                                onClick={() => s.id === current ? closeTab(s) : setPage({kind: 'term', id: s.id})}>
                            <i className={s.exited ? 'dot off' : 'dot'}/>{s.title}{s.id === current && ' ×'}
                        </button>
                    ))}
                </nav>
            </header>
            {sessions.map(s => (
                <Term key={s.id} session={s} visible={s.id === current} fontSize={ui.fontSize || 14} t={t}
                      onExit={reason => setSessions(l => l.map(x => x.id === s.id ? {...x, exited: true, reason} : x))}/>
            ))}
        </div>
        {connecting && <Connect key={connecting.id} profile={connecting} t={t} onOpen={opened} onClose={() => setConnecting(null)}/>}
    </>
}
