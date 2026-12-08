// Tiny app-wide event bus for things plugins may observe that don't come
// from the backend: keystrokes typed into terminals, and requests to focus
// the active terminal.

type InputFn = (id: string, data: string) => void

const inputs = new Set<InputFn>()

/** TerminalView reports every chunk the user types. */
export function emitTerminalInput(id: string, data: string) {
    for (const fn of inputs) fn(id, data)
}

export function onTerminalInput(fn: InputFn): () => void {
    inputs.add(fn)
    return () => inputs.delete(fn)
}

const focusers = new Map<string, () => void>()

/** TerminalView registers how to focus itself. */
export function registerFocus(id: string, fn: () => void): () => void {
    focusers.set(id, fn)
    return () => focusers.delete(id)
}

export function focusTerminal(id: string) {
    focusers.get(id)?.()
}

/** Rows of a terminal's rendered buffer (what xterm.js shows, colors removed). */
export type TerminalRows = {
    start: number       // buffer row index of rows[0]
    rows: string[]      // one entry per screen row, right-trimmed
    wrapped: boolean[]  // true when a row continues the previous one (soft wrap)
    cursor: number      // buffer row index of the cursor
}

type Reader = (from: number | undefined, max: number) => TerminalRows

const readers = new Map<string, Reader>()

/** TerminalView registers how to read its buffer. */
export function registerReader(id: string, fn: Reader): () => void {
    readers.set(id, fn)
    return () => readers.delete(id)
}

/** Rows from `from` (default: the last `max`) up to the end of the buffer. */
export function readTerminal(id: string, from: number | undefined, max: number): TerminalRows | null {
    return readers.get(id)?.(from, max) ?? null
}
