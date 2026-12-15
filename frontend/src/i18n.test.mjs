import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'

// i18n.tsx imports React, so check its source text instead of importing it.
const src = readFileSync(new URL('./i18n.tsx', import.meta.url), 'utf8')

test('backup texts do not mention the removed triggers and macros', () => {
    const lines = src.split('\n').filter(l => /^\s*'backup\./.test(l))
    assert.ok(lines.length > 0)
    for (const l of lines) assert.doesNotMatch(l, /trigger|macro|觸發器|巨集/i)
})
