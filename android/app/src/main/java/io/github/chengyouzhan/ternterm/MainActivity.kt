package io.github.chengyouzhan.ternterm

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.addCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.webkit.WebViewAssetLoader
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException

/** Shows the UI (frontend/mobile.html, packed into assets/www) in a WebView. */
class MainActivity : ComponentActivity() {
    private val app get() = application as TerntermApp
    private var web: TerminalWebView? = null
    private lateinit var bridge: WebBridge
    private var picked: ((Uri?) -> Unit)? = null

    private val picker = registerForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        picked?.invoke(uri)
        picked = null
    }
    private val askPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val color = getColor(R.color.background)
        enableEdgeToEdge(SystemBarStyle.dark(color), SystemBarStyle.dark(color))
        bridge = WebBridge(app, ::native)
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            setContentView(TextView(this).apply {
                setText(R.string.webview_too_old)
                setPadding(64, 256, 64, 64)
            })
            return
        }
        val root = FrameLayout(this)
        setContentView(root)
        // Keep the page clear of the system bars and the keyboard.
        ViewCompat.setOnApplyWindowInsetsListener(root) { v, insets ->
            val i = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime(),
            )
            v.setPadding(i.left, i.top, i.right, i.bottom)
            WindowInsetsCompat.CONSUMED
        }
        web = createWebView().also { root.addView(it, FrameLayout.LayoutParams(MATCH_PARENT, MATCH_PARENT)) }
        app.bridge = bridge
        onBackPressedDispatcher.addCallback(this) { bridge.event("app:back", "null") }
        web?.loadUrl("$ORIGIN/www/mobile.html")
    }

    override fun onDestroy() {
        // A new activity may already have replaced it.
        if (app.bridge === bridge) app.bridge = null
        bridge.close()
        web?.destroy()
        super.onDestroy()
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createWebView(): TerminalWebView {
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        val view = TerminalWebView(
            this,
            onText = { bridge.event("input:text", JSONObject.quote(it)) },
            onComposing = { bridge.event("input:composing", JSONObject.quote(it)) },
            onPaste = { bridge.event("input:paste", "null") }, // the page reads the clipboard
        )
        view.setBackgroundColor(getColor(R.color.background))
        view.settings.apply {
            javaScriptEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            textZoom = 100 // the terminal has its own font size
        }
        val assets = WebViewAssetLoader.Builder()
            .addPathHandler("/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()
        view.webViewClient = object : WebViewClient() {
            override fun shouldInterceptRequest(v: WebView, r: WebResourceRequest): WebResourceResponse? =
                assets.shouldInterceptRequest(r.url)

            // This view shows the app's own page and nothing else.
            override fun shouldOverrideUrlLoading(v: WebView, r: WebResourceRequest) = true

            // The sessions live in the app, not in the page: start a new page.
            override fun onRenderProcessGone(v: WebView, detail: RenderProcessGoneDetail): Boolean {
                recreate()
                return true
            }
        }
        view.webChromeClient = WebChromeClient() // confirm() dialogs
        WebViewCompat.addWebMessageListener(view, "TerntermNative", setOf(ORIGIN)) { _, message, _, isMainFrame, from ->
            val data = message.data
            if (isMainFrame && data != null) bridge.receive(data, from)
        }
        return view
    }

    /** Methods called "native.…" in api.ts; runs on the main thread. */
    private fun native(method: String, args: JSONArray, reply: (String) -> Unit) {
        val clipboard = getSystemService(ClipboardManager::class.java)
        when (method) {
            "pickBackup" -> pickFile("ImportBackup", 5_000_000, reply)
            "pickKey" -> pickFile("ImportKey", 100_000, reply)
            "clipboardRead" -> {
                val text = clipboard.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(this)
                reply(WebBridge.result(text?.toString().orEmpty()))
            }
            "clipboardWrite" -> {
                clipboard.setPrimaryClip(ClipData.newPlainText("Ternterm", args.getString(0)))
                reply(WebBridge.result(null))
            }
            "openURL" -> {
                app.openURL(args.getString(0))
                reply(WebBridge.result(null))
            }
            "minimize" -> {
                moveTaskToBack(true)
                reply(WebBridge.result(null))
            }
            "inputMode" -> {
                web?.inputMode = args.getString(0)
                // By now there is a session, so the reason for the notification is clear.
                if (Build.VERSION.SDK_INT >= 33 && !askedPermission) {
                    askedPermission = true
                    askPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
                reply(WebBridge.result(null))
            }
            else -> throw IllegalArgumentException("unknown method native.$method")
        }
    }

    /** Lets the user pick a text file and hands its contents to the core. */
    private fun pickFile(coreMethod: String, maxBytes: Int, reply: (String) -> Unit) {
        picked?.invoke(null)
        picked = { uri ->
            if (uri == null) {
                reply(WebBridge.result(null))
            } else {
                bridge.background(reply) {
                    val bytes = contentResolver.openInputStream(uri)?.use { input ->
                        val buf = java.io.ByteArrayOutputStream()
                        val chunk = ByteArray(16 * 1024)
                        while (true) {
                            val n = input.read(chunk)
                            if (n < 0) break
                            buf.write(chunk, 0, n)
                            if (buf.size() > maxBytes) throw IOException("the file is too large")
                        }
                        buf.toByteArray()
                    } ?: throw IOException("the file can't be read")
                    app.core.call(coreMethod, JSONArray().put(String(bytes, Charsets.UTF_8)).toString())
                }
            }
        }
        // Keys have no file type of their own, so any file can be picked.
        picker.launch(arrayOf("*/*"))
    }

    private companion object {
        const val ORIGIN = "https://appassets.androidplatform.net"
        var askedPermission = false
    }
}
