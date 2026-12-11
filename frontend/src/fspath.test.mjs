import test from 'node:test'
import assert from 'node:assert/strict'
import {baseName, joinPath, parentPath} from './fspath.ts'

test('parentPath handles POSIX paths', () => {
    assert.equal(parentPath('/'), '/')
    assert.equal(parentPath('/home'), '/')
    assert.equal(parentPath('/home/me'), '/home')
    assert.equal(parentPath('/home/me/'), '/home')
})

test('parentPath handles Windows paths and drive roots', () => {
    assert.equal(parentPath('C:\\Users\\rd'), 'C:\\Users')
    assert.equal(parentPath('C:\\Users\\rd\\'), 'C:\\Users')
    assert.equal(parentPath('C:\\Users'), 'C:\\')
    assert.equal(parentPath('C:\\'), '')
    assert.equal(parentPath('C:'), '')
    assert.equal(parentPath(''), '')
})

test('joinPath uses the matching separator', () => {
    assert.equal(joinPath('/', 'etc'), '/etc')
    assert.equal(joinPath('/home/me', 'notes.txt'), '/home/me/notes.txt')
    assert.equal(joinPath('C:\\', 'Users'), 'C:\\Users')
    assert.equal(joinPath('C:\\Users\\rd', 'notes.txt'), 'C:\\Users\\rd\\notes.txt')
})

test('baseName extracts filename on both POSIX and Windows', () => {
    assert.equal(baseName('/etc/nginx/nginx.conf'), 'nginx.conf')
    assert.equal(baseName('C:\\Users\\rd\\file.txt'), 'file.txt')
    assert.equal(baseName('C:\\Users\\rd\\'), 'rd')
})
