// placeMenu keeps a context menu of size w×h opened at the click point
// (x, y) inside a W×H window: it opens upward / leftward when there is no
// room below / to the right, and is clamped to a small margin otherwise.
export function placeMenu(x: number, y: number, w: number, h: number, W: number, H: number, margin = 4) {
    let left = x, top = y
    if (left + w > W - margin) left = x - w >= margin ? x - w : W - margin - w
    if (top + h > H - margin) top = y - h >= margin ? y - h : H - margin - h
    return {left: Math.max(margin, left), top: Math.max(margin, top)}
}
