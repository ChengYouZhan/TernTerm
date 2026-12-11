// Pure directory navigation history for FilePanel (Back / Forward + mouse side buttons).

export type NavHistory = {
    items: string[]
    idx: number
}

export function emptyHistory(): NavHistory {
    return {items: [], idx: -1}
}

export function pushHistory(h: NavHistory, dir: string, max = 50): NavHistory {
    if (h.idx >= 0 && h.items[h.idx] === dir) return h
    const head = h.items.slice(0, h.idx + 1)
    head.push(dir)
    const trimmed = head.length > max ? head.slice(head.length - max) : head
    return {items: trimmed, idx: trimmed.length - 1}
}

export function canGoBack(h: NavHistory): boolean {
    return h.idx > 0
}

export function canGoForward(h: NavHistory): boolean {
    return h.idx >= 0 && h.idx < h.items.length - 1
}

export function goBack(h: NavHistory): { next: NavHistory, dir: string | null } {
    if (!canGoBack(h)) return {next: h, dir: null}
    const idx = h.idx - 1
    return {next: {items: h.items, idx}, dir: h.items[idx]}
}

export function goForward(h: NavHistory): { next: NavHistory, dir: string | null } {
    if (!canGoForward(h)) return {next: h, dir: null}
    const idx = h.idx + 1
    return {next: {items: h.items, idx}, dir: h.items[idx]}
}
