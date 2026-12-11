import {CSSProperties, useCallback, useEffect, useState} from 'react'
import {apiFor, BinaryFile} from './fileApi'
import {fmtBytes} from './Transfers'
import {useI18n} from './i18n'

type Props = {
    sessionId: string
    path: string
    visible: boolean
    style?: CSSProperties
    onFocus?: () => void
    onEditText?: () => void
}

const ZOOM_STEPS = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 4]

// Built-in image preview tab for local, SFTP, and ADB files.
export default function ImageTab({sessionId, path, visible, style, onFocus, onEditText}: Props) {
    const {t} = useI18n()
    const [file, setFile] = useState<BinaryFile | null>(null)
    const [error, setError] = useState('')
    const [loading, setLoading] = useState(true)
    const [dims, setDims] = useState<{ w: number, h: number } | null>(null)
    const [fit, setFit] = useState(true)
    const [zoom, setZoom] = useState(1)
    const [checker, setChecker] = useState(true)

    const load = useCallback(async () => {
        setLoading(true)
        try {
            const bf = await apiFor(sessionId).readBinary(path)
            setFile(bf)
            setError('')
            setDims(null)
        } catch (e) {
            setError(String(e))
        } finally {
            setLoading(false)
        }
    }, [sessionId, path])

    useEffect(() => { load() }, [load])

    const stepZoom = (dir: 1 | -1) => {
        setFit(false)
        setZoom(cur => {
            if (dir > 0) return ZOOM_STEPS.find(z => z > cur + 0.01) ?? ZOOM_STEPS[ZOOM_STEPS.length - 1]
            for (let i = ZOOM_STEPS.length - 1; i >= 0; i--) {
                if (ZOOM_STEPS[i] < cur - 0.01) return ZOOM_STEPS[i]
            }
            return ZOOM_STEPS[0]
        })
    }

    const isSvg = path.toLowerCase().endsWith('.svg')

    return (
        <div className="imgview" style={{...style, display: visible ? 'flex' : 'none'}} onMouseDown={onFocus}>
            <div className="editor-toolbar">
                <span className="imgview-path" title={path}>{path}</span>
                {dims && <span className="imgview-meta mono">{dims.w} × {dims.h}</span>}
                {file && <span className="imgview-meta mono">{fmtBytes(file.size)}</span>}
                <span className="sep"/>
                <button onClick={() => stepZoom(-1)} title={t('img.zoomOut')}>−</button>
                <button className={!fit && zoom === 1 ? 'on' : ''}
                        onClick={() => { setFit(false); setZoom(1) }} title={t('img.actualSize')}>
                    {fit ? t('img.fit') : `${Math.round(zoom * 100)}%`}
                </button>
                <button onClick={() => stepZoom(1)} title={t('img.zoomIn')}>+</button>
                <button className={fit ? 'on' : ''} onClick={() => setFit(true)} title={t('img.fitTip')}>
                    {t('img.fit')}
                </button>
                <button className={checker ? 'on' : ''} onClick={() => setChecker(c => !c)}
                        title={t('img.checkerTip')}>▦</button>
                {isSvg && onEditText && (
                    <button onClick={onEditText}>{t('file.edit')}</button>
                )}
                <button onClick={load} title={t('file.refresh')}>⟳</button>
            </div>

            {error && <div className="sftp-error">{error}</div>}

            <div className={'imgview-canvas' + (checker ? ' checker' : '')}
                 onWheel={e => {
                     if (e.ctrlKey || e.metaKey) return
                     e.preventDefault()
                     stepZoom(e.deltaY < 0 ? 1 : -1)
                 }}>
                {loading && !file && <div className="empty">{t('img.loading')}</div>}
                {file && (
                    <img
                        src={`data:${file.mime};base64,${file.data}`}
                        alt={path}
                        draggable={false}
                        className={fit ? 'fit' : 'zoomed'}
                        style={!fit && dims ? {width: Math.round(dims.w * zoom), height: Math.round(dims.h * zoom)} : undefined}
                        onLoad={e => setDims({w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight})}
                        onClick={() => {
                            if (fit) { setFit(false); setZoom(1) }
                            else setFit(true)
                        }}
                    />
                )}
            </div>
        </div>
    )
}
