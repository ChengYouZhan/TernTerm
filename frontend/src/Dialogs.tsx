import {ReactNode, useCallback, useEffect, useRef, useState} from 'react'
import {
    CheckSerialPort, ClearSSHDraft, OpenADBShell, OpenSerial, PickSSHKeyFile, SaveSerialPreset, SaveSSHDraft, SaveSSHProfile,
    SecretsStatus, SerialDefaults, SerialPreset, SSHConfigImport, SSHConfigPreview, SSHConnect, SSHDraft, SSHForwardAdd,
    SSHKeyFiles, UnlockSecrets,
} from '../wailsjs/go/main/App'
import {ComboBox} from './ComboBox'
import {config, device, serialconsole, sshterm, terminal} from '../wailsjs/go/models'
import {adbFsId} from './fileApi'
import {saveThenConnect} from './sshsave'
import {CLOUDFLARE_PROXY_CMD, isEmptyForm, proxyModeOf} from './sshdraft'
import {useI18n} from './i18n'

// fsId: the file panel that goes with the session (SSH: the tab itself, ADB: the device).
// deviceId: the physical device ID (serial port name) so the home list can highlight active ports.
export type Opened = { info: terminal.Info, localEcho?: boolean, fsId?: string, deviceId?: string }

export function Modal({title, onClose, children}: { title: string, onClose: () => void, children: ReactNode }) {
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [onClose])
    return (
        <div className="backdrop" onMouseDown={onClose}>
            <div className="modal" onMouseDown={e => e.stopPropagation()}>
                <div className="modal-head">
                    <span>{title}</span>
                    <button className="close" onClick={onClose}>×</button>
                </div>
                {children}
            </div>
        </div>
    )
}

export function Row({label, children}: { label: string, children: ReactNode }) {
    return <label className="row"><span>{label}</span>{children}</label>
}

// ---------------- Serial ----------------

const BAUD_OPTIONS = [300, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1500000].map(String)

function isPortBusyError(msg: string): boolean {
    const s = msg.toLowerCase()
    return s.includes('busy') || s.includes('access is denied') || s.includes('in use') || s.includes('permission denied')
}

export function SerialDialog({dev, onOpen, onBusy, onClose}: {
    dev: device.Device, onOpen: (o: Opened) => void, onBusy?: (portId: string, busy: boolean) => void, onClose: () => void
}) {
    const {t} = useI18n()
    const [o, setO] = useState<serialconsole.Options | null>(null)
    const [echo, setEcho] = useState(false)
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)
    const [portStatus, setPortStatus] = useState<serialconsole.PortStatus | null>(null)
    const [checking, setChecking] = useState(false)

    const presetKey = dev.props?.serial ? `serial:${dev.props.serial}` : dev.id

    const runCheck = useCallback(() => {
        setChecking(true)
        CheckSerialPort(dev.id).then(st => {
            setPortStatus(st)
            onBusy?.(dev.id, st.status === 'busy')
        }).catch(() => {}).finally(() => setChecking(false))
    }, [dev.id, onBusy])

    useEffect(() => {
        let alive = true
        Promise.all([SerialDefaults(dev.id), SerialPreset(presetKey).catch(() => null)]).then(([def, saved]) => {
            if (!alive) return
            if (saved) {
                setO({
                    ...def,
                    baud: saved.baud || def.baud,
                    dataBits: saved.dataBits || def.dataBits,
                    parity: saved.parity || def.parity,
                    stopBits: saved.stopBits || def.stopBits,
                    enter: saved.enter || def.enter,
                    dtr: saved.dtr,
                    rts: saved.rts,
                    reconnect: saved.reconnect,
                } as serialconsole.Options)
                setEcho(!!saved.localEcho)
            } else {
                setO(def)
                setEcho(false)
            }
        })
        runCheck()
        return () => { alive = false }
    }, [dev.id, presetKey, runCheck])

    if (!o) return null
    const set = (patch: Partial<serialconsole.Options>) => setO({...o, ...patch} as serialconsole.Options)

    const connect = async () => {
        setBusy(true)
        setErr('')
        // Persist user's serial preferences right away so they are remembered next time.
        SaveSerialPreset(presetKey, {
            baud: o.baud,
            dataBits: o.dataBits,
            parity: o.parity,
            stopBits: o.stopBits,
            enter: o.enter,
            dtr: o.dtr,
            rts: o.rts,
            localEcho: echo,
            reconnect: o.reconnect,
        } as config.SerialPreset).catch(() => {})
        try {
            onOpen({info: await OpenSerial(o), localEcho: echo, deviceId: dev.id})
        } catch (e) {
            const msg = String(e)
            if (isPortBusyError(msg)) {
                onBusy?.(dev.id, true)
                setPortStatus({status: 'busy', detail: msg} as serialconsole.PortStatus)
            }
            setErr(msg)
        } finally {
            setBusy(false)
        }
    }

    const statusKind = portStatus?.status ?? 'available'
    const statusLabel =
        statusKind === 'busy' ? (portStatus?.detail || t('serial.statusBusy')) :
        statusKind === 'open_here' ? t('serial.statusOpenHere') :
        statusKind === 'missing' ? t('serial.statusMissing') :
        t('serial.statusAvailable')

    return (
        <Modal title={`Serial — ${dev.name}`} onClose={onClose}>
            <div className="form">
                <div className={'serial-probe ' + statusKind}>
                    <span className={'dot ' + (statusKind === 'available' ? 'ok' : 'warn')}/>
                    <span className="grow">{checking ? t('serial.checking') : statusLabel}</span>
                    <button type="button" className="serial-recheck" disabled={checking} onClick={runCheck}
                            title={t('serial.recheck')}>↻</button>
                </div>
                <Row label="Baud rate">
                    <ComboBox value={o.baud ? String(o.baud) : ''} onChange={v => set({baud: parseInt(v, 10) || 0})}
                              options={BAUD_OPTIONS} buttonLabel="Show baud rates"
                              inputProps={{inputMode: 'numeric', placeholder: '115200'}}/>
                </Row>
                <Row label="Data bits">
                    <select value={o.dataBits} onChange={e => set({dataBits: +e.target.value})}>
                        {[8, 7, 6, 5].map(v => <option key={v}>{v}</option>)}
                    </select>
                </Row>
                <Row label="Parity">
                    <select value={o.parity} onChange={e => set({parity: e.target.value})}>
                        {['none', 'odd', 'even', 'mark', 'space'].map(v => <option key={v}>{v}</option>)}
                    </select>
                </Row>
                <Row label="Stop bits">
                    <select value={o.stopBits} onChange={e => set({stopBits: e.target.value})}>
                        {['1', '1.5', '2'].map(v => <option key={v}>{v}</option>)}
                    </select>
                </Row>
                <Row label="Enter sends">
                    <select value={o.enter} onChange={e => set({enter: e.target.value})}>
                        <option value="cr">CR (\r)</option>
                        <option value="lf">LF (\n)</option>
                        <option value="crlf">CR+LF</option>
                    </select>
                </Row>
                <div className="checks">
                    <label><input type="checkbox" checked={o.dtr} onChange={e => set({dtr: e.target.checked})}/> DTR</label>
                    <label><input type="checkbox" checked={o.rts} onChange={e => set({rts: e.target.checked})}/> RTS</label>
                    <label><input type="checkbox" checked={echo} onChange={e => setEcho(e.target.checked)}/> Local echo</label>
                    <label title="Keep the tab open when the device is unplugged and reopen it when it comes back">
                        <input type="checkbox" checked={o.reconnect} onChange={e => set({reconnect: e.target.checked})}/> Auto-reconnect
                    </label>
                </div>
                {dev.props && <div className="hint">{Object.entries(dev.props).map(([k, v]) => `${k.toUpperCase()} ${v}`).join(' · ')}</div>}
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button onClick={onClose}>Cancel</button>
                    <button className="primary" disabled={busy} onClick={connect}>{busy ? 'Opening…' : 'Connect'}</button>
                </div>
            </div>
        </Modal>
    )
}

// ---------------- ADB ----------------

const ADB_HINTS: Record<string, string> = {
    unauthorized: 'Allow USB debugging in the prompt on the device, then try again.',
    offline: 'The device is offline. Reconnect the cable or restart adb.',
    authorizing: 'Waiting for the device to authorize this computer…',
}

export function ADBDialog({dev, onOpen, onClose}: {
    dev: device.Device, onOpen: (o: Opened) => void, onClose: () => void
}) {
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)
    const ready = dev.state === 'device'

    const shell = async () => {
        setBusy(true)
        try {
            onOpen({info: await OpenADBShell(dev.id, 80, 24), fsId: adbFsId(dev.id)})
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    return (
        <Modal title={`ADB — ${dev.name}`} onClose={onClose}>
            <div className="form">
                <table className="props">
                    <tbody>
                    <tr><td>Serial</td><td>{dev.id}</td></tr>
                    <tr><td>State</td><td>{dev.state}</td></tr>
                    {Object.entries(dev.props ?? {}).map(([k, v]) => <tr key={k}><td>{k}</td><td>{v}</td></tr>)}
                    </tbody>
                </table>
                {!ready && <div className="hint">{ADB_HINTS[dev.state ?? ''] ?? 'Device not ready.'}</div>}
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button onClick={onClose}>Cancel</button>
                    <button className="primary" disabled={!ready || busy} onClick={shell}>{busy ? 'Opening…' : 'Open shell + files'}</button>
                </div>
            </div>
        </Modal>
    )
}

// ---------------- SSH ----------------

// Host names, user names, paths and commands are not prose: stop macOS
// (WebKit) from capitalising the first letter or autocorrecting them.
const NO_AUTOTEXT = {autoCapitalize: 'off', autoCorrect: 'off', spellCheck: false} as const

// What a blank Key file field uses: the default-named keys actually present
// in ~/.ssh (the backend tries id_ed25519, id_ecdsa, id_rsa in that order).
function keyPlaceholder(found: string[]): string {
    const names = found.map(p => p.split(/[\\/]/).pop() ?? p)
        .filter(n => ['id_ed25519', 'id_ecdsa', 'id_rsa'].includes(n))
    return names.length
        ? `blank = use ${names.join(', ')} from ~/.ssh`
        : 'blank = try ~/.ssh/id_ed25519, id_ecdsa, id_rsa'
}

export function SSHDialog({profile, onOpen, onSaved, onNotify, onClose}: {
    profile?: config.SSHProfile, onOpen: (o: Opened) => void, onSaved: () => void, onNotify?: (msg: string) => void, onClose: () => void
}) {
    const {t} = useI18n()
    const initProxy = profile?.proxyCommand ?? ''
    const initMode = proxyModeOf(initProxy)

    const [host, setHost] = useState(profile?.host ?? '')
    const [port, setPort] = useState(profile?.port || 22)
    const [user, setUser] = useState(profile?.user ?? '')
    const [auth, setAuth] = useState(profile?.auth || 'password')
    const [password, setPassword] = useState('')
    const [keyPath, setKeyPath] = useState(profile?.keyPath ?? '')
    const [passphrase, setPassphrase] = useState('')
    // Private keys found in ~/.ssh, offered in the Key file menu.
    const [keyFiles, setKeyFiles] = useState<string[]>([])
    const [proxyMode, setProxyMode] = useState<'none' | 'cloudflare' | 'custom'>(initMode)
    const [proxyCmd, setProxyCmd] = useState(initMode === 'custom' ? initProxy : '')
    const [forwards, setForwards] = useState<config.ForwardRule[]>(() => (profile?.forwards ?? []).map(f => ({...f} as config.ForwardRule)))
    const [showForwards, setShowForwards] = useState(() => (profile?.forwards?.length ?? 0) > 0)
    const [newFwdKind, setNewFwdKind] = useState<'local' | 'remote' | 'dynamic'>('local')
    const [newFwdBind, setNewFwdBind] = useState('')
    const [newFwdTargetHost, setNewFwdTargetHost] = useState('127.0.0.1')
    const [newFwdTargetPort, setNewFwdTargetPort] = useState('')
    const [save, setSave] = useState(!profile)
    // Remember the password in the OS keychain (on by default; keeps an existing one).
    const [remember, setRemember] = useState(profile ? !!profile.hasPassword : true)
    const hasSaved = !!profile?.hasPassword
    // ID of the profile this dialog saves to; set by the first save of a new one.
    const savedId = useRef(profile?.id ?? '')
    const [name, setName] = useState(profile?.name ?? '')
    const [group, setGroup] = useState(profile?.group ?? '')
    const [tagsText, setTagsText] = useState((profile?.tags ?? []).join(', '))
    const [hostKey, setHostKey] = useState<sshterm.HostKeyPrompt | null>(null)
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)
    // Master-password prompt, shown when passwords live in the vault and it is locked.
    const [unlock, setUnlock] = useState<{ initialized: boolean } | null>(null)
    const [master, setMaster] = useState('')
    const [master2, setMaster2] = useState('')
    // True once the dialog showed a kept draft (the "Discard" banner).
    const [restored, setRestored] = useState(false)
    // Form as last written to the profile this dialog created (see close()).
    const lastSaved = useRef('')
    // What to run again after the master-password prompt: connect or save.
    const afterUnlock = useRef<() => void>(() => {})

    // A password is about to be stored, or a stored one read: the vault
    // (no-keychain systems) must be unlocked first. saving: the Save button.
    const needsSecretsFor = (saving: boolean) => auth === 'password' &&
        ((hasSaved && remember && !password) || ((saving || save || !!profile) && remember && !!password))

    const effectiveProxy = proxyMode === 'cloudflare' ? CLOUDFLARE_PROXY_CMD : proxyMode === 'custom' ? proxyCmd.trim() : ''
    const parsedTags = tagsText.split(',').map(s => s.trim()).filter(Boolean)
    // The form as a profile, without ID or password; also the draft's shape.
    const formProfile = () => ({
        name: name.trim(), host: host.trim(), port, user: user.trim(), auth, keyPath: keyPath.trim(),
        proxyCommand: effectiveProxy, group: group.trim(), tags: parsedTags, forwards,
    } as config.SSHProfile)

    // List ~/.ssh keys once key auth is chosen (file names only, no contents).
    useEffect(() => {
        if (auth !== 'key') return
        let live = true
        SSHKeyFiles().then(k => { if (live) setKeyFiles(k ?? []) }).catch(() => {})
        return () => { live = false }
    }, [auth])

    const browseKey = async () => {
        try {
            const p = await PickSSHKeyFile()
            if (p) setKeyPath(p)
        } catch (e) {
            setErr(String(e))
        }
    }

    // New session: bring back the form the user closed last time.
    useEffect(() => {
        if (profile) return
        let live = true
        SSHDraft().then(d => {
            if (!live || !d) return
            setName(d.name ?? '')
            setGroup(d.group ?? '')
            setTagsText((d.tags ?? []).join(', '))
            setHost(d.host ?? '')
            setPort(d.port || 22)
            setUser(d.user ?? '')
            setAuth(d.auth || 'password')
            setKeyPath(d.keyPath ?? '')
            const mode = proxyModeOf(d.proxyCommand)
            setProxyMode(mode)
            setProxyCmd(mode === 'custom' ? d.proxyCommand ?? '' : '')
            setForwards((d.forwards ?? []).map(f => ({...f} as config.ForwardRule)))
            setShowForwards((d.forwards?.length ?? 0) > 0)
            setRestored(true)
        }).catch(() => { /* no draft is fine */ })
        return () => { live = false }
    }, []) // once, on open

    const discardDraft = () => {
        setName(''); setGroup(''); setTagsText(''); setHost(''); setPort(22); setUser(''); setAuth('password'); setKeyPath('')
        setProxyMode('none'); setProxyCmd(''); setForwards([]); setShowForwards(false)
        setRestored(false)
        ClearSSHDraft().catch(() => {})
    }

    // Closing (×, Cancel, Esc, a click outside) never loses a new session's
    // settings: unsaved ones become the draft, and later edits to a profile
    // this dialog already created are written to it (password untouched).
    // Editing an existing profile keeps the usual meaning: Cancel discards.
    const close = () => {
        if (!profile) {
            const p = formProfile()
            if (savedId.current) {
                if (JSON.stringify(p) !== lastSaved.current) {
                    SaveSSHProfile({...p, id: savedId.current, name: p.name || p.host} as config.SSHProfile, '', auth === 'password' && remember)
                        .then(onSaved).catch(e => onNotify?.(`Changes not saved: ${String(e)}`))
                }
            } else if (isEmptyForm(p)) {
                ClearSSHDraft().catch(() => {})
            } else {
                SaveSSHDraft(p).catch(e => onNotify?.(`Unfinished settings not kept: ${String(e)}`))
            }
        }
        onClose()
    }

    // Writes the form to the sidebar profile (created on the first call).
    const persist = async () => {
        const p = formProfile()
        const saved = await SaveSSHProfile({...p, id: savedId.current, name: p.name || p.host} as config.SSHProfile,
            auth === 'password' ? password : '', auth === 'password' && remember)
        savedId.current = saved.id
        lastSaved.current = JSON.stringify(p)
        ClearSSHDraft().catch(() => {})
        onSaved()
    }

    // Returns false when the master-password prompt was shown instead.
    const secretsReady = async (saving: boolean, retry: () => void) => {
        if (!needsSecretsFor(saving)) return true
        const st = await SecretsStatus()
        if (!st.locked) return true
        afterUnlock.current = retry
        setUnlock({initialized: st.initialized})
        return false
    }

    // The Save button: keep the settings in the sidebar without connecting.
    const saveOnly = async () => {
        setBusy(true)
        setErr('')
        try {
            if (!await secretsReady(true, saveOnly)) return
            await persist()
            onNotify?.(`Saved "${name.trim() || host.trim()}" to the sidebar.`)
            onClose()
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    const connect = async (acceptHostKey = '', replaceHostKey = '') => {
        setBusy(true)
        setErr('')
        try {
            if (!await secretsReady(false, () => connect(acceptHostKey, replaceHostKey))) return
            const displayName = name.trim() || host.trim()
            // Saved before connecting (see sshsave.ts), so a failed attempt
            // keeps the settings; savedId makes retries update that profile.
            const {result: res, saveError} = await saveThenConnect((save || profile) ? persist : null, () => SSHConnect({
                profileId: hasSaved && remember ? profile!.id : '',
                name: displayName,
                host: host.trim(), port, user: user.trim(), auth, password, keyPath: keyPath.trim(), passphrase,
                proxyCommand: effectiveProxy,
                acceptHostKey, replaceHostKey, cols: 80, rows: 24,
            } as sshterm.Options))
            if (saveError) onNotify?.(`Session not saved: ${saveError}`)
            if (res.hostKey) {
                setHostKey(res.hostKey)
                return
            }
            const sess = res.session!
            ClearSSHDraft().catch(() => {}) // connected: nothing left unfinished
            onOpen({info: sess})
            // Start any profile forwards marked autoStart (failures are non-fatal).
            for (const rule of forwards) {
                if (!rule.autoStart) continue
                SSHForwardAdd(sess.id, rule).catch(ex => {
                    onNotify?.(`Port forward :${rule.bindPort} failed: ${String(ex)}`)
                })
            }
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    const doUnlock = async () => {
        if (!unlock) return
        if (!unlock.initialized && master !== master2) {
            setErr('The two master passwords do not match.')
            return
        }
        setBusy(true)
        try {
            await UnlockSecrets(master)
            setUnlock(null)
            setMaster('')
            setMaster2('')
            setErr('')
            setBusy(false)
            afterUnlock.current()
        } catch (e) {
            setErr(String(e))
            setBusy(false)
        }
    }

    if (unlock) {
        return (
            <Modal title={unlock.initialized ? 'Unlock saved passwords' : 'Create a master password'} onClose={close}>
                <form className="form" onSubmit={e => { e.preventDefault(); doUnlock() }}>
                    <div className="hint">
                        {unlock.initialized
                            ? 'This computer has no OS keychain, so saved passwords are in an encrypted file. Enter your master password to unlock it for this run of Ternterm.'
                            : 'This computer has no OS keychain. Saved passwords will be stored in a file encrypted with a master password. The master password itself is never stored — if you forget it, the saved passwords cannot be recovered (you just type them again).'}
                    </div>
                    <Row label="Master password"><input type="password" autoFocus value={master} onChange={e => setMaster(e.target.value)}/></Row>
                    {!unlock.initialized &&
                        <Row label="Repeat"><input type="password" value={master2} onChange={e => setMaster2(e.target.value)}/></Row>}
                    {err && <div className="form-error">{err}</div>}
                    <div className="buttons">
                        <button type="button" onClick={() => { setUnlock(null); setErr('') }}>Back</button>
                        <button className="primary" type="submit" disabled={busy || !master}>{unlock.initialized ? 'Unlock' : 'Create'}</button>
                    </div>
                </form>
            </Modal>
        )
    }

    if (hostKey) {
        return (
            <Modal title={hostKey.changed ? 'Host key changed!' : 'Unknown host'} onClose={close}>
                <div className="form">
                    {hostKey.changed ? (
                        <div className="form-error">
                            The host key for <b>{hostKey.host}</b> is different from the one you trusted before.
                            <br/><br/>
                            This is expected if the device was re-flashed or the server reinstalled.
                            If you did not expect it, do NOT continue: someone could be intercepting the connection.
                        </div>
                    ) : (
                        <div className="hint">The authenticity of <b>{hostKey.host}</b> can't be established. Check
                            the fingerprint with the server administrator before trusting it.</div>
                    )}
                    <table className="props">
                        <tbody>
                        <tr><td>Key type</td><td>{hostKey.keyType}</td></tr>
                        <tr><td>{hostKey.changed ? 'New key' : 'Fingerprint'}</td><td className="mono">{hostKey.fingerprint}</td></tr>
                        {(hostKey.oldFingerprints ?? []).map(f =>
                            <tr key={f}><td>Old key</td><td className="mono old">{f}</td></tr>)}
                        </tbody>
                    </table>
                    {err && <div className="form-error">{err}</div>}
                    <div className="buttons">
                        <button onClick={() => setHostKey(null)}>Back</button>
                        {hostKey.changed
                            ? <button className="danger" disabled={busy}
                                      onClick={() => connect('', hostKey.fingerprint)}>{busy ? 'Connecting…' : 'Replace key and connect'}</button>
                            : <button className="primary" disabled={busy}
                                      onClick={() => connect(hostKey.fingerprint)}>{busy ? 'Connecting…' : 'Trust and connect'}</button>}
                    </div>
                </div>
            </Modal>
        )
    }

    return (
        <Modal title={profile ? `SSH — ${profile.name}` : 'New SSH session'} onClose={close}>
            <form className="form" onSubmit={e => { e.preventDefault(); connect() }}>
                {restored && (
                    <div className="hint draft-note">
                        Restored the settings you didn't finish last time (passwords are never kept).
                        <button type="button" className="link" onClick={discardDraft}>Discard</button>
                    </div>
                )}
                <Row label="Name"><input {...NO_AUTOTEXT} value={name} onChange={e => setName(e.target.value)} placeholder={host.trim() || 'optional (defaults to host)'}/></Row>
                <Row label={t('ssh.group')}><input {...NO_AUTOTEXT} value={group} onChange={e => setGroup(e.target.value)} placeholder={t('ssh.groupPh')}/></Row>
                <Row label={t('ssh.tags')}><input {...NO_AUTOTEXT} value={tagsText} onChange={e => setTagsText(e.target.value)} placeholder={t('ssh.tagsPh')}/></Row>
                <Row label="Host"><input {...NO_AUTOTEXT} autoFocus={!profile} value={host} onChange={e => setHost(e.target.value)} placeholder="192.168.1.10"/></Row>
                <Row label="Port"><input type="number" value={port} onChange={e => setPort(+e.target.value)}/></Row>
                <Row label="User"><input {...NO_AUTOTEXT} value={user} onChange={e => setUser(e.target.value)} placeholder="root"/></Row>
                <Row label="Auth">
                    <select value={auth} onChange={e => setAuth(e.target.value)}>
                        <option value="password">Password</option>
                        <option value="key">Private key</option>
                    </select>
                </Row>
                {auth === 'password' ? (
                    <Row label="Password">
                        <input type="password" autoFocus={!!profile && !hasSaved} value={password}
                               onChange={e => setPassword(e.target.value)}
                               placeholder={hasSaved && remember ? 'Saved — leave blank to use it' : ''}/>
                    </Row>
                ) : (<>
                    <Row label="Key file">
                        <div className="input-with-btn">
                            <ComboBox value={keyPath} onChange={setKeyPath} options={keyFiles}
                                      buttonLabel={keyFiles.length ? 'Keys found in ~/.ssh' : 'No keys found in ~/.ssh'}
                                      inputProps={{...NO_AUTOTEXT, placeholder: keyPlaceholder(keyFiles)}}/>
                            <button type="button" onClick={browseKey}>Browse…</button>
                        </div>
                    </Row>
                    <Row label="Passphrase"><input type="password" value={passphrase} onChange={e => setPassphrase(e.target.value)} placeholder="if the key has one"/></Row>
                </>)}
                <Row label={t('ssh.proxy')}>
                    <select value={proxyMode} onChange={e => setProxyMode(e.target.value as 'none' | 'cloudflare' | 'custom')}>
                        <option value="none">{t('ssh.proxyNone')}</option>
                        <option value="cloudflare">{t('ssh.proxyCloudflare')}</option>
                        <option value="custom">{t('ssh.proxyCustom')}</option>
                    </select>
                </Row>
                {proxyMode === 'cloudflare' && <div className="hint">{t('ssh.proxyCFHint')}</div>}
                {proxyMode === 'custom' && (<>
                    <Row label={t('ssh.proxyCmd')}>
                        <input {...NO_AUTOTEXT} value={proxyCmd} onChange={e => setProxyCmd(e.target.value)}
                               placeholder="cloudflared access ssh --hostname %h"/>
                    </Row>
                    <div className="hint">{t('ssh.proxyCustomHint')}</div>
                </>)}
                <div className="fwd-section">
                    <button type="button" className="fwd-toggle" onClick={() => setShowForwards(v => !v)}>
                        <span>{showForwards ? '▾' : '▸'} {t('fwd.title')} {forwards.length > 0 ? `(${forwards.length})` : ''}</span>
                    </button>
                    {showForwards && (
                        <div className="fwd-editor">
                            {forwards.map((f, idx) => (
                                <div className="fwd-rule-row" key={f.id || idx}>
                                    <span className={'tunnel-badge ' + f.kind}>
                                        {f.kind === 'local' ? 'L' : f.kind === 'remote' ? 'R' : 'D'}
                                    </span>
                                    <span className="mono grow">
                                        {f.bindHost || '127.0.0.1'}:{f.bindPort}
                                        {f.kind === 'dynamic' ? ' → SOCKS5' : ` → ${f.targetHost || '127.0.0.1'}:${f.targetPort}`}
                                    </span>
                                    <label className="fwd-auto" title={t('fwd.autoStartTip')}>
                                        <input type="checkbox" checked={!!f.autoStart}
                                               onChange={e => setForwards(prev => prev.map((x, i) => i === idx ? {...x, autoStart: e.target.checked} as config.ForwardRule : x))}/>
                                        {t('fwd.auto')}
                                    </label>
                                    <button type="button" className="close"
                                            onClick={() => setForwards(prev => prev.filter((_, i) => i !== idx))}>×</button>
                                </div>
                            ))}
                            <div className="fwd-add-row">
                                <select value={newFwdKind} onChange={e => setNewFwdKind(e.target.value as 'local' | 'remote' | 'dynamic')}>
                                    <option value="local">-L</option>
                                    <option value="remote">-R</option>
                                    <option value="dynamic">-D</option>
                                </select>
                                <input type="number" placeholder={t('fwd.bindPort')} value={newFwdBind}
                                       onChange={e => setNewFwdBind(e.target.value)} min={1} max={65535}/>
                                {newFwdKind !== 'dynamic' && (<>
                                    <input {...NO_AUTOTEXT} placeholder="127.0.0.1" value={newFwdTargetHost}
                                           onChange={e => setNewFwdTargetHost(e.target.value)}/>
                                    <input type="number" placeholder={t('fwd.targetPort')} value={newFwdTargetPort}
                                           onChange={e => setNewFwdTargetPort(e.target.value)} min={1} max={65535}/>
                                </>)}
                                <button type="button" onClick={() => {
                                    const bp = parseInt(newFwdBind, 10)
                                    const tp = parseInt(newFwdTargetPort, 10)
                                    if (!bp || bp < 1 || bp > 65535) return
                                    if (newFwdKind !== 'dynamic' && (!tp || tp < 1 || tp > 65535)) return
                                    setForwards(prev => [...prev, {
                                        id: `r-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
                                        name: '',
                                        kind: newFwdKind,
                                        bindHost: '127.0.0.1',
                                        bindPort: bp,
                                        targetHost: newFwdKind === 'dynamic' ? '' : (newFwdTargetHost.trim() || '127.0.0.1'),
                                        targetPort: newFwdKind === 'dynamic' ? 0 : tp,
                                        autoStart: true,
                                    } as config.ForwardRule])
                                    setNewFwdBind('')
                                    setNewFwdTargetPort('')
                                }}>+</button>
                            </div>
                        </div>
                    )}
                </div>
                {!profile && (
                    <div className="checks">
                        <label><input type="checkbox" checked={save} onChange={e => setSave(e.target.checked)}/> Save to sidebar</label>
                    </div>
                )}
                {(save || profile) && auth === 'password' && (
                    <div className="checks">
                        <label title="Stored in the OS keychain (Windows Credential Manager / Linux Secret Service), or in a master-password encrypted file where no keychain exists — never in Ternterm's config file">
                            <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)}/>
                            Remember password
                        </label>
                        {hasSaved && !remember && <span className="hint">The saved password will be forgotten.</span>}
                        {hasSaved && remember && password && <span className="hint">The saved password will be replaced.</span>}
                    </div>
                )}
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button type="button" onClick={close}>Cancel</button>
                    <button type="button" disabled={busy || !host.trim()} onClick={saveOnly}
                            title="Save to the sidebar without connecting">Save</button>
                    <button className="primary" type="submit" disabled={busy || !host || !user}>{busy ? 'Connecting…' : 'Connect'}</button>
                </div>
            </form>
        </Modal>
    )
}

// ---------------- Import ~/.ssh/config ----------------

export function SSHImportDialog({existingNames, onImported, onClose}: {
    existingNames: Set<string>
    onImported: (count: number) => void
    onClose: () => void
}) {
    const {t} = useI18n()
    const [items, setItems] = useState<config.SSHProfile[]>([])
    const [checked, setChecked] = useState<Set<string>>(new Set())
    const [group, setGroup] = useState('')
    const [overwrite, setOverwrite] = useState(false)
    const [loading, setLoading] = useState(true)
    const [busy, setBusy] = useState(false)
    const [err, setErr] = useState('')

    useEffect(() => {
        SSHConfigPreview().then(list => {
            const arr = list ?? []
            setItems(arr)
            setChecked(new Set(arr.filter(p => !existingNames.has(p.name.toLowerCase())).map(p => p.name)))
        }).catch(e => setErr(String(e))).finally(() => setLoading(false))
    }, [existingNames])

    const toggle = (name: string) => {
        setChecked(prev => {
            const next = new Set(prev)
            if (next.has(name)) next.delete(name)
            else next.add(name)
            return next
        })
    }

    const doImport = async () => {
        const picked = items.filter(p => checked.has(p.name))
        if (!picked.length) return
        setBusy(true)
        setErr('')
        try {
            const n = await SSHConfigImport(picked, group.trim(), overwrite)
            onImported(n)
            onClose()
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    return (
        <Modal title={t('ssh.importTitle')} onClose={onClose}>
            <div className="form">
                {loading && <div className="hint">{t('sysmon.loading')}</div>}
                {err && <div className="form-error">{err}</div>}
                {!loading && !err && items.length === 0 && <div className="hint">{t('ssh.importEmpty')}</div>}
                {items.length > 0 && (
                    <>
                        <div className="ssh-import-list">
                            {items.map(p => {
                                const exists = existingNames.has(p.name.toLowerCase())
                                return (
                                    <label key={p.name} className="ssh-import-row">
                                        <input type="checkbox" checked={checked.has(p.name)} onChange={() => toggle(p.name)}/>
                                        <span className="grow">
                                            <b>{p.name}</b>
                                            <span className="muted small mono"> — {p.user ? `${p.user}@` : ''}{p.host}:{p.port || 22}</span>
                                        </span>
                                        {exists && <span className="status-pill warn">{t('ssh.importExists')}</span>}
                                    </label>
                                )
                            })}
                        </div>
                        <Row label={t('ssh.group')}>
                            <input {...NO_AUTOTEXT} value={group} onChange={e => setGroup(e.target.value)} placeholder={t('ssh.importGroupPh')}/>
                        </Row>
                        <label className="ssh-import-chk">
                            <input type="checkbox" checked={overwrite} onChange={e => setOverwrite(e.target.checked)}/>
                            {t('ssh.importOverwrite')}
                        </label>
                    </>
                )}
                <div className="buttons">
                    <button type="button" onClick={onClose}>{t('common.cancel')}</button>
                    <button type="button" className="primary" disabled={busy || checked.size === 0} onClick={doImport}>
                        {t('ssh.importBtn', {count: checked.size})}
                    </button>
                </div>
            </div>
        </Modal>
    )
}
