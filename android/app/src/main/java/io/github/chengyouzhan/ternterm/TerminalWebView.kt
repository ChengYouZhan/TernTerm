package io.github.chengyouzhan.ternterm

import android.annotation.SuppressLint
import android.content.Context
import android.text.InputType
import android.view.KeyEvent
import android.view.inputmethod.BaseInputConnection
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputMethodManager
import android.webkit.WebView

/**
 * A WebView that takes over the keyboard while a terminal has the focus.
 *
 * Android keyboards edit a text field: they hold back words, replace text and
 * don't report keys. A terminal needs the opposite, and patching that up in
 * JavaScript is unreliable, so finished text is passed to the page directly.
 */
@SuppressLint("ViewConstructor")
class TerminalWebView(
    context: Context,
    private val onText: (String) -> Unit,
    private val onComposing: (String) -> Unit,
    private val onPaste: () -> Unit,
) : WebView(context) {
    /** "off": normal text fields. "latin": every key at once. "ime": input methods such as Zhuyin. */
    var inputMode = "off"
        set(value) {
            if (field == value) return
            field = value
            context.getSystemService(InputMethodManager::class.java).restartInput(this)
        }

    override fun onCreateInputConnection(outAttrs: EditorInfo): InputConnection? {
        val normal = super.onCreateInputConnection(outAttrs)
        val mode = inputMode
        if (mode == "off" || normal == null) return normal
        // Keyboards don't predict words in a visible password field, so each
        // key arrives at once. They also only offer Latin letters there.
        outAttrs.inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS or
            if (mode == "latin") InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD else InputType.TYPE_TEXT_FLAG_MULTI_LINE
        outAttrs.imeOptions = EditorInfo.IME_ACTION_NONE or EditorInfo.IME_FLAG_NO_EXTRACT_UI or
            EditorInfo.IME_FLAG_NO_FULLSCREEN or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        outAttrs.initialSelStart = 0
        outAttrs.initialSelEnd = 0
        return TerminalInput(mode)
    }

    internal inner class TerminalInput(private val mode: String) : BaseInputConnection(this, true) {
        // A keyboard may finish its text after the focus has moved on.
        private fun send(s: CharSequence) {
            if (inputMode == mode && s.isNotEmpty()) onText(s.toString())
        }

        private fun reset() {
            editable?.clear()
            onComposing("")
        }

        override fun commitText(text: CharSequence, newCursorPosition: Int): Boolean {
            reset()
            send(text)
            return true
        }

        override fun setComposingText(text: CharSequence, newCursorPosition: Int): Boolean {
            super.setComposingText(text, newCursorPosition)
            if (inputMode == mode) onComposing(text.toString())
            return true
        }

        override fun finishComposingText(): Boolean {
            val rest = editable?.toString().orEmpty()
            super.finishComposingText()
            reset()
            send(rest)
            return true
        }

        override fun deleteSurroundingText(before: Int, after: Int): Boolean {
            send(BACKSPACE.repeat(before) + DELETE.repeat(after))
            return true
        }

        override fun deleteSurroundingTextInCodePoints(before: Int, after: Int) = deleteSurroundingText(before, after)

        override fun performEditorAction(actionCode: Int): Boolean {
            send("\r")
            return true
        }

        // The Paste button of a keyboard. It sends this command instead of the
        // text, and the base class ignores it.
        override fun performContextMenuAction(id: Int): Boolean {
            if (id != android.R.id.paste && id != android.R.id.pasteAsPlainText) return super.performContextMenuAction(id)
            if (inputMode == mode) onPaste()
            return true
        }

        // Same path as text, so "ls" and Enter can't swap places.
        override fun sendKeyEvent(event: KeyEvent): Boolean {
            if (event.keyCode == KeyEvent.KEYCODE_PASTE) {
                return event.action != KeyEvent.ACTION_DOWN || performContextMenuAction(android.R.id.paste)
            }
            val text = when (event.keyCode) {
                KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> "\r"
                KeyEvent.KEYCODE_DEL -> BACKSPACE
                KeyEvent.KEYCODE_FORWARD_DEL -> DELETE
                KeyEvent.KEYCODE_TAB -> "\t"
                else -> if (event.isCtrlPressed || event.isAltPressed || event.unicodeChar <= 0) null
                    else String(Character.toChars(event.unicodeChar))
            } ?: return super.sendKeyEvent(event)
            if (event.action == KeyEvent.ACTION_DOWN) send(text)
            return true
        }
    }

    private companion object {
        const val BACKSPACE = "\u007f"
        const val DELETE = "\u001b[3~"
    }
}
