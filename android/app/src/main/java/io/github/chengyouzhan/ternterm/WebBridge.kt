package io.github.chengyouzhan.ternterm

import android.os.Handler
import android.os.Looper
import androidx.webkit.JavaScriptReplyProxy
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.Executors
import java.util.concurrent.Semaphore
import java.util.concurrent.TimeUnit

/** Kotlin side of frontend/src/mobile/api.ts. */
class WebBridge(
    private val app: TerntermApp,
    private val native: (method: String, args: JSONArray, reply: (String) -> Unit) -> Unit,
) {
    private val main = Handler(Looper.getMainLooper())

    // Connecting blocks its thread, so calls can't share one. The page
    // itself sends the next write only after the previous one returned.
    private val calls = Executors.newCachedThreadPool()

    // Bounds the events waiting for the main thread: a session that prints
    // without end is slowed down instead of filling the memory.
    private val room = Semaphore(MAX_WAITING)

    private var page: JavaScriptReplyProxy? = null

    /** A message from the page (main thread). */
    fun receive(message: String, from: JavaScriptReplyProxy) {
        page = from
        val m = JSONObject(message)
        val id = m.getLong("id")
        val method = m.getString("method")
        val args = m.getJSONArray("args")
        val reply = { json: String -> post("""{"id":$id,"reply":$json}""") }
        if (method.startsWith("native.")) {
            try {
                native(method.removePrefix("native."), args, reply)
            } catch (e: Exception) {
                reply(error(e))
            }
        } else {
            calls.execute { reply(app.core.call(method, args.toString())) }
        }
    }

    /** Runs [work] off the main thread; it returns a reply. */
    fun background(reply: (String) -> Unit, work: () -> String) {
        calls.execute {
            reply(try { work() } catch (e: Exception) { error(e) })
        }
    }

    /** Any thread. [payload] is JSON. */
    fun event(name: String, payload: String) {
        val wait = Looper.myLooper() != Looper.getMainLooper()
        // The time limit only matters if the main thread hangs.
        val held = wait && room.tryAcquire(2, TimeUnit.SECONDS)
        main.post {
            if (held) room.release()
            page?.postMessage("""{"event":${JSONObject.quote(name)},"payload":$payload}""")
        }
    }

    private fun post(json: String) {
        main.post { page?.postMessage(json) }
    }

    fun close() {
        page = null
        calls.shutdown()
    }

    companion object {
        private const val MAX_WAITING = 64

        fun result(value: Any?): String = JSONObject().put("result", value ?: JSONObject.NULL).toString()

        fun error(e: Exception): String = JSONObject().put("error", e.message ?: e.toString()).toString()
    }
}
