// Run with: cd frontend; npm test   (node's built-in test runner)
import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'

const ctx = {}
vm.runInNewContext(readFileSync(new URL('./thinking.js', import.meta.url), 'utf8'), ctx)
// JSON round-trip: objects made inside the vm have another Object prototype,
// which deepStrictEqual would reject.
const split = (s, opts) => JSON.parse(JSON.stringify(ctx.splitThinking(s, opts)))

test('tagged thinking', () => {
  assert.deepEqual(split('<think>plan</think>\nanswer'), {thinking: 'plan', body: 'answer', thinkingOpen: false})
  assert.deepEqual(split('<think>still', {streaming: true}), {thinking: 'still', body: '', thinkingOpen: true})
})

// Regression: Qwen-style templates put "<think>" in the prompt, so the reply
// had only "</think>" and the whole reasoning was shown as the answer.
test('closing tag without an opening one', () => {
  const r = split('Thinking Process:\n1. use free -h\n</think>\n\nRun `free -h`.')
  assert.equal(r.thinking, 'Thinking Process:\n1. use free -h')
  assert.equal(r.body, 'Run `free -h`.')
  assert.equal(r.thinkingOpen, false)
})

test('untagged thinking header while streaming', () => {
  const r = split('Thinking Process:\n1. Analyze the request', {streaming: true})
  assert.equal(r.body, '')
  assert.equal(r.thinkingOpen, true)
  assert.match(r.thinking, /Analyze the request/)
})

test('untagged header in a finished reply stays visible', () => {
  const r = split('Thinking: this is the answer')
  assert.equal(r.body, 'Thinking: this is the answer')
  assert.equal(r.thinking, '')
})

test('plain answers are untouched', () => {
  assert.deepEqual(split('df -h shows disk usage', {streaming: true}),
    {thinking: '', body: 'df -h shows disk usage', thinkingOpen: false})
})
