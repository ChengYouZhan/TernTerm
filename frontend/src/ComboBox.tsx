import {InputHTMLAttributes, KeyboardEvent, useEffect, useRef, useState} from 'react'
import {comboItems} from './comboFilter'

type InputProps = Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'list'>

/**
 * A text field with a ▾ menu of suggestions; any typed value is allowed.
 * Used instead of <datalist>, whose menu filters by the field's current
 * value and so hides the other choices once one is picked (see comboFilter).
 */
export function ComboBox({value, onChange, options, buttonLabel, inputProps}: {
    value: string
    onChange: (v: string) => void
    options: string[]
    buttonLabel: string
    inputProps?: InputProps
}) {
    const [open, setOpen] = useState(false)
    const [filtering, setFiltering] = useState(false)
    const [hi, setHi] = useState(-1)
    const boxRef = useRef<HTMLDivElement>(null)
    const items = comboItems(options, value, filtering)
    const show = open && items.length > 0

    useEffect(() => {
        if (!open) return
        const onDoc = (e: MouseEvent) => {
            if (boxRef.current && !boxRef.current.contains(e.target as Node)) setOpen(false)
        }
        window.addEventListener('mousedown', onDoc)
        return () => window.removeEventListener('mousedown', onDoc)
    }, [open])

    const openAll = () => { setFiltering(false); setHi(-1); setOpen(true) }
    const pick = (v: string) => { onChange(v); setOpen(false) }

    const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault()
            if (!show) { openAll(); return }
            const n = items.length
            setHi(h => e.key === 'ArrowDown' ? (h + 1) % n : (h <= 0 ? n - 1 : h - 1))
        } else if (e.key === 'Enter' && show && hi >= 0 && hi < items.length) {
            e.preventDefault() // pick the item instead of submitting the form
            pick(items[hi])
        }
    }

    // On the wrapper so it also works with focus on the ▾ button or an item.
    const onBoxKey = (e: KeyboardEvent<HTMLDivElement>) => {
        if (e.key === 'Escape' && show) {
            // Modal closes on Escape through a window listener; stop the native
            // event at React's root so Escape only closes this menu.
            e.nativeEvent.stopImmediatePropagation()
            e.stopPropagation()
            setOpen(false)
        }
    }

    return (
        <div className="combobox" ref={boxRef} onKeyDown={onBoxKey}>
            <input {...inputProps} value={value} onKeyDown={onKey}
                   onChange={e => { onChange(e.target.value); setFiltering(true); setHi(-1); setOpen(true) }}/>
            <button type="button" className="combobox-btn" aria-label={buttonLabel} title={buttonLabel}
                    disabled={options.length === 0}
                    onClick={() => (show ? setOpen(false) : openAll())}>▾</button>
            {show && (
                <div className="combobox-menu" role="listbox">
                    {items.map((o, i) => (
                        <button type="button" key={o} role="option" title={o} aria-selected={o === value}
                                className={'combobox-item' + (o === value ? ' active' : '') + (i === hi ? ' hi' : '')}
                                onMouseDown={e => e.preventDefault()} onClick={() => pick(o)}>
                            {o}
                        </button>
                    ))}
                </div>
            )}
        </div>
    )
}
