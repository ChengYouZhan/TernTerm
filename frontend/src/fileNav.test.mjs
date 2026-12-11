import test from 'node:test'
import assert from 'node:assert/strict'
import {canGoBack, canGoForward, emptyHistory, goBack, goForward, pushHistory} from './fileNav.ts'

test('pushHistory, goBack, goForward basic flow', () => {
    let h = emptyHistory()
    assert.equal(canGoBack(h), false)
    assert.equal(canGoForward(h), false)

    h = pushHistory(h, '/home')
    h = pushHistory(h, '/home') // duplicate ignored
    assert.equal(h.items.length, 1)

    h = pushHistory(h, '/etc')
    h = pushHistory(h, '/var')
    assert.equal(canGoBack(h), true)
    assert.equal(canGoForward(h), false)

    let r = goBack(h)
    assert.equal(r.dir, '/etc')
    h = r.next
    assert.equal(canGoForward(h), true)

    r = goBack(h)
    assert.equal(r.dir, '/home')
    h = r.next
    assert.equal(canGoBack(h), false)

    r = goForward(h)
    assert.equal(r.dir, '/etc')
    h = r.next

    // Pushing after going back truncates forward branch.
    h = pushHistory(h, '/tmp')
    assert.deepEqual(h.items, ['/home', '/etc', '/tmp'])
    assert.equal(canGoForward(h), false)
})

test('pushHistory respects max limit', () => {
    let h = emptyHistory()
    for (let i = 0; i < 10; i++) h = pushHistory(h, `/d${i}`, 5)
    assert.deepEqual(h.items, ['/d5', '/d6', '/d7', '/d8', '/d9'])
    assert.equal(h.idx, 4)
})
