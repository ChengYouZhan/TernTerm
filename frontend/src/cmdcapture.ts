// Command capture for the history panel. When Enter is pressed, the command
// is read from the screen, from where the cursor was at the first keystroke
// of the line (the end of the prompt, whatever the prompt looks like) to the
// end of that line and its wrapped continuation rows. Reading the screen
// instead of the keystrokes gets Tab completion and ↑ recall right, and
// never sees passwords, which shells don't echo.

// Typed input starts here (absolute buffer row, cell column).
export type InputStart = { row: number, col: number }

// What a bash/zsh incremental search shows instead of the command line.
const SEARCH_PROMPT = /\((reverse|bck|fwd|i)-i?-?search\)|^bck-i-search:|^(reverse|forward)-i-search/

// cleanCommand turns the captured screen text into a history entry, or ""
// when there is nothing worth keeping. A leading space is kept on purpose:
// the backend skips those commands (the "don't record this" convention).
export function cleanCommand(text: string): string {
    const s = text.replace(/\s+$/, '')
    if (!s.trim() || SEARCH_PROMPT.test(s)) return ''
    return s
}

// stripPrompt is the fallback when the first keystroke came before the
// prompt was drawn (typing ahead, ↑ right after Enter): the start position
// is then on an older line. The prompt is cut using the one learned from
// the last good capture, else at a usual prompt end ("$ ", "# ", "> ",
// "% "). Returns null when no prompt is recognised (nothing is recorded).
export function stripPrompt(line: string, lastPrompt: string): string | null {
    if (lastPrompt.trim() && line.startsWith(lastPrompt)) return line.slice(lastPrompt.length)
    const m = /^.{0,200}?[$#>%] /.exec(line)
    return m ? line.slice(m[0].length) : null
}

// The bytes that mean "this line is abandoned": Ctrl+C, Ctrl+D, Ctrl+G.
export function abandonsLine(data: string): boolean {
    return data === '\x03' || data === '\x04' || data === '\x07'
}

type Line = { isWrapped: boolean, translateToString(trimRight?: boolean, start?: number, end?: number): string }
// The part of xterm's Terminal that is read here.
type Screen = {
    buffer: { active: { type: string, baseY: number, cursorY: number, cursorX: number, getLine(y: number): Line | undefined } }
}

// CommandCapture follows what is typed into one terminal. Call input() with
// the data before it is sent, while the cursor is still at the prompt.
export class CommandCapture {
    private start: InputStart | null = null // where the current line's input began
    private lastPrompt = '' // text before the input, from the last good capture

    private readonly term: Screen

    constructor(term: Screen) { this.term = term }

    reset() { this.start = null }

    // moved: the typed line was redrawn elsewhere, so its start is unknown and
    // the prompt has to be recognised in the text instead.
    moved() { if (this.start) this.start = {row: -1, col: 0} }

    // mark remembers where typing begins, unless it already began.
    mark() {
        if (this.start) return
        const b = this.term.buffer.active
        this.start = {row: b.baseY + b.cursorY, col: b.cursorX}
    }

    // input returns the command when data is the Enter that runs one, else "".
    input(data: string): string {
        if (this.term.buffer.active.type === 'alternate') this.reset() // vim, less, …
        else if (data === '\r') return this.read()
        else if (abandonsLine(data) || data.includes('\r')) this.reset() // Ctrl+C, or a multi-line paste
        else this.mark()
        return ''
    }

    private read(): string {
        const s = this.start
        this.start = null
        const b = this.term.buffer.active
        if (!s) return ''
        // The logical line the cursor is on (wrapped rows joined).
        let first = b.baseY + b.cursorY
        while (first > 0 && b.getLine(first)?.isWrapped) first--
        const rowsFrom = (row: number, col: number) => {
            let text = ''
            for (let r = row; ; r++) {
                const line = b.getLine(r)
                if (!line || (r > row && !line.isWrapped)) break
                const last = !b.getLine(r + 1)?.isWrapped
                text += line.translateToString(last, r === row ? col : 0)
            }
            return text
        }
        if (s.row >= first && s.row <= b.baseY + b.cursorY) {
            if (s.row === first) this.lastPrompt = b.getLine(first)?.translateToString(false, 0, s.col) ?? ''
            return cleanCommand(rowsFrom(s.row, s.col))
        }
        // Typed ahead of the prompt: the start is on an older line.
        const cmd = stripPrompt(rowsFrom(first, 0), this.lastPrompt)
        return cmd === null ? '' : cleanCommand(cmd)
    }
}
