// Formatting of received terminal bytes before they reach xterm: optional
// per-line timestamps (any terminal, shown in a gutter) and a hex dump view
// (serial tabs, stamps inline at the start of each row).
// Pure functions only, so `npm test` can run them in Node.

export type RxMode = 'text' | 'hex'

// What the terminal is given, in order: bytes/strings to write, and
// {stamp} marks where a new text line starts (time of its first byte). In
// text mode the stamp is drawn in a gutter beside the line, not written
// into the stream: shells redraw lines with absolute cursor moves, and
// inserted text would shift them.
export type Part = Uint8Array | string | { stamp: number }

const DIM = '\x1b[2m', UNDIM = '\x1b[22m'

// "12:34:56.789" in local time.
export function stamp(ms: number): string {
    const d = new Date(ms)
    const p = (n: number, w = 2) => String(n).padStart(w, '0')
    return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
}

// Visible width of one hex row; used to pick 16 or 8 bytes per row so a row
// never wraps (a wrapped row could not be redrawn in place).
export function rowWidth(perRow: number, stamps: boolean): number {
    const stampW = stamps ? 15 : 0 // "[12:34:56.789] "
    const gap = perRow > 8 ? 1 : 0 // extra space between the two halves
    return stampW + 10 + perRow * 3 - 1 + gap + 2 + perRow + 2
}

export function bytesPerRow(cols: number, stamps: boolean): number {
    for (const n of [16, 8]) if (rowWidth(n, stamps) <= cols) return n
    return 4
}

export function hexRow(offset: number, bytes: number[], perRow: number, time: number | null): string {
    let hex = ''
    for (let i = 0; i < perRow; i++) {
        if (i > 0) hex += perRow > 8 && i === perRow / 2 ? '  ' : ' '
        hex += i < bytes.length ? bytes[i].toString(16).padStart(2, '0') : '  '
    }
    let ascii = ''
    for (const b of bytes) ascii += b >= 0x20 && b < 0x7f ? String.fromCharCode(b) : '.'
    const ts = time === null ? '' : `${DIM}[${stamp(time)}]${UNDIM} `
    return `${ts}${DIM}${offset.toString(16).padStart(8, '0')}${UNDIM}  ${hex}  |${ascii.padEnd(perRow)}|`
}

// RxFormatter keeps the state that spans chunks: whether the next byte
// starts a line (text mode), and the partly filled row (hex mode), which is
// redrawn in place as more bytes arrive.
export class RxFormatter {
    mode: RxMode
    stamps: boolean
    perRow: number
    private atLineStart = true
    private row: number[] = []
    private rowTime = 0
    private offset = 0

    constructor(mode: RxMode, stamps: boolean, perRow = 16) {
        this.mode = mode
        this.stamps = stamps
        this.perRow = perRow
    }

    // altScreen: a full-screen program (vim, top) is drawing; inserting a
    // timestamp would shift its layout, so text passes through untouched.
    feed(b: Uint8Array, now: number, altScreen = false): Part[] {
        return this.mode === 'hex' ? [this.feedHex(b, now)] : this.feedText(b, now, altScreen)
    }

    // A line gets its timestamp at its first printable character, so blank
    // lines, and escape sequences such as a screen clear sent at the start
    // of a line, never carry a stamp of their own.
    private feedText(b: Uint8Array, now: number, altScreen: boolean): Part[] {
        if (!this.stamps) {
            for (const c of b) this.track(c)
            return [b]
        }
        const parts: Part[] = []
        let from = 0
        for (let i = 0; i < b.length; i++) {
            if (this.track(b[i]) && this.atLineStart) {
                this.atLineStart = false
                if (altScreen) continue // full-screen programs (vim, top): no stamps
                if (i > from) parts.push(b.subarray(from, i))
                parts.push({stamp: now})
                from = i
            }
        }
        if (from < b.length) parts.push(b.subarray(from))
        return parts
    }

    // Escape-sequence state: 0 text, 1 after ESC, 2 CSI, 3 OSC/DCS string,
    // 4 ESC seen inside a string (maybe the ST terminator).
    private esc = 0

    // track follows line starts and escape sequences; it returns true when
    // c is a printable character (one that starts visible text).
    private track(c: number): boolean {
        switch (this.esc) {
            case 1:
                this.esc = c === 0x5b ? 2 : c === 0x5d || c === 0x50 || c === 0x5f || c === 0x5e ? 3 : 0
                return false
            case 2:
                if (c >= 0x40 && c <= 0x7e) this.esc = 0
                return false
            case 3:
                if (c === 0x07) this.esc = 0
                else if (c === 0x1b) this.esc = 4
                return false
            case 4:
                this.esc = c === 0x5c ? 0 : 3
                return false
        }
        if (c === 0x1b) { this.esc = 1; return false }
        if (c === 0x0a) { this.atLineStart = true; return false }
        return c >= 0x20 && c !== 0x7f // UTF-8 lead/continuation bytes count as printable
    }

    private feedHex(b: Uint8Array, now: number): string {
        let out = ''
        for (const c of b) {
            if (this.row.length === 0) this.rowTime = now
            this.row.push(c)
            if (this.row.length === this.perRow) {
                out += '\r\x1b[2K' + this.rowText() + '\r\n'
                this.offset += this.perRow
                this.row = []
            }
        }
        if (this.row.length > 0) out += '\r\x1b[2K' + this.rowText()
        return out
    }

    private rowText(): string {
        return hexRow(this.offset, this.row, this.perRow, this.stamps ? this.rowTime : null)
    }
}

// RxHistory keeps the last `cap` bytes received (with arrival times) so a
// serial tab can be redrawn when switching between text and hex.
export class RxHistory {
    private chunks: { t: number, b: Uint8Array }[] = []
    private size = 0
    private cap: number
    // (No constructor parameter properties: Node's type stripping can't run them.)
    constructor(cap = 1 << 20) { this.cap = cap }

    push(b: Uint8Array, t: number) {
        this.chunks.push({t, b})
        this.size += b.length
        while (this.size > this.cap && this.chunks.length > 1) this.size -= this.chunks.shift()!.b.length
    }

    replay(f: RxFormatter): Part[] {
        return this.chunks.flatMap(c => f.feed(c.b, c.t))
    }
}

// parseHex reads what the user typed in the hex send box:
// "AA 55 01 ff", "AA5501FF", "0xAA,0x55", "aa:55". Returns the bytes or
// throws an Error that names the bad token.
export function parseHex(s: string): Uint8Array {
    const out: number[] = []
    for (let tok of s.trim().split(/[\s,;:]+/)) {
        if (!tok) continue
        tok = tok.replace(/^0x/i, '')
        if (!/^[0-9a-f]+$/i.test(tok)) throw new Error(`not hex: "${tok}"`)
        if (tok.length <= 2) {
            out.push(parseInt(tok, 16))
            continue
        }
        if (tok.length % 2) throw new Error(`odd number of digits: "${tok}"`)
        for (let i = 0; i < tok.length; i += 2) out.push(parseInt(tok.slice(i, i + 2), 16))
    }
    if (out.length === 0) throw new Error('nothing to send')
    return Uint8Array.from(out)
}
