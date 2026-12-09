import test from 'node:test'
import assert from 'node:assert/strict'
import {placeMenu} from './menuPlace.ts'

test('a menu with room opens at the click point', () => {
    assert.deepEqual(placeMenu(100, 100, 150, 200, 1200, 800), {left: 100, top: 100})
})

test('near the bottom it opens upward (the clipped-menu bug)', () => {
    // Right-click on the terminal's last row: 780 + 200 would leave the window.
    assert.deepEqual(placeMenu(640, 780, 150, 200, 1200, 800), {left: 640, top: 580})
})

test('near the right edge it opens to the left', () => {
    assert.deepEqual(placeMenu(1150, 100, 150, 100, 1200, 800), {left: 1000, top: 100})
})

test('a menu taller than the space either way is clamped inside', () => {
    assert.deepEqual(placeMenu(10, 100, 150, 300, 1200, 320), {left: 10, top: 16})
})
