import test from 'node:test'
import assert from 'node:assert/strict'
import {applyMods, ctrlKey, isPaste, keySeq, SHORTCUTS, typedText, unseen} from './keys.ts'

const none = {ctrl: false, alt: false}
const ctrl = {ctrl: true, alt: false}
const alt = {ctrl: false, alt: true}

test('cursor keys follow the application cursor mode', () => {
    assert.equal(keySeq('Up', false, none), '\x1b[A')
    assert.equal(keySeq('Up', true, none), '\x1bOA')
    assert.equal(keySeq('Left', true, ctrl), '\x1b[1;5D')
    assert.equal(keySeq('PgDn', false, none), '\x1b[6~')
    assert.equal(keySeq('PgUp', false, alt), '\x1b[5;3~')
    assert.equal(keySeq('Esc', true, none), '\x1b')
    assert.equal(keySeq('Tab', false, none), '\t')
})

test('Ctrl and Alt change one character only', () => {
    assert.equal(applyMods('c', ctrl), '\x03')
    assert.equal(applyMods('C', ctrl), '\x03')
    assert.equal(applyMods('[', ctrl), '\x1b')
    assert.equal(applyMods(' ', ctrl), '\0')
    assert.equal(applyMods('b', alt), '\x1bb')
    assert.equal(applyMods('x', {ctrl: true, alt: true}), '\x1b\x18')
    assert.equal(applyMods('ls -l', ctrl), 'ls -l')
    assert.equal(applyMods('中', ctrl), '中')
    assert.equal(applyMods('c', none), 'c')
})

test('shortcut buttons send control characters', () => {
    assert.equal(ctrlKey('C'), '\x03')
    assert.equal(ctrlKey('Z'), '\x1a')
    for (const k of SHORTCUTS) assert.ok(ctrlKey(k) < ' ')
    // An armed Ctrl does not change them again.
    assert.equal(applyMods('\x03', ctrl), '\x03')
})

test('Enter from a keyboard becomes a carriage return', () => {
    assert.equal(typedText('ls\n'), 'ls\r')
    assert.equal(typedText('a\r\nb'), 'a\rb')
})

test('lines from a keyboard clipboard are pasted, not typed', () => {
    for (const s of ['echo one\necho two', 'ls\n', 'a\r\nb']) assert.equal(isPaste(s), true, JSON.stringify(s))
    for (const s of ['l', 'echo one', '\r', '\n', '\r\n', '你好', '']) assert.equal(isPaste(s), false, JSON.stringify(s))
})

test('output already covered by a replay is not drawn twice', () => {
    const b = new Uint8Array([1, 2, 3, 4])
    assert.deepEqual([...unseen(b, 4, 0)], [1, 2, 3, 4])
    assert.deepEqual([...unseen(b, 10, 8)], [3, 4])
    assert.deepEqual([...unseen(b, 10, 10)], [])
    assert.deepEqual([...unseen(b, 10, 12)], [])
})
