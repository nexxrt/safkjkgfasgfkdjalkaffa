package com.nexxrt.hypercord

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.DownloadManager
import android.app.PictureInPictureParams
import android.content.Context
import android.graphics.Bitmap
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.util.Rational
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import com.google.firebase.installations.FirebaseInstallations
import com.google.firebase.messaging.FirebaseMessaging
import org.json.JSONObject

class MainActivity : AppCompatActivity() {
    companion object {
        @Volatile
        var isScreenVisible = false
    }

    private lateinit var webView: WebView
    @Volatile
    private var configuredServerUrl: String = AndroidUrlPolicy.DEFAULT_SERVER_URL
    @Volatile
    private var isTrustedAppPage = false
    @Volatile
    private var nativeDownloadToken: String? = null
    @Volatile
    private var inCallActive = false
    @Volatile
    private var pendingSharedText: String? = null
    private var fileUploadCallback: ValueCallback<Array<Uri>>? = null
    private var pendingWebPermission: PermissionRequest? = null

    private val fileChooserLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val cb = fileUploadCallback
        fileUploadCallback = null
        if (cb == null) return@registerForActivityResult
        if (result.resultCode == Activity.RESULT_OK && result.data != null) {
            val data = result.data!!
            val uris = mutableListOf<Uri>()
            data.clipData?.let { clip ->
                for (i in 0 until clip.itemCount) {
                    uris.add(clip.getItemAt(i).uri)
                }
            } ?: data.data?.let { uris.add(it) }
            cb.onReceiveValue(if (uris.isNotEmpty()) uris.toTypedArray() else null)
        } else {
            cb.onReceiveValue(null)
        }
    }

    private val runtimePermsLauncher = registerForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions()
    ) { grantResults ->
        pendingWebPermission?.let { req ->
            pendingWebPermission = null
            if (grantResults.isNotEmpty() && grantResults.values.all { it }) {
                req.grant(req.resources)
            } else {
                req.deny()
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        isScreenVisible = true
        CallNotificationService.dismiss(this)
        NotificationHelper.ensureChannels(this)
        configuredServerUrl = loadConfiguredServerUrl()
        captureShareIntent(intent)
        requestInitialPermissions()
        refreshFcmToken()
        refreshInstallationId()

        webView = WebView(this)
        setContentView(webView)

        val settings = webView.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.databaseEnabled = true
        settings.mediaPlaybackRequiresUserGesture = false
        settings.allowFileAccess = true
        settings.allowContentAccess = true
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        settings.userAgentString = settings.userAgentString + " HyperCordAndroid/2.0"

        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, true)

        webView.addJavascriptInterface(AndroidBridge(), "HyperCordAndroid")

        webView.webViewClient = object : WebViewClient() {
            override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                // JavascriptInterface calls run on a background thread. Keep this state
                // updated on the WebView thread instead of reading WebView.url in the bridge.
                isTrustedAppPage = AndroidUrlPolicy.isTrustedAppPage(url, configuredServerUrl)
                nativeDownloadToken = null
                super.onPageStarted(view, url, favicon)
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                val trusted = AndroidUrlPolicy.isTrustedAppPage(url, configuredServerUrl)
                isTrustedAppPage = trusted
                if (trusted && view != null) {
                    val token = AndroidDownloadPolicy.newCapabilityToken()
                    nativeDownloadToken = token
                    // The random capability exists only in the top-level trusted document.
                    // Cross-origin iframes can see JavascriptInterface methods but cannot
                    // read this top-level property due to the same-origin policy.
                    view.evaluateJavascript(
                        "Object.defineProperty(window, '__hcNativeDownloadToken', { value: '$token', configurable: true, writable: false });",
                        null,
                    )
                    deliverPendingSharedText(view)
                } else {
                    nativeDownloadToken = null
                }
                super.onPageFinished(view, url)
            }

            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val url = request?.url?.toString() ?: return false
                if (AndroidUrlPolicy.isAllowedInWebView(url, configuredServerUrl)) {
                    return false
                }
                if (AndroidUrlPolicy.isSafeExternalUrl(url)) {
                    startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                }
                return true
            }
        }

        webView.webChromeClient = object : WebChromeClient() {
            override fun onPermissionRequest(request: PermissionRequest) {
                runOnUiThread {
                    if (!AndroidUrlPolicy.isTrustedAppPage(request.origin?.toString(), configuredServerUrl)) {
                        request.deny()
                        return@runOnUiThread
                    }
                    val needed = mutableListOf<String>()
                    if (request.resources.contains(PermissionRequest.RESOURCE_AUDIO_CAPTURE) &&
                        ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED
                    ) {
                        needed.add(Manifest.permission.RECORD_AUDIO)
                    }
                    if (request.resources.contains(PermissionRequest.RESOURCE_VIDEO_CAPTURE) &&
                        ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED
                    ) {
                        needed.add(Manifest.permission.CAMERA)
                    }
                    if (needed.isEmpty()) {
                        request.grant(request.resources)
                    } else {
                        pendingWebPermission = request
                        runtimePermsLauncher.launch(needed.toTypedArray())
                    }
                }
            }

            override fun onShowFileChooser(
                webView: WebView?,
                filePathCallback: ValueCallback<Array<Uri>>,
                fileChooserParams: FileChooserParams
            ): Boolean {
                fileUploadCallback?.onReceiveValue(null)
                fileUploadCallback = filePathCallback
                val intent = fileChooserParams.createIntent()
                return try {
                    fileChooserLauncher.launch(intent)
                    true
                } catch (_: Exception) {
                    fileUploadCallback = null
                    false
                }
            }
        }

        webView.setDownloadListener { url, userAgent, contentDisposition, mimeType, _ ->
            if (AndroidUrlPolicy.isSafeExternalUrl(url)) {
                val req = DownloadManager.Request(Uri.parse(url)).apply {
                    setMimeType(mimeType)
                    addRequestHeader("User-Agent", userAgent)
                    setTitle(URLUtil.guessFileName(url, contentDisposition, mimeType))
                    setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
                    setDestinationInExternalPublicDir(
                        Environment.DIRECTORY_DOWNLOADS,
                        URLUtil.guessFileName(url, contentDisposition, mimeType)
                    )
                }
                val dm = getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager
                dm.enqueue(req)
            }
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (webView.canGoBack()) {
                    webView.goBack()
                } else {
                    moveTaskToBack(true)
                }
            }
        })

        webView.loadUrl(configuredServerUrl)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        CallNotificationService.dismiss(this)
        captureShareIntent(intent)
        if (isTrustedAppPage && ::webView.isInitialized) {
            deliverPendingSharedText(webView)
        }
    }

    private fun loadConfiguredServerUrl(): String {
        val saved = getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
            .getString(HyperCordFirebaseService.KEY_SERVER_URL, null)
        return AndroidUrlPolicy.normalizeServerUrl(saved) ?: AndroidUrlPolicy.DEFAULT_SERVER_URL
    }

    private fun captureShareIntent(intent: Intent?) {
        if (intent?.action != Intent.ACTION_SEND) return
        if (intent.type?.startsWith("text/") == true) {
            val shared = intent.getStringExtra(Intent.EXTRA_TEXT)?.trim()
            if (!shared.isNullOrEmpty()) {
                pendingSharedText = shared.take(8000)
            }
        }
    }

    private fun deliverPendingSharedText(view: WebView) {
        val text = pendingSharedText ?: return
        val quoted = JSONObject.quote(text)
        view.evaluateJavascript(
            "(function(){ if (typeof window.__hcNativeShareText === 'function') { window.__hcNativeShareText($quoted); return true; } return false; })();",
        ) { result ->
            if (result == "true" && pendingSharedText == text) {
                pendingSharedText = null
            }
        }
    }

    private fun refreshInstallationId() {
        runCatching {
            FirebaseInstallations.getInstance().id.addOnSuccessListener { fid ->
                if (!fid.isNullOrBlank()) {
                    getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                        .edit()
                        .putString(HyperCordFirebaseService.KEY_INSTALLATION_ID, fid)
                        .apply()
                }
            }
        }
    }

    private fun refreshFcmToken() {
        FirebaseMessaging.getInstance().token.addOnSuccessListener { tok ->
            if (!tok.isNullOrBlank()) {
                getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                    .edit()
                    .putString(HyperCordFirebaseService.KEY_FCM_TOKEN, tok)
                    .apply()
            }
        }
    }

    private fun requestInitialPermissions() {
        val perms = mutableListOf(
            Manifest.permission.RECORD_AUDIO,
            Manifest.permission.CAMERA
        )
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            perms.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        val missing = perms.filter {
            ContextCompat.checkSelfPermission(this, it) != PackageManager.PERMISSION_GRANTED
        }
        if (missing.isNotEmpty()) {
            runtimePermsLauncher.launch(missing.toTypedArray())
        }
    }

    override fun onResume() {
        super.onResume()
        isScreenVisible = true
        webView.onResume()
        webView.evaluateJavascript("window.__hcOnAppForeground && window.__hcOnAppForeground();", null)
    }

    private fun enterPipInternal() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
        ) {
            try {
                val params = PictureInPictureParams.Builder()
                    .setAspectRatio(Rational(16, 9))
                    .build()
                enterPictureInPictureMode(params)
            } catch (_: Exception) {
            }
        }
    }

    override fun onUserLeaveHint() {
        super.onUserLeaveHint()
        if (inCallActive && !isInPictureInPictureMode) {
            enterPipInternal()
        }
    }

    override fun onPause() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N && isInPictureInPictureMode) {
            super.onPause()
            return
        }
        isScreenVisible = false
        webView.evaluateJavascript("window.__hcOnAppBackground && window.__hcOnAppBackground();", null)
        super.onPause()
    }

    override fun onStop() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N && isInPictureInPictureMode) {
            super.onStop()
            return
        }
        isScreenVisible = false
        webView.evaluateJavascript("window.__hcOnAppBackground && window.__hcOnAppBackground();", null)
        super.onStop()
    }

    override fun onDestroy() {
        isScreenVisible = false
        isTrustedAppPage = false
        nativeDownloadToken = null
        super.onDestroy()
    }

    inner class AndroidBridge {
        @JavascriptInterface
        fun showNotification(title: String, body: String, kind: String?) {
            if (!isTrustedAppPage) return
            NotificationHelper.showPush(this@MainActivity, title, body, kind ?: "message")
        }

        @JavascriptInterface
        fun getFcmToken(): String? {
            if (!isTrustedAppPage) return null
            return getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                .getString(HyperCordFirebaseService.KEY_FCM_TOKEN, null)
        }

        @JavascriptInterface
        fun getInstallationId(): String? {
            if (!isTrustedAppPage) return null
            return getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                .getString(HyperCordFirebaseService.KEY_INSTALLATION_ID, null)
        }

        @JavascriptInterface
        fun getServerUrl(): String {
            return configuredServerUrl
        }

        @JavascriptInterface
        fun setServerUrl(capabilityToken: String?, url: String?): Boolean {
            if (!isTrustedAppPage || !AndroidDownloadPolicy.matchesCapabilityToken(nativeDownloadToken, capabilityToken)) {
                return false
            }
            val normalized = AndroidUrlPolicy.normalizeServerUrl(url) ?: return false
            configuredServerUrl = normalized
            getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                .edit()
                .putString(HyperCordFirebaseService.KEY_SERVER_URL, normalized)
                .apply()
            runOnUiThread { webView.loadUrl(normalized) }
            return true
        }

        @JavascriptInterface
        fun saveKek(capabilityToken: String?, kekB64: String?): Boolean {
            if (!isTrustedAppPage || !AndroidDownloadPolicy.matchesCapabilityToken(nativeDownloadToken, capabilityToken)) {
                return false
            }
            return AndroidKeystoreVault.saveKek(this@MainActivity, kekB64 ?: "")
        }

        @JavascriptInterface
        fun loadKek(capabilityToken: String?): String? {
            if (!isTrustedAppPage || !AndroidDownloadPolicy.matchesCapabilityToken(nativeDownloadToken, capabilityToken)) {
                return null
            }
            return AndroidKeystoreVault.loadKek(this@MainActivity)
        }

        @JavascriptInterface
        fun clearKek(capabilityToken: String?) {
            if (!isTrustedAppPage || !AndroidDownloadPolicy.matchesCapabilityToken(nativeDownloadToken, capabilityToken)) {
                return
            }
            AndroidKeystoreVault.clearKek(this@MainActivity)
        }

        @JavascriptInterface
        fun setSession(token: String, userId: String, baseUrl: String) {
            // Session handled by WebView; FCM token registered via /api/push/register
        }

        @JavascriptInterface
        fun setCallNotifyMode(mode: String) {
            if (!isTrustedAppPage) return
            getSharedPreferences(HyperCordFirebaseService.PREFS, Context.MODE_PRIVATE)
                .edit()
                .putString(HyperCordFirebaseService.KEY_CALL_NOTIFY_MODE, mode)
                .apply()
        }

        @JavascriptInterface
        fun setCallActive(active: Boolean) {
            if (!isTrustedAppPage) return
            inCallActive = active
        }

        @JavascriptInterface
        fun enterPip() {
            if (!isTrustedAppPage) return
            runOnUiThread { enterPipInternal() }
        }

        @JavascriptInterface
        fun clearSession() {
            // Keep FCM token cached, WebView handles /api/push/register cleanup
        }

        @JavascriptInterface
        fun saveBase64File(
            capabilityToken: String?,
            filename: String?,
            mimeType: String?,
            base64Data: String?,
        ): Boolean {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q ||
                !isTrustedAppPage ||
                !AndroidDownloadPolicy.matchesCapabilityToken(nativeDownloadToken, capabilityToken)
            ) {
                return false
            }
            val encodedData = base64Data ?: return false
            val expectedSize = AndroidDownloadPolicy.decodedBase64Size(encodedData) ?: return false

            var createdUri: Uri? = null
            var bytes: ByteArray? = null
            try {
                val safeName = AndroidDownloadPolicy.sanitizeFilename(filename)
                val decoded = android.util.Base64.decode(encodedData, android.util.Base64.NO_WRAP)
                bytes = decoded
                if (decoded.size != expectedSize || decoded.size > AndroidDownloadPolicy.MAX_BYTES) {
                    return false
                }

                val values = android.content.ContentValues().apply {
                    put(android.provider.MediaStore.Downloads.DISPLAY_NAME, safeName)
                    put(android.provider.MediaStore.Downloads.MIME_TYPE, AndroidDownloadPolicy.sanitizeMimeType(mimeType))
                    put(android.provider.MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS)
                    put(android.provider.MediaStore.Downloads.IS_PENDING, 1)
                }
                val uri = contentResolver.insert(
                    android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI,
                    values,
                ) ?: throw IllegalStateException("Unable to create Downloads entry")
                createdUri = uri

                val output = contentResolver.openOutputStream(uri, "w")
                    ?: throw IllegalStateException("Unable to open Downloads entry")
                output.use {
                    it.write(decoded)
                    it.flush()
                }

                val publish = android.content.ContentValues().apply {
                    put(android.provider.MediaStore.Downloads.IS_PENDING, 0)
                }
                if (contentResolver.update(uri, publish, null, null) <= 0) {
                    throw IllegalStateException("Unable to publish Downloads entry")
                }

                runOnUiThread {
                    android.widget.Toast.makeText(
                        this@MainActivity,
                        "Сохранено в Загрузки: $safeName",
                        android.widget.Toast.LENGTH_SHORT,
                    ).show()
                }
                return true
            } catch (_: Exception) {
                createdUri?.let { uri ->
                    try { contentResolver.delete(uri, null, null) } catch (_: Exception) {}
                }
                runOnUiThread {
                    android.widget.Toast.makeText(
                        this@MainActivity,
                        "Ошибка сохранения файла",
                        android.widget.Toast.LENGTH_SHORT,
                    ).show()
                }
                return false
            } finally {
                bytes?.fill(0)
            }
        }
    }
}
