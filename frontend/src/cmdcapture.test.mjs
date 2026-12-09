import test from 'node:test'
import assert from 'node:assert/strict'
import {abandonsLine, cleanCommand, stripPrompt} from './cmdcapture.ts'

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
