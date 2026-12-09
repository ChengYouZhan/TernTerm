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
