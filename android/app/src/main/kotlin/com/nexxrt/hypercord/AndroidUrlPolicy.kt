package com.nexxrt.hypercord

import java.net.URI

/** URL allowlist for the Android WebView and external browser handoff. */
internal object AndroidUrlPolicy {
    const val DEFAULT_SERVER_URL = "https://hc.nexxrt.com"
    const val STAGING_SERVER_URL = "https://gazenwagen.nexxrt.com"
    private const val TRUSTED_HOST = "hc.nexxrt.com"

    /** True only for the top-level HTTPS app origin; unlike WebView navigation, blank/blob are not trusted pages. */
    fun isTrustedAppPage(value: String?): Boolean = isTrustedAppOrigin(value, DEFAULT_SERVER_URL)

    fun isTrustedAppPage(value: String?, configuredServerUrl: String?): Boolean =
        isTrustedAppOrigin(value, configuredServerUrl)

    fun isAllowedInWebView(value: String?): Boolean = isAllowedInWebView(value, DEFAULT_SERVER_URL)

    fun isAllowedInWebView(value: String?, configuredServerUrl: String?): Boolean {
        if (value.equals("about:blank", ignoreCase = true)) return true
        if (value?.startsWith("blob:", ignoreCase = true) == true) {
            return isTrustedAppOrigin(value.substringAfter(':'), configuredServerUrl)
        }
        return isTrustedAppOrigin(value, configuredServerUrl)
    }

    fun normalizeServerUrl(raw: String?): String? {
        val uri = parse(raw?.trim()) ?: return null
        val scheme = uri.scheme ?: return null
        val host = uri.host ?: return null
        if (!scheme.equals("https", ignoreCase = true)) return null
        if (host.isBlank() || host.endsWith(".") || uri.userInfo != null) return null
        val port = uri.port
        if (port != -1 && (port <= 0 || port > 65535)) return null
        return if (port == -1 || port == 443) {
            "https://${host.lowercase()}"
        } else {
            "https://${host.lowercase()}:$port"
        }
    }

    private fun isTrustedAppOrigin(value: String?, configuredServerUrl: String?): Boolean {
        val uri = parse(value) ?: return false
        val scheme = uri.scheme ?: return false
        val host = uri.host ?: return false

        val expectedUri = normalizeServerUrl(configuredServerUrl)?.let { parse(it) }
        val expectedHost = expectedUri?.host ?: TRUSTED_HOST
        val expectedPort = if (expectedUri == null || expectedUri.port == -1) 443 else expectedUri.port
        val actualPort = if (uri.port == -1) 443 else uri.port

        return scheme.equals("https", ignoreCase = true)
            && host.equals(expectedHost, ignoreCase = true)
            && actualPort == expectedPort
            && uri.userInfo == null
    }

    fun isSafeExternalUrl(value: String?): Boolean {
        val uri = parse(value) ?: return false
        val scheme = uri.scheme ?: return false
        val host = uri.host ?: return false
        return (scheme.equals("https", ignoreCase = true)
            || scheme.equals("http", ignoreCase = true))
            && host.isNotBlank()
            && uri.userInfo == null
    }

    private fun parse(value: String?): URI? {
        if (value.isNullOrBlank()) return null
        return runCatching { URI(value) }.getOrNull()
    }
}
