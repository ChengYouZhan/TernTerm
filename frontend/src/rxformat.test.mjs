// Run with `npm test` (Node strips the TypeScript types when importing).
import test from 'node:test'
import assert from 'node:assert/strict'
import {RxFormatter, RxHistory, bytesPerRow, hexRow, parseHex, rowWidth, stamp} from './rxformat.ts'

const bytes = s => new TextEncoder().encode(s)
const text = x => typeof x === 'string' ? x : new TextDecoder().decode(x)
const plain = s => s.replace(/\x1b\[[0-9;]*[A-Za-z]/g, '')
const T = new Date(2026, 0, 2, 3, 4, 5, 6).getTime()

test('stamp is local HH:MM:SS.mmm', () => {
    assert.equal(stamp(T), '03:04:05.006')
})

test('text mode without timestamps passes bytes through', () => {
    const f = new RxFormatter('text', false)
    const b = bytes('a\r\nb')
    assert.equal(f.feed(b, T), b)
})

test('timestamps go before each line, also across chunks', () => {
    const f = new RxFormatter('text', true)
    let out = text(f.feed(bytes('one\r\ntw'), T))
    out += text(f.feed(bytes('o\r\n'), T))
    out += text(f.feed(bytes('three'), T + 1000))
    assert.equal(plain(out), '[03:04:05.006] one\r\n[03:04:05.006] two\r\n[03:04:06.006] three')
})

test('the stamp is the arrival time of the line\'s first byte', () => {
    const f = new RxFormatter('text', true)
    f.feed(bytes('x\n'), T)
    assert.equal(plain(text(f.feed(bytes('later'), T + 2000))), '[03:04:07.006] later')
})

test('no timestamps while a full-screen program draws', () => {
    const f = new RxFormatter('text', true)
    assert.equal(text(f.feed(bytes('a\nb'), T, true)), 'a\nb')
})

test('hex rows are 16 bytes with offset and ascii', () => {
    const f = new RxFormatter('hex', false, 16)
    const out = plain(f.feed(bytes('Hello, serial!\r\n'), T))
    assert.equal(out, '\r00000000  48 65 6c 6c 6f 2c 20 73  65 72 69 61 6c 21 0d 0a  |Hello, serial!..|\r\n')
})

test('a partial hex row is redrawn in place as bytes arrive', () => {
    const f = new RxFormatter('hex', false, 4)
    const a = plain(f.feed(Uint8Array.from([1, 2]), T))
    assert.equal(a, '\r00000000  01 02        |..  |')
    const b = plain(f.feed(Uint8Array.from([3, 4, 5]), T))
    assert.equal(b, '\r00000000  01 02 03 04  |....|\r\n\r00000004  05           |.   |')
})

test('hex rows carry the timestamp of their first byte', () => {
    const f = new RxFormatter('hex', true, 4)
    f.feed(Uint8Array.from([0x41]), T)
    const out = plain(f.feed(Uint8Array.from([0x42, 0x43, 0x44]), T + 500))
    assert.ok(out.startsWith('\r[03:04:05.006] 00000000  41 42 43 44'), out)
})

test('rows fit the terminal width', () => {
    assert.equal(rowWidth(16, false), plain(hexRow(0, [], 16, null)).length)
    assert.equal(rowWidth(8, true), plain(hexRow(0, [], 8, T)).length)
    assert.equal(bytesPerRow(120, true), 16)
    assert.equal(bytesPerRow(80, true), 8)
    assert.equal(bytesPerRow(40, true), 4)
})

test('history replays into a new formatter and drops the oldest data', () => {
    const h = new RxHistory(6)
    h.push(bytes('abc'), T)
    h.push(bytes('def'), T)
    h.push(bytes('gh'), T)
    const out = h.replay(new RxFormatter('text', false)).map(text).join('')
    assert.equal(out, 'defgh')
})

test('parseHex accepts the usual spellings', () => {
    for (const s of ['AA 55 01 ff', 'AA5501FF', '0xAA,0x55, 0x01 ,0xff', 'aa:55:1:ff']) {
        assert.deepEqual([...parseHex(s)], [0xaa, 0x55, 0x01, 0xff], s)
    }
})

test('parseHex rejects bad input', () => {
    assert.throws(() => parseHex('AA ZZ'), /not hex: "ZZ"/)
    assert.throws(() => parseHex('ABC'), /odd number/)
    assert.throws(() => parseHex('   '), /nothing to send/)
})
