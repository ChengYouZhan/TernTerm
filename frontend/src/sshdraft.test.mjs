import test from 'node:test'
import assert from 'node:assert/strict'
import {CLOUDFLARE_PROXY_CMD, isEmptyForm, proxyModeOf} from './sshdraft.ts'

test('an untouched form is empty', () => {
    assert.ok(isEmptyForm({}))
    assert.ok(isEmptyForm({name: '', host: '  ', port: 22, user: '', forwards: []}))
})

test('any typed field makes the form worth keeping', () => {
    assert.ok(!isEmptyForm({host: 'ssh.example.com'}))
    assert.ok(!isEmptyForm({user: 'pi'}))
    assert.ok(!isEmptyForm({name: 'my pi'}))
    assert.ok(!isEmptyForm({port: 2222}))
    assert.ok(!isEmptyForm({keyPath: '~/.ssh/id_ed25519'}))
    assert.ok(!isEmptyForm({proxyCommand: CLOUDFLARE_PROXY_CMD}))
    assert.ok(!isEmptyForm({forwards: [{bindPort: 8080}]}))
})

test('proxy command maps back to the dropdown', () => {
    assert.equal(proxyModeOf(''), 'none')
    assert.equal(proxyModeOf(undefined), 'none')
    assert.equal(proxyModeOf(CLOUDFLARE_PROXY_CMD), 'cloudflare')
    assert.equal(proxyModeOf('ssh -W %h:%p jumpbox'), 'custom')
})
