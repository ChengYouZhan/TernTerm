import test from 'node:test'
import assert from 'node:assert/strict'
import {permissionDenied, withSudo} from './sudoflow.ts'

const server = (password) => async (pw) => {
    if (pw === '') throw new Error('sudo: password required')
    if (pw !== password) throw new Error('sudo: wrong password')
    return 'ok'
}

test('asks for the password, retries after a wrong one', async () => {
    const asked = []
    const answers = ['nope', 'right']
    const r = await withSudo('', server('right'), async reason => { asked.push(reason); return answers.shift() })
    assert.deepEqual(r, {value: 'ok', password: 'right'})
    assert.deepEqual(asked, ['required', 'wrong'])
})

test('a known password is used without asking', async () => {
    const r = await withSudo('right', server('right'), async () => assert.fail('asked'))
    assert.equal(r.value, 'ok')
})

test('cancel returns null, other errors are thrown', async () => {
    assert.equal(await withSudo('', server('x'), async () => null), null)
    await assert.rejects(withSudo('', async () => { throw new Error('no such file') }, async () => 'x'), /no such file/)
})

test('permission errors from the plain save are recognised', () => {
    assert.ok(permissionDenied('permission denied: /etc/hosts'))
    assert.ok(!permissionDenied('conflict: the file changed'))
})
