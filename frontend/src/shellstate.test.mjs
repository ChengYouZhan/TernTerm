import test from 'node:test'
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {CWD_PROBE, PWSH_CWD_PROBE, cdCommand, cwdProbe, formatDroppedPaths, parseOsc7, sameHost, shQuote, shellFlavor} from './shellstate.ts'

test('parseOsc7 reads host and path', () => {
    assert.deepEqual(parseOsc7('file://box/home/me'), {host: 'box', path: '/home/me'})
    assert.deepEqual(parseOsc7('file:///tmp'), {host: '', path: '/tmp'})
    assert.deepEqual(parseOsc7('file://box/my%20dir/%E4%B8%AD'), {host: 'box', path: '/my dir/中'})
    assert.deepEqual(parseOsc7('file://box/100%'), {host: 'box', path: '/100%'})
    assert.deepEqual(parseOsc7('file://MYPC/C:/Users/rd'), {host: 'MYPC', path: 'C:\\Users\\rd'})
    assert.deepEqual(parseOsc7('file://MYPC/C:/'), {host: 'MYPC', path: 'C:\\'})
    assert.equal(parseOsc7('http://x/y'), null)
})

test('cdCommand quotes any folder name', () => {
    assert.equal(shQuote("it's"), `'it'\\''s'`)
    assert.equal(cdCommand('/a b/$x'), "\x05\x15 cd -- '/a b/$x'\r")
    assert.equal(cdCommand("C:\\Users\\o'brien", 'pwsh'), "\x1b Set-Location -LiteralPath 'C:\\Users\\o''brien'\r")
    assert.equal(cdCommand('C:\\Users\\rd', 'cmd'), '\x1b cd /d "C:\\Users\\rd"\r')
})

test('shellFlavor detects PowerShell, cmd, and POSIX', () => {
    assert.equal(shellFlavor('pwsh.exe'), 'pwsh')
    assert.equal(shellFlavor('powershell.exe'), 'pwsh')
    assert.equal(shellFlavor('cmd.exe'), 'cmd')
    assert.equal(shellFlavor('bash'), 'posix')
    assert.equal(cwdProbe('pwsh'), PWSH_CWD_PROBE)
    assert.equal(cwdProbe('posix'), CWD_PROBE)
})

test('sameHost compares short names', () => {
    assert.ok(sameHost('Box', 'box.lan'))
    assert.ok(!sameHost('box', 'other'))
    assert.ok(sameHost('', 'box'))
})

// Run the quoting and the probe through a real POSIX shell when there is
// one (Linux CI, Git Bash); skipped elsewhere.
function sh(script) {
    try {
        return execFileSync('sh', ['-c', script], {encoding: 'utf8'})
    } catch (e) {
        if (e.code === 'ENOENT') return null
        throw e
    }
}

test('the quoted path survives a real shell', t => {
    const name = `/tmp/it's a "dir" $HOME \`x\``
    const out = sh(`printf %s ${shQuote(name)}`)
    if (out === null) return t.skip('no sh')
    assert.equal(out, name)
})

test('the probe prints an OSC 7 for the current folder', t => {
    const cmd = CWD_PROBE.slice(2, -1) // drop Ctrl+E/Ctrl+U and the Enter
    const out = sh(`cd / && ${cmd}`)
    if (out === null) return t.skip('no sh')
    const m = /^\x1b\]7;(.*)\x07$/.exec(out)
    assert.ok(m, JSON.stringify(out))
    const cwd = parseOsc7(m[1])
    assert.equal(cwd.path, '/')
    assert.ok(cwd.host.length > 0)
})

test('formatDroppedPaths quotes paths with spaces or special chars per shell', () => {
    assert.equal(formatDroppedPaths(['/etc/hosts'], 'posix'), '/etc/hosts')
    assert.equal(formatDroppedPaths(['/tmp/my file.txt', "/tmp/a'b.log"], 'posix'), `'/tmp/my file.txt' '/tmp/a'\\''b.log'`)
    assert.equal(formatDroppedPaths(['C:\\Users\\rd\\a.txt'], 'pwsh'), 'C:\\Users\\rd\\a.txt')
    assert.equal(formatDroppedPaths(["C:\\Program Files\\a'b.txt"], 'pwsh'), `'C:\\Program Files\\a''b.txt'`)
    assert.equal(formatDroppedPaths(['C:\\Program Files\\a.txt'], 'cmd'), '"C:\\Program Files\\a.txt"')
})
