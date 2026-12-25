package io.github.chengyouzhan.ternterm

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat

/**
 * Keeps the process running while there are connections (or a Cloudflare login
 * is waiting for the browser); Android would otherwise freeze it in the background.
 */
class SessionService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        running = this
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (count == 0) { // everything ended before the service came up
            stopSelf()
            return START_NOT_STICKY
        }
        val type = if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else 0
        try {
            ServiceCompat.startForeground(this, NOTIFICATION, notification(), type)
        } catch (e: RuntimeException) { // not allowed right now: the sessions still work in the foreground
            Log.w("Ternterm", "can't keep sessions in the background", e)
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        running = null
        super.onDestroy()
    }

    private fun notification(): Notification {
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.channel_sessions), NotificationManager.IMPORTANCE_LOW),
        )
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_prompt)
            .setContentTitle(resources.getQuantityString(R.plurals.sessions_open, count, count))
            .setContentIntent(open)
            .setOngoing(true)
            .build()
    }

    companion object {
        private const val CHANNEL = "sessions"
        private const val NOTIFICATION = 1
        private var count = 0
        private var running: SessionService? = null

        /** Main thread only. */
        fun update(context: Context, n: Int) {
            count = n
            val intent = Intent(context, SessionService::class.java)
            val service = running
            when {
                n == 0 -> context.stopService(intent)
                service != null -> service.getSystemService(NotificationManager::class.java)
                    .notify(NOTIFICATION, service.notification())
                // startService, not startForegroundService: connections start with the app in
                // front, and the latter crashes the app if the service is stopped right away.
                else -> try {
                    context.startService(intent)
                } catch (e: IllegalStateException) {
                    Log.w("Ternterm", "can't keep sessions in the background", e)
                }
            }
        }
    }
}
