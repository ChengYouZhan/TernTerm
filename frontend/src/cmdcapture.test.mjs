import test from 'node:test'
import assert from 'node:assert/strict'
import {abandonsLine, cleanCommand, CommandCapture, stripPrompt} from './cmdcapture.ts'

test('cleanCommand trims the right side only', () => {
    assert.equal(cleanCommand('ls -la   '), 'ls -la')
    assert.equal(cleanCommand(' secret cmd'), ' secret cmd') // backend skips it
    assert.equal(cleanCommand('    '), '')
})

test('incremental search lines are not commands', () => {
    assert.equal(cleanCommand("(reverse-i-search)`ma': make all"), '')
    assert.equal(cleanCommand('bck-i-search: ma_'), '')
})

test('stripPrompt uses the learned prompt, then a usual prompt end', () => {
    assert.equal(stripPrompt('$ ls /usr/', '$ '), 'ls /usr/')
    assert.equal(stripPrompt('me@box:~/src$ make', 'me@box:~$ '), 'make')
    assert.equal(stripPrompt('root@dev:/# cat /proc/x', ''), 'cat /proc/x')
    assert.equal(stripPrompt('PS C:\\Users\\me> dir', ''), 'dir')
    assert.equal(stripPrompt('hello world', ''), null)
})

test('abandonsLine', () => {
    assert.ok(abandonsLine('\x03'))
    assert.ok(!abandonsLine('a'))
})

// A screen with the given rows and the cursor at [row, col].
function screen(rows, cursor, type = 'normal') {
    const line = s => ({isWrapped: s.startsWith('\\'), translateToString: (_, a = 0, b) => s.replace(/^\\/, '').slice(a, b)})
    return {buffer: {active: {type, baseY: 0, cursorY: cursor[0], cursorX: cursor[1], getLine: y => rows[y] === undefined ? undefined : line(rows[y])}}}
}

test('CommandCapture reads the line on Enter, also when it wraps', () => {
    const term = screen(['$ '], [0, 2])
    const c = new CommandCapture(term)
    assert.equal(c.input('e'), '')
    Object.assign(term, screen(['$ echo aa', '\\bb'], [1, 2]))
    assert.equal(c.input('\r'), 'echo aabb')
    assert.equal(c.input('\r'), '') // nothing typed since
})

test('CommandCapture finds the prompt again after the line moved', () => {
    const c = new CommandCapture(screen(['$ ls -l'], [0, 2]))
    c.input('l')
    c.moved()
    assert.equal(c.input('\r'), 'ls -l')
})

test('CommandCapture ignores abandoned lines and full-screen programs', () => {
    const term = screen(['$ rm x'], [0, 2])
    const c = new CommandCapture(term)
    c.input('r')
    c.input('\x03')
    assert.equal(c.input('\r'), '')
    c.input('r')
    Object.assign(term, screen(['$ rm x'], [0, 2], 'alternate'))
    assert.equal(c.input('\r'), '')
})
