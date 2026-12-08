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
