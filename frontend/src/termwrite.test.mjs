import test from 'node:test'
import assert from 'node:assert/strict'
import {orderedWriter} from './termwrite.ts'

const sleep = ms => new Promise(r => setTimeout(r, ms))

// A backend like Wails': each call finishes after its own random delay, so
// sending calls concurrently would deliver them out of order.
function fakeBackend() {
    const got = []
    let inFlight = 0, maxInFlight = 0
    const send = async d => {
        inFlight++
        maxInFlight = Math.max(maxInFlight, inFlight)
        await sleep(Math.random() * 5)
        got.push(d)
        inFlight--
    }
    return {send, got, max: () => maxInFlight}
}

// Regression: keystrokes typed quickly reached the shell scrambled.
test('fast keystrokes arrive in order', async () => {
    const b = fakeBackend()
    const write = orderedWriter(b.send)
    const typed = 'ls -l\rcat app/config.yaml\r'
    for (const ch of typed) write(ch)
    await sleep(100)
    assert.equal(b.got.join(''), typed)
    assert.equal(b.max(), 1)
})

test('keystrokes typed during a write are sent together', async () => {
    const b = fakeBackend()
    const write = orderedWriter(b.send)
    for (const ch of 'abcdef') write(ch)
    await sleep(50)
    assert.ok(b.got.length < 6, `expected coalesced writes, got ${b.got.length}`)
    assert.equal(b.got.join(''), 'abcdef')
})

test('a failed write does not block later input', async () => {
    const got = []
    let first = true
    const write = orderedWriter(async d => {
        if (first) { first = false; throw new Error('session closed') }
        got.push(d)
    })
    write('a')
    await sleep(5)
    write('b')
    await sleep(5)
    assert.deepEqual(got, ['b'])
})
