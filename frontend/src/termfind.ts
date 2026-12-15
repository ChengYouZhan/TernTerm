// The parts of xterm's buffer that findLine needs (so tests can fake it).
interface Row {
    isWrapped: boolean
    translateToString(trimRight?: boolean): string
}
interface Rows {
    length: number
    getLine(row: number): Row | undefined
}

// The terminal draws tabs as spaces, and a \r redraws the line, so only the
// last thing drawn after a \r is compared.
function normalize(text: string): string {
    const drawn = text.split('\r').filter(s => s.trim()).pop() ?? ''
    return drawn.replace(/\s+/g, ' ').trim()
}

// findLine looks upwards from row `from` for the line showing `text` and
// returns its first row and how many rows it wraps over. A line that is
// exactly the text wins over a newer one that only contains it. Lines whose
// first row is in `skip` are ignored. Returns null when the line is not there.
export function findLine(buf: Rows, text: string, from: number, skip: Set<number> = new Set()): {row: number, rows: number} | null {
    const want = normalize(text)
    if (!want) return null
    let partial: {row: number, rows: number} | null = null
    let end = Math.min(from, buf.length - 1)
    while (buf.getLine(end + 1)?.isWrapped) end++
    while (end >= 0) {
        let row = end
        while (row > 0 && buf.getLine(row)?.isWrapped) row--
        if (!skip.has(row)) {
            let line = ''
            for (let r = row; r <= end; r++) line += buf.getLine(r)?.translateToString(r === end) ?? ''
            const got = normalize(line)
            const hit = {row, rows: end - row + 1}
            if (got === want) return hit
            if (!partial && got.includes(want)) partial = hit
        }
        end = row - 1
    }
    return partial
}
