// Ordered, coalescing writer for one terminal's input.
//
// Wails runs every bound Go method call in its own goroutine, so two quick
// TermWrite calls (fast typing, key repeat, an input method committing
// several characters, automation) can reach the backend in either order
// and scramble what the shell receives ("ls -l" -> "l sl-"). This keeps at
// most one write in flight; whatever arrives meanwhile is queued and sent,
// in order, as a single write once the previous one has finished.

export function orderedWriter(send: (data: string) => Promise<unknown>): (data: string) => void {
    let pending = ''
    let inFlight = false
    const pump = () => {
        if (inFlight || !pending) return
        inFlight = true
        const data = pending
        pending = ''
        send(data)
            .catch(() => { /* a failed write (session closed) must not block later ones */ })
            .finally(() => {
                inFlight = false
                pump()
            })
    }
    return data => {
        if (!data) return
        pending += data
        pump()
    }
}
