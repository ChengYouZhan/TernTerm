import {ReactNode, useLayoutEffect, useRef, useState} from 'react'
import {placeMenu} from './menuPlace'

// A right-click menu (.menu) that stays inside the window: it is measured
// before the browser paints and moved up/left when it would be cut off.
export default function ContextMenu({x, y, children}: { x: number, y: number, children: ReactNode }) {
    const ref = useRef<HTMLDivElement>(null)
    const [pos, setPos] = useState({left: x, top: y})
    useLayoutEffect(() => {
        const r = ref.current?.getBoundingClientRect()
        if (r) setPos(placeMenu(x, y, r.width, r.height, window.innerWidth, window.innerHeight))
    }, [x, y])
    return <div ref={ref} className="menu" style={pos}>{children}</div>
}
