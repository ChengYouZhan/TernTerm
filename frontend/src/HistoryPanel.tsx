import {useCallback, useEffect, useMemo, useState} from 'react'
import {HistoryClear, HistoryDelete, HistoryList, HistoryMoveFavorite, HistorySetFavorite} from '../wailsjs/go/main/App'
import {EventsOn} from '../wailsjs/runtime/runtime'
import {history} from '../wailsjs/go/models'
import {useI18n} from './i18n'

type Props = {
    // History key of the current terminal (terminal.Info.machine); none
    // when no terminal tab is open.
    machine?: string
    // Type a command into the current terminal (without pressing Enter).
    onType: (cmd: string) => void
}

// Command history of the current terminal's machine, favorites first.
// Click types a command into the terminal; ★ pins it; favorites 1-9 are
// also on Ctrl+1…Ctrl+9 in the terminal; drag favorites to reorder.
export default function HistoryPanel({machine, onType}: Props) {
    const {t} = useI18n()
    const [open, setOpen] = useState(() => localStorage.getItem('fx:historyOpen') !== 'false')
    const [list, setList] = useState<history.Entry[]>([])
    const [filter, setFilter] = useState('')
    const [error, setError] = useState('')
    const [drag, setDrag] = useState<string | null>(null)

    const load = useCallback(() => {
        if (!machine) { setList([]); return }
        HistoryList(machine).then(l => { setList(l ?? []); setError('') }).catch(e => setError(String(e)))
    }, [machine])

    useEffect(() => { load() }, [load])
    useEffect(() => EventsOn('history:changed', (m: string) => { if (m === machine) load() }), [machine, load])

    const shown = useMemo(() => {
        const f = filter.trim().toLowerCase()
        return f ? list.filter(e => e.cmd.toLowerCase().includes(f)) : list
    }, [list, filter])

    const act = (p: Promise<unknown>) => p.catch(e => setError(String(e)))
    const toggleOpen = () => setOpen(o => { localStorage.setItem('fx:historyOpen', String(!o)); return !o })
    const label = machine === 'local' ? t('history.local') : machine?.replace(/^(adb|serial):/, '')

    return (
        <div className={'history' + (open ? ' open' : '')}>
            <div className="history-head" onClick={toggleOpen}>
                <span className="history-caret">{open ? '▾' : '▸'}</span>
                <span className="history-title">{t('history.title')}</span>
                {machine && <span className="history-machine" title={machine}>{label}</span>}
                {open && machine && list.some(e => !e.fav) && (
                    <button title={t('history.clear')} onClick={e => {
                        e.stopPropagation()
                        if (confirm(t('history.clearConfirm', {machine: label ?? ''}))) act(HistoryClear(machine))
                    }}>🗑</button>
                )}
            </div>
            {open && (
                <>
                    <input className="history-filter" value={filter} placeholder={t('history.filter')}
                           spellCheck={false} onChange={e => setFilter(e.target.value)}/>
                    {error && <div className="history-error">{error}</div>}
                    <div className="history-list">
                        {!machine && <div className="history-empty">{t('history.noTerminal')}</div>}
                        {machine && shown.length === 0 && <div className="history-empty">{t('history.empty')}</div>}
                        {shown.map(e => (
                            <div key={e.cmd}
                                 className={'history-row' + (e.fav ? ' fav' : '') + (drag === e.cmd ? ' dragging' : '')}
                                 title={e.cmd + '\n' + t('history.rowTip', {count: e.count})}
                                 draggable={!!e.fav}
                                 onDragStart={() => setDrag(e.cmd)}
                                 onDragEnd={() => setDrag(null)}
                                 onDragOver={ev => { if (drag && e.fav) ev.preventDefault() }}
                                 onDrop={ev => {
                                     ev.preventDefault()
                                     if (drag && e.fav && drag !== e.cmd) act(HistoryMoveFavorite(machine!, drag, e.fav))
                                     setDrag(null)
                                 }}
                                 onClick={() => onType(e.cmd)}>
                                <button className={'history-star' + (e.fav ? ' on' : '')}
                                        title={e.fav ? t('history.unpin') : t('history.pin')}
                                        onClick={ev => { ev.stopPropagation(); act(HistorySetFavorite(machine!, e.cmd, !e.fav)) }}>
                                    {e.fav ? '★' : '☆'}
                                </button>
                                {!!e.fav && e.fav <= 9 && <span className="history-key" title={`Ctrl+${e.fav}`}>{e.fav}</span>}
                                <span className="history-cmd">{e.cmd}</span>
                                <button className="history-del" title={t('history.delete')}
                                        onClick={ev => { ev.stopPropagation(); act(HistoryDelete(machine!, e.cmd)) }}>×</button>
                            </div>
                        ))}
                    </div>
                </>
            )}
        </div>
    )
}
