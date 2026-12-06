package com.nexxrt.hypercord

import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import androidx.core.app.NotificationCompat

/**
 * Foreground Service presenting a Full-Screen Intent incoming call notification
 * so HyperCord rings reliably even while backgrounded or on the lock screen.
 */
class CallNotificationService : Service() {
    companion object {
        const val ACTION_START_CALL = "com.nexxrt.hypercord.ACTION_START_CALL"
        const val ACTION_DISMISS_CALL = "com.nexxrt.hypercord.ACTION_DISMISS_CALL"
        const val EXTRA_TITLE = "extra_title"
        const val EXTRA_BODY = "extra_body"
        private const val NOTIFICATION_ID = 9401
        private const val AUTO_STOP_MS = 40_000L

        fun startIncomingCall(context: Context, title: String, body: String) {
            val intent = Intent(context, CallNotificationService::class.java).apply {
                action = ACTION_START_CALL
                putExtra(EXTRA_TITLE, title)
                putExtra(EXTRA_BODY, body)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        fun dismiss(context: Context) {
            val intent = Intent(context, CallNotificationService::class.java).apply {
                action = ACTION_DISMISS_CALL
            }
            runCatching { context.startService(intent) }
        }
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val autoStopRunnable = Runnable { stopSelf() }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_DISMISS_CALL) {
            mainHandler.removeCallbacks(autoStopRunnable)
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }

        NotificationHelper.ensureChannels(this)
        val title = intent?.getStringExtra(EXTRA_TITLE) ?: "Входящий звонок HyperCord"
        val body = intent?.getStringExtra(EXTRA_BODY) ?: "Нажмите, чтобы ответить"

        val answerIntent = Intent(this, MainActivity::class.java).apply {
            this.flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra("hc_incoming_call", true)
        }
        val fullScreenPi = PendingIntent.getActivity(
            this,
            9402,
            answerIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )

        val rejectIntent = Intent(this, CallNotificationService::class.java).apply {
            action = ACTION_DISMISS_CALL
        }
        val rejectPi = PendingIntent.getService(
            this,
            9403,
            rejectIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )

        val notif = NotificationCompat.Builder(this, NotificationHelper.CHANNEL_CALLS)
            .setSmallIcon(R.drawable.ic_launcher_fg)
            .setContentTitle(title)
            .setContentText(body)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setOngoing(true)
            .setAutoCancel(true)
            .setFullScreenIntent(fullScreenPi, true)
            .setContentIntent(fullScreenPi)
            .addAction(R.drawable.ic_call_accept, "Открыть", fullScreenPi)
            .addAction(R.drawable.ic_call_reject, "Сбросить", rejectPi)
            .build()

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIFICATION_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SHORT_SERVICE)
        } else {
            startForeground(NOTIFICATION_ID, notif)
        }

        mainHandler.removeCallbacks(autoStopRunnable)
        mainHandler.postDelayed(autoStopRunnable, AUTO_STOP_MS)
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(autoStopRunnable)
        super.onDestroy()
    }
}
