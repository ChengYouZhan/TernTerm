import test from 'node:test'
import assert from 'node:assert/strict'
import {findLine} from './termfind.ts'

// buf fakes xterm's buffer; a row starting with '+' continues the row above.
const buf = rows => ({
    length: rows.length,
    getLine: i => rows[i] === undefined ? undefined : {
        isWrapped: rows[i].startsWith('+'),
        translateToString: () => rows[i].replace(/^\+/, ''),
    },
})

test('finds the matching line, not the one the cursor is on', () => {
    const b = buf(['$ tail log', 'INFO ok', 'ERROR boom', 'INFO later', '$ '])
    assert.deepEqual(findLine(b, 'ERROR boom', 4), {row: 2, rows: 1})
})

test('joins wrapped rows and reports how many the line covers', () => {
    const b = buf(['ERROR a very ', '+long line', '$ '])
    assert.deepEqual(findLine(b, 'ERROR a very long line', 2), {row: 0, rows: 2})
})

test('prefers a whole line over a newer line that only contains the text', () => {
    const b = buf(['ERROR boom', 'echo "ERROR boom"', '$ '])
    assert.deepEqual(findLine(b, 'ERROR boom', 2), {row: 0, rows: 1})
    assert.deepEqual(findLine(buf(['say ERROR boom now']), 'ERROR boom', 0), {row: 0, rows: 1})
})

test('skips rows already marked, so repeated lines are each marked once', () => {
    const b = buf(['ERROR x', 'ERROR x', '$ '])
    assert.deepEqual(findLine(b, 'ERROR x', 2, new Set([1])), {row: 0, rows: 1})
    assert.equal(findLine(b, 'ERROR x', 2, new Set([0, 1])), null)
})

test('tolerates CR, tabs drawn as spaces, and gives up on blank or missing text', () => {
    assert.deepEqual(findLine(buf(['a       b']), 'a\tb\r', 0), {row: 0, rows: 1})
    assert.deepEqual(findLine(buf(['50%100%', '100%']), ' 50%\r100%\r', 1), {row: 1, rows: 1})
    assert.equal(findLine(buf(['a']), '  ', 0), null)
    assert.equal(findLine(buf(['a']), 'zzz', 0), null)
})
