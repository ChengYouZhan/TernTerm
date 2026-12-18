import test from 'node:test'
import assert from 'node:assert/strict'
import {comboItems} from './comboFilter.ts'

const models = ['gpt-oss-20b', 'qwen3.5-35b-a3b']

test('opening the menu on a filled field lists every option (the datalist bug)', () => {
    assert.deepEqual(comboItems(models, 'gpt-oss-20b', false), models)
})

test('typing narrows the list, ignoring case', () => {
    assert.deepEqual(comboItems(models, 'QWEN', true), ['qwen3.5-35b-a3b'])
})

test('an empty query shows everything even while filtering', () => {
    assert.deepEqual(comboItems(models, '  ', true), models)
})

test('no match gives an empty list', () => {
    assert.deepEqual(comboItems(models, 'llama', true), [])
})
