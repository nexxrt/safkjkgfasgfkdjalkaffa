package com.nexxrt.hypercord

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AndroidUrlPolicyTest {
    @Test
    fun acceptsOnlyTheExactHttpsApplicationOrigin() {
        assertTrue(AndroidUrlPolicy.isAllowedInWebView("https://hc.nexxrt.com"))
        assertTrue(AndroidUrlPolicy.isAllowedInWebView("https://HC.NEXXRT.COM/messages"))
        assertTrue(AndroidUrlPolicy.isAllowedInWebView("https://hc.nexxrt.com:443/settings"))
        assertTrue(AndroidUrlPolicy.isAllowedInWebView("about:blank"))
        assertTrue(AndroidUrlPolicy.isAllowedInWebView("blob:https://hc.nexxrt.com/attachment-id"))
    }

    @Test
    fun nativeDownloadBridgeRequiresTheExactTopLevelAppOrigin() {
        assertTrue(AndroidUrlPolicy.isTrustedAppPage("https://hc.nexxrt.com"))
        assertTrue(AndroidUrlPolicy.isTrustedAppPage("https://HC.NEXXRT.COM/messages"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("about:blank"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("blob:https://hc.nexxrt.com/file"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("https://hc.nexxrt.com.attacker.example"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("https://hc.nexxrt.com:444"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage(null))
    }

    @Test
    fun rejectsLookalikeHostsAndUnsafeOriginComponents() {
        val rejected = listOf(
            "http://hc.nexxrt.com",
            "https://hc.nexxrt.com.attacker.example",
            "https://attacker.example/hc.nexxrt.com",
            "https://attacker.example@hc.nexxrt.com",
            "https://hc.nexxrt.com@attacker.example",
            "https://hc.nexxrt.com:444",
            "https://hc.nexxrt.com.",
            "javascript:alert(1)",
            "file:///etc/passwd",
            "data:text/html,hello",
            "blob:https://hc.nexxrt.com.attacker.example/file",
            "blob:null/attachment-id",
            "not a URL",
            "",
        )
        rejected.forEach { assertFalse("unexpected trusted URL: $it", AndroidUrlPolicy.isAllowedInWebView(it)) }
        assertFalse(AndroidUrlPolicy.isAllowedInWebView(null))
    }

    @Test
    fun onlyHttpAndHttpsUrlsWithoutUserInfoMayOpenExternally() {
        assertTrue(AndroidUrlPolicy.isSafeExternalUrl("https://example.com/path"))
        assertTrue(AndroidUrlPolicy.isSafeExternalUrl("http://example.com/path"))
        assertTrue(AndroidUrlPolicy.isSafeExternalUrl("https://example.com:8443/path"))

        val rejected = listOf(
            "javascript:alert(1)",
            "file:///etc/passwd",
            "data:text/html,hello",
            "mailto:user@example.com",
            "https://user:password@example.com",
            "not a URL",
            "",
        )
        rejected.forEach { assertFalse("unexpected external URL: $it", AndroidUrlPolicy.isSafeExternalUrl(it)) }
        assertFalse(AndroidUrlPolicy.isSafeExternalUrl(null))
    }

    @Test
    fun supportsConfigurableHttpsServerUrlStrictly() {
        assertTrue(AndroidUrlPolicy.normalizeServerUrl("https://gazenwagen.nexxrt.com/") == "https://gazenwagen.nexxrt.com")
        assertTrue(AndroidUrlPolicy.normalizeServerUrl("https://custom.example:8443/chat") == "https://custom.example:8443")
        assertTrue(AndroidUrlPolicy.isTrustedAppPage("https://gazenwagen.nexxrt.com/app", AndroidUrlPolicy.STAGING_SERVER_URL))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("https://hc.nexxrt.com/app", AndroidUrlPolicy.STAGING_SERVER_URL))
        assertTrue(AndroidUrlPolicy.normalizeServerUrl("http://insecure.example") == null)
        assertTrue(AndroidUrlPolicy.normalizeServerUrl("https://user:pass@custom.example") == null)
        assertTrue(AndroidUrlPolicy.normalizeServerUrl("https://custom.example.") == null)
        // WebRTC PermissionRequest origin verification for custom servers
        assertTrue(AndroidUrlPolicy.isTrustedAppPage("https://custom.example:8443", "https://custom.example:8443"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("https://custom.example:8444", "https://custom.example:8443"))
        assertFalse(AndroidUrlPolicy.isTrustedAppPage("https://evil.example", "https://custom.example:8443"))
    }
}
