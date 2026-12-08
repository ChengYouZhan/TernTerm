import {ReactNode, useEffect, useState} from 'react'
import {OpenADBShell, OpenSerial, SaveSSHProfile, SerialDefaults, SSHConnect} from '../wailsjs/go/main/App'
import {config, device, serialconsole, sshterm, terminal} from '../wailsjs/go/models'

export type Opened = { info: terminal.Info, localEcho?: boolean }

function Modal({title, onClose, children}: { title: string, onClose: () => void, children: ReactNode }) {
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

function Row({label, children}: { label: string, children: ReactNode }) {
    return <label className="row"><span>{label}</span>{children}</label>
}

// ---------------- Serial ----------------

const BAUDS = [300, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1500000]

export function SerialDialog({dev, onOpen, onClose}: {
    dev: device.Device, onOpen: (o: Opened) => void, onClose: () => void
}) {
    const [o, setO] = useState<serialconsole.Options | null>(null)
    const [echo, setEcho] = useState(false)
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)
    useEffect(() => { SerialDefaults(dev.id).then(setO) }, [dev.id])
    if (!o) return null
    const set = (patch: Partial<serialconsole.Options>) => setO({...o, ...patch} as serialconsole.Options)

    const connect = async () => {
        setBusy(true)
        try {
            onOpen({info: await OpenSerial(o), localEcho: echo})
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    return (
        <Modal title={`Serial — ${dev.name}`} onClose={onClose}>
            <div className="form">
                <Row label="Baud rate">
                    <input list="bauds" value={o.baud} onChange={e => set({baud: parseInt(e.target.value) || 0})}/>
                    <datalist id="bauds">{BAUDS.map(b => <option key={b} value={b}/>)}</datalist>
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
            onOpen({info: await OpenADBShell(dev.id, 80, 24)})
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
                    <button className="primary" disabled={!ready || busy} onClick={shell}>{busy ? 'Opening…' : 'Open shell'}</button>
                </div>
            </div>
        </Modal>
    )
}

// ---------------- SSH ----------------

export function SSHDialog({profile, onOpen, onSaved, onClose}: {
    profile?: config.SSHProfile, onOpen: (o: Opened) => void, onSaved: () => void, onClose: () => void
}) {
    const [host, setHost] = useState(profile?.host ?? '')
    const [port, setPort] = useState(profile?.port || 22)
    const [user, setUser] = useState(profile?.user ?? '')
    const [auth, setAuth] = useState(profile?.auth || 'password')
    const [password, setPassword] = useState('')
    const [keyPath, setKeyPath] = useState(profile?.keyPath ?? '')
    const [passphrase, setPassphrase] = useState('')
    const [save, setSave] = useState(!profile)
    // Remember the password in the OS keychain (on by default; keeps an existing one).
    const [remember, setRemember] = useState(profile ? !!profile.hasPassword : true)
    const hasSaved = !!profile?.hasPassword
    const [name, setName] = useState(profile?.name ?? '')
    const [hostKey, setHostKey] = useState<sshterm.HostKeyPrompt | null>(null)
    const [err, setErr] = useState('')
    const [busy, setBusy] = useState(false)

    const connect = async (acceptHostKey = '') => {
        setBusy(true)
        setErr('')
        try {
            const res = await SSHConnect({
                profileId: hasSaved && remember ? profile!.id : '',
                host: host.trim(), port, user: user.trim(), auth, password, keyPath: keyPath.trim(), passphrase,
                acceptHostKey, cols: 80, rows: 24,
            } as sshterm.Options)
            if (res.hostKey) {
                setHostKey(res.hostKey)
                return
            }
            if (save || profile) {
                await SaveSSHProfile({
                    id: profile?.id ?? '', name: name.trim() || `${user.trim()}@${host.trim()}`,
                    host: host.trim(), port, user: user.trim(), auth, keyPath: keyPath.trim(),
                } as config.SSHProfile, auth === 'password' ? password : '', auth === 'password' && remember)
                onSaved()
            }
            onOpen({info: res.session!})
        } catch (e) {
            setErr(String(e))
        } finally {
            setBusy(false)
        }
    }

    if (hostKey) {
        return (
            <Modal title={hostKey.changed ? 'Host key changed!' : 'Unknown host'} onClose={onClose}>
                <div className="form">
                    {hostKey.changed ? (
                        <div className="form-error">
                            The host key for <b>{hostKey.host}</b> is different from the one you trusted before.
                            Someone could be intercepting the connection. If the server was reinstalled, remove its
                            line from FreeXtern's known_hosts file and connect again.
                        </div>
                    ) : (
                        <div className="hint">The authenticity of <b>{hostKey.host}</b> can't be established. Check
                            the fingerprint with the server administrator before trusting it.</div>
                    )}
                    <table className="props">
                        <tbody>
                        <tr><td>Key type</td><td>{hostKey.keyType}</td></tr>
                        <tr><td>Fingerprint</td><td className="mono">{hostKey.fingerprint}</td></tr>
                        </tbody>
                    </table>
                    {err && <div className="form-error">{err}</div>}
                    <div className="buttons">
                        <button onClick={() => setHostKey(null)}>Back</button>
                        {!hostKey.changed &&
                            <button className="primary" disabled={busy}
                                    onClick={() => connect(hostKey.fingerprint)}>{busy ? 'Connecting…' : 'Trust and connect'}</button>}
                    </div>
                </div>
            </Modal>
        )
    }

    return (
        <Modal title={profile ? `SSH — ${profile.name}` : 'New SSH session'} onClose={onClose}>
            <form className="form" onSubmit={e => { e.preventDefault(); connect() }}>
                <Row label="Host"><input autoFocus={!profile} value={host} onChange={e => setHost(e.target.value)} placeholder="192.168.1.10"/></Row>
                <Row label="Port"><input type="number" value={port} onChange={e => setPort(+e.target.value)}/></Row>
                <Row label="User"><input value={user} onChange={e => setUser(e.target.value)} placeholder="root"/></Row>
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
                    <Row label="Key file"><input value={keyPath} onChange={e => setKeyPath(e.target.value)} placeholder="default: ~/.ssh/id_ed25519, id_rsa"/></Row>
                    <Row label="Passphrase"><input type="password" value={passphrase} onChange={e => setPassphrase(e.target.value)} placeholder="if the key has one"/></Row>
                </>)}
                {!profile && (
                    <div className="checks">
                        <label><input type="checkbox" checked={save} onChange={e => setSave(e.target.checked)}/> Save to sidebar</label>
                        {save && <input className="inline" value={name} onChange={e => setName(e.target.value)} placeholder="name (optional)"/>}
                    </div>
                )}
                {(save || profile) && auth === 'password' && (
                    <div className="checks">
                        <label title="Stored in the OS keychain (Windows Credential Manager / Linux Secret Service), never in FreeXtern's config file">
                            <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)}/>
                            Remember password
                        </label>
                        {hasSaved && !remember && <span className="hint">The saved password will be forgotten.</span>}
                        {hasSaved && remember && password && <span className="hint">The saved password will be replaced.</span>}
                    </div>
                )}
                {err && <div className="form-error">{err}</div>}
                <div className="buttons">
                    <button type="button" onClick={onClose}>Cancel</button>
                    <button className="primary" type="submit" disabled={busy || !host || !user}>{busy ? 'Connecting…' : 'Connect'}</button>
                </div>
            </form>
        </Modal>
    )
}
