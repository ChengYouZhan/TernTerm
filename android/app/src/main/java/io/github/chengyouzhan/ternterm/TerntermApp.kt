package io.github.chengyouzhan.ternterm

import android.app.Application
import android.content.Intent
import android.net.Uri
import android.os.Handler
import android.os.Looper
import io.github.chengyouzhan.ternterm.core.mobile.Core
import io.github.chengyouzhan.ternterm.core.mobile.Host
import io.github.chengyouzhan.ternterm.core.mobile.Mobile

/**
 * Owns the Go core. It lives as long as the process, not the activity: Android
 * may destroy the activity while SSH sessions are open.
 *
 * Go calls the [Host] methods from its own threads.
 */
class TerntermApp : Application(), Host {
    lateinit var core: Core
        private set

    /** The current page, if any. Without one, events are dropped; a new page asks for the state. */
    @Volatile
    var bridge: WebBridge? = null

    private val main = Handler(Looper.getMainLooper())
    private val vault = KeystoreSealer()

    override fun onCreate() {
        super.onCreate()
        core = Mobile.start(filesDir.path, this)
    }

    override fun emit(name: String, payload: String) {
        bridge?.event(name, payload)
    }

    override fun openURL(url: String) {
        val uri = Uri.parse(url)
        require(uri.scheme == "https") { "only https pages can be opened" }
        startActivity(Intent(Intent.ACTION_VIEW, uri).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    }

    override fun setActive(n: Long) {
        main.post { SessionService.update(this, n.toInt()) }
    }

    override fun seal(plain: ByteArray): ByteArray = vault.seal(plain)

    override fun open(sealed: ByteArray): ByteArray = vault.open(sealed)
}
