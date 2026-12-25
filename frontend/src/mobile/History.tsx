import {useCallback, useEffect, useState} from 'react'
import {api, HistoryEntry, on} from './api'
import type {T} from './strings'

// The commands run on one machine, favorites first. A tap types a command
// into the terminal; Enter is up to the user.
export default function History({machine, t, onType, onClose}: {
    machine: string, t: T, onType: (cmd: string) => void, onClose: () => void
}) {
    const [list, setList] = useState<HistoryEntry[] | null>(null)
    const [filter, setFilter] = useState('')
    const [error, setError] = useState('')
    const act = (p: Promise<unknown>) => { p.catch(e => setError(String(e))) }
    const load = useCallback(() => act(api.history(machine).then(setList)), [machine])
    useEffect(() => {
        load()
        return on<string>('history:changed', m => { if (m === machine) load() })
    }, [load, machine])

    const f = filter.trim().toLowerCase()
    const shown = list?.filter(e => e.cmd.toLowerCase().includes(f)) ?? []
    return (
        <div className="sheet history" role="dialog" aria-label={t('history')}>
            <header>
                <h2>{t('history')}</h2>
                {list?.some(e => !e.fav) && (
                    <button onClick={() => { if (confirm(t('keepsFavorites'))) act(api.historyClear(machine)) }}>
                        {t('clearHistory')}
                    </button>
                )}
                <button onClick={onClose}>{t('close')}</button>
            </header>
            {!!list?.length && (
                <input className="search" type="search" value={filter} placeholder={t('search')} aria-label={t('search')}
                       autoCapitalize="none" autoCorrect="off" spellCheck={false} onChange={e => setFilter(e.target.value)}/>
            )}
            {error && <p className="error hint" role="alert">{error}</p>}
            <p className="hint">{list?.length === 0 ? t('noHistory') : t('historyHint')}</p>
            <ul>
                {shown.map(e => (
                    <li key={e.cmd}>
                        <button aria-label={`${t(e.fav ? 'unpin' : 'pin')}: ${e.cmd}`} aria-pressed={!!e.fav}
                                onClick={() => act(api.historyPin(machine, e.cmd, !e.fav))}>{e.fav ? '★' : '☆'}</button>
                        <button className="cmd" onClick={() => onType(e.cmd)}><code>{e.cmd}</code></button>
                        <button aria-label={`${t('remove')}: ${e.cmd}`}
                                onClick={() => act(api.historyDelete(machine, e.cmd))}>×</button>
                    </li>
                ))}
            </ul>
        </div>
    )
}
