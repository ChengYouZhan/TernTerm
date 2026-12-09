import test from 'node:test'
import assert from 'node:assert/strict'
import {saveThenConnect} from './sshsave.ts'

test('saves before connecting', async () => {
    const steps = []
    const r = await saveThenConnect(async () => { steps.push('save') }, async () => { steps.push('connect'); return 'ok' })
    assert.deepEqual(steps, ['save', 'connect'])
    assert.deepEqual(r, {result: 'ok', saveError: ''})
})

test('a failed connection keeps the saved profile', async () => {
    let saved = 0
    await assert.rejects(
        saveThenConnect(async () => { saved++ }, async () => { throw new Error('ssh: handshake failed') }),
        /handshake failed/,
    )
    assert.equal(saved, 1)
})

test('a failed save does not block connecting', async () => {
    const r = await saveThenConnect(async () => { throw new Error('keychain locked') }, async () => 'ok')
    assert.equal(r.result, 'ok')
    assert.match(r.saveError, /keychain locked/)
})

test('both failures are reported together', async () => {
    await assert.rejects(
        saveThenConnect(async () => { throw new Error('keychain locked') }, async () => { throw new Error('no route') }),
        /no route.*saving the session also failed.*keychain locked/,
    )
})

test('no save callback: just connects', async () => {
    const r = await saveThenConnect(null, async () => 42)
    assert.deepEqual(r, {result: 42, saveError: ''})
})

test('retries update the profile the first attempt created', async () => {
    // Mirrors SSHDialog: the id from the first save is reused by later ones.
    const store = new Map()
    let savedId = ''
    const save = async () => {
        const id = savedId || `p${store.size + 1}`
        store.set(id, {})
        savedId = id
    }
    const fail = async () => { throw new Error('auth failed') }
    await assert.rejects(saveThenConnect(save, fail))
    await assert.rejects(saveThenConnect(save, fail))
    await saveThenConnect(save, async () => 'ok')
    assert.equal(store.size, 1)
})
