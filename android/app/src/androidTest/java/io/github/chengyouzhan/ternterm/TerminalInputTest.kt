package io.github.chengyouzhan.ternterm

import android.view.KeyEvent
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith

/** What a keyboard sends, played against the terminal's input connection. Needs an emulator. */
@RunWith(AndroidJUnit4::class)
class TerminalInputTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val typed = StringBuilder()
    private var pastes = 0

    private fun input(mode: String, act: (TerminalWebView, TerminalWebView.TerminalInput) -> Unit) =
        instrumentation.runOnMainSync {
            val view = TerminalWebView(instrumentation.targetContext, { typed.append(it) }, {}, { pastes++ })
            view.inputMode = mode
            act(view, view.TerminalInput(mode))
            view.destroy()
        }

    @Test
    fun pasteCommandPastes() {
        for (mode in listOf("latin", "ime")) input(mode) { _, c ->
            assertTrue(c.performContextMenuAction(android.R.id.paste))
            assertTrue(c.performContextMenuAction(android.R.id.pasteAsPlainText))
        }
        assertEquals(4, pastes)
        assertEquals("", typed.toString())
    }

    @Test
    fun pasteKeyPastesOnce() {
        input("latin") { _, c ->
            c.sendKeyEvent(KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_PASTE))
            c.sendKeyEvent(KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_PASTE))
        }
        assertEquals(1, pastes)
    }

    @Test
    fun nothingIsPastedAfterTheFocusMovedOn() {
        input("latin") { view, c ->
            view.inputMode = "off"
            c.performContextMenuAction(android.R.id.paste)
        }
        assertEquals(0, pastes)
    }

    @Test
    fun clipboardTextArrivesUnchanged() {
        input("latin") { _, c -> c.commitText("echo one\necho two", 1) }
        assertEquals("echo one\necho two", typed.toString())
    }
}
