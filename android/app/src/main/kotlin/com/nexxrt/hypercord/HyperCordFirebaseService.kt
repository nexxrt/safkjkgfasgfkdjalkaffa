package com.nexxrt.hypercord

import android.content.Context
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage

class HyperCordFirebaseService : FirebaseMessagingService() {
    companion object {
        const val PREFS = "hypercord_push_prefs"
        const val KEY_FCM_TOKEN = "fcm_token"
        const val KEY_INSTALLATION_ID = "firebase_installation_id"
        const val KEY_CALL_NOTIFY_MODE = "call_notify_mode"
        const val KEY_SERVER_URL = "server_url"
    }

    override fun onNewToken(token: String) {
        super.onNewToken(token)
        getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit()
            .putString(KEY_FCM_TOKEN, token)
            .apply()
    }

    override fun onMessageReceived(message: RemoteMessage) {
        super.onMessageReceived(message)
        if (MainActivity.isScreenVisible) return

        val data = message.data
        val kind = PushMessagePolicy.kind(data)
        val prefs = getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val callMode = prefs.getString(KEY_CALL_NOTIFY_MODE, "always") ?: "always"
        if (!PushMessagePolicy.shouldDisplay(MainActivity.isScreenVisible, kind, callMode)) {
            return
        }

        val title = PushMessagePolicy.title(data, message.notification?.title)
        val body = PushMessagePolicy.body(data, message.notification?.body)
        if (kind == "call") {
            val started = runCatching {
                CallNotificationService.startIncomingCall(this, title, body)
                true
            }.getOrDefault(false)
            if (started) return
        }
        NotificationHelper.showPush(this, title, body, kind)
    }
}
