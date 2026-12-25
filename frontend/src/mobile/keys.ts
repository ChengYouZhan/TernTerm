// Turns the on-screen key bar into the bytes a terminal expects.

export type Mods = { ctrl: boolean, alt: boolean }

export type KeyName = 'Esc' | 'Tab' | 'Up' | 'Down' | 'Left' | 'Right' | 'Home' | 'End' | 'PgUp' | 'PgDn'

const CURSOR: Partial<Record<KeyName, string>> = {Up: 'A', Down: 'B', Right: 'C', Left: 'D', Home: 'H', End: 'F'}
const TILDE: Partial<Record<KeyName, string>> = {PgUp: '5', PgDn: '6'}

// appCursor: the program asked for application cursor keys (vim, less…).
export function keySeq(key: KeyName, appCursor: boolean, mods: Mods): string {
    const m = 1 + (mods.alt ? 2 : 0) + (mods.ctrl ? 4 : 0) // xterm's modifier number
    const letter = CURSOR[key]
    if (letter) {
        if (m > 1) return `\x1b[1;${m}${letter}`
        return (appCursor ? '\x1bO' : '\x1b[') + letter
    }
    const n = TILDE[key]
    if (n) return m > 1 ? `\x1b[${n};${m}~` : `\x1b[${n}~`
    const c = key === 'Tab' ? '\t' : '\x1b'
    return mods.alt ? '\x1b' + c : c
}

// Shortcuts with their own button.
export const SHORTCUTS = ['C', 'D', 'Z', 'L', 'R', 'A', 'E', 'U', 'K', 'W']

export function ctrlKey(letter: string): string {
    return applyMods(letter, {ctrl: true, alt: false})
}

// applyMods adds the armed Ctrl/Alt to one typed character. Longer input (a
// paste, a word from the input method) is left alone.
export function applyMods(data: string, mods: Mods): string {
    if ([...data].length !== 1) return data
    let out = data
    if (mods.ctrl) {
        const c = data.toUpperCase().charCodeAt(0)
        if (c >= 0x40 && c <= 0x5f) out = String.fromCharCode(c - 0x40) // @ A–Z [ \ ] ^ _
        else if (data === ' ') out = '\0'
        else if (data === '?') out = '\x7f'
        else if (data === '/' || data === '-') out = '\x1f' // both mean Ctrl+_
    }
    return mods.alt ? '\x1b' + out : out
}

// Text committed by a keyboard: Enter is a carriage return in a terminal.
export function typedText(s: string): string {
    return s.replace(/\r\n|\n/g, '\r')
}

// isPaste tells a pasted block from typing. A keyboard's clipboard hands over
// its text like a typed word; sent as is, every line of it would run at once.
export function isPaste(s: string): boolean {
    return s.length > 1 && /[\r\n]/.test(s) && s !== '\r\n'
}

export function b64ToBytes(b64: string): Uint8Array {
    const bin = atob(b64)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out
}

// unseen returns the part of an output event that a replay ending at
// `shown` has not covered yet.
export function unseen(bytes: Uint8Array, end: number, shown: number): Uint8Array {
    const fresh = end - shown
    if (fresh <= 0) return bytes.subarray(bytes.length)
    return fresh >= bytes.length ? bytes : bytes.subarray(bytes.length - fresh)
}
