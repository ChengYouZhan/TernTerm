// Guards CSS that xterm's FitAddon depends on.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'

const css = readFileSync(new URL('./App.css', import.meta.url), 'utf8')

function rule(selector) {
    const m = new RegExp(`(^|\\n)${selector.replace('.', '\\.')}\\s*\\{([^}]*)\\}`).exec(css)
    assert.ok(m, `no ${selector} rule`)
    return m[2]
}

test('.term-host is content-box so the last terminal row is not cut off', () => {
    // FitAddon reads the parent's computed height/width; with the global
    // border-box they include the padding and it fits one row too many.
    const r = rule('.term-host')
    assert.match(r, /padding:/)
    assert.match(r, /box-sizing:\s*content-box/)
})
