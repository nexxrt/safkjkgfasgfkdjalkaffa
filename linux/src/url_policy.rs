use sha2::{Digest, Sha256};
use std::io::Read;
use std::path::Path;
use url::Url;

pub const DEFAULT_SERVER_URL: &str = "https://hc.nexxrt.com";
pub const STAGING_SERVER_URL: &str = "https://gazenwagen.nexxrt.com";
const DEFAULT_TRUSTED_HOST: &str = "hc.nexxrt.com";

/// Structurally validates and normalizes a user-configured HTTPS server origin.
/// Rejects HTTP, userinfo, trailing FQDN dot, empty host, and non-HTTPS schemes.
pub fn normalize_server_url(raw: &str) -> Option<String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return None;
    }
    let parsed = Url::parse(trimmed).ok()?;
    if parsed.scheme() != "https" {
        return None;
    }
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return None;
    }
    let host = parsed.host_str()?;
    if host.is_empty() || host.ends_with('.') {
        return None;
    }
    let port = parsed.port_or_known_default()?;
    if port == 443 {
        Some(format!("https://{}", host.to_ascii_lowercase()))
    } else {
        Some(format!("https://{}:{}", host.to_ascii_lowercase(), port))
    }
}

/// Checks whether `value` matches the exact configured HTTPS app origin
/// (scheme, normalized host, port, and absence of userinfo).
pub fn is_trusted_app_origin(value: &str, configured_server_url: Option<&str>) -> bool {
    let Ok(uri) = Url::parse(value.trim()) else {
        return false;
    };
    if uri.scheme() != "https" {
        return false;
    }
    if !uri.username().is_empty() || uri.password().is_some() {
        return false;
    }
    let Some(host) = uri.host_str() else {
        return false;
    };
    if host.ends_with('.') {
        return false;
    }

    let (expected_host, expected_port) = configured_server_url
        .and_then(normalize_server_url)
        .and_then(|norm| Url::parse(&norm).ok())
        .and_then(|u| Some((u.host_str()?.to_ascii_lowercase(), u.port_or_known_default()?)))
        .unwrap_or_else(|| (DEFAULT_TRUSTED_HOST.to_string(), 443));

    host.eq_ignore_ascii_case(&expected_host) && uri.port_or_known_default() == Some(expected_port)
}

/// Checks whether a URL may be navigated inside the WebKitGTK WebView.
pub fn is_allowed_navigation(value: &str, configured_server_url: Option<&str>) -> bool {
    if is_trusted_app_origin(value, configured_server_url) {
        return true;
    }
    let trimmed = value.trim();
    if trimmed.eq_ignore_ascii_case("about:blank") {
        return true;
    }
    if trimmed.len() >= 5 && trimmed[..5].eq_ignore_ascii_case("blob:") {
        return is_trusted_app_origin(&trimmed[5..], configured_server_url);
    }
    false
}

/// Checks whether an external link may be opened via the OS browser (`xdg-open`).
pub fn is_safe_external_url(value: &str) -> bool {
    let Ok(uri) = Url::parse(value.trim()) else {
        return false;
    };
    if uri.scheme() != "https" && uri.scheme() != "http" {
        return false;
    }
    if !uri.username().is_empty() || uri.password().is_some() {
        return false;
    }
    matches!(uri.host_str(), Some(h) if !h.is_empty())
}

/// Verifies a SHA256SUMS manifest entry for release updates / installer checks.
pub fn verify_sha256_sums(sums_content: &str, file_name: &str, actual_sha256_hex: &str) -> bool {
    let expected = actual_sha256_hex.trim().to_ascii_lowercase();
    if expected.len() != 64 || !expected.bytes().all(|b| b.is_ascii_hexdigit()) {
        return false;
    }
    for raw_line in sums_content.lines() {
        let line = raw_line.trim();
        if line.len() < 66 {
            continue;
        }
        let hash = line[..64].to_ascii_lowercase();
        let rest = line[64..].trim_start_matches([' ', '\t', '*']);
        if rest == file_name {
            return hash == expected;
        }
    }
    false
}

/// Computes the lowercase hex SHA-256 digest of a downloaded release artifact on disk.
pub fn sha256_file_hex(path: &Path) -> std::io::Result<String> {
    let mut file = std::fs::File::open(path)?;
    let mut hasher = Sha256::new();
    let mut buf = [0u8; 64 * 1024];
    loop {
        let n = file.read(&mut buf)?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
    }
    Ok(hex::encode(hasher.finalize()))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn accepts_exact_https_application_origins() {
        assert!(is_trusted_app_origin("https://hc.nexxrt.com", None));
        assert!(is_trusted_app_origin("https://HC.NEXXRT.COM/", None));
        assert!(is_trusted_app_origin("https://hc.nexxrt.com:443/settings", None));
        assert!(is_trusted_app_origin(
            "https://gazenwagen.nexxrt.com/chat",
            Some(STAGING_SERVER_URL)
        ));
    }

    #[test]
    fn rejects_lookalike_and_unsafe_origins() {
        let rejected = [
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
        ];
        for url in rejected {
            assert!(!is_trusted_app_origin(url, None), "must reject {url}");
        }
        assert!(!is_trusted_app_origin("https://hc.nexxrt.com", Some(STAGING_SERVER_URL)));
    }

    #[test]
    fn enforces_webview_navigation_allowlist() {
        assert!(is_allowed_navigation("https://hc.nexxrt.com/messages", None));
        assert!(is_allowed_navigation("about:blank", None));
        assert!(is_allowed_navigation("blob:https://hc.nexxrt.com/9f0a2b", None));
        assert!(is_allowed_navigation("Blob:https://hc.nexxrt.com/9f0a2b", None));
        assert!(is_allowed_navigation("BLOB:https://hc.nexxrt.com/9f0a2b", None));

        assert!(!is_allowed_navigation("about:srcdoc", None));
        assert!(!is_allowed_navigation("blob:null/9f0a2b", None));
        assert!(!is_allowed_navigation("blob:https://hc.nexxrt.com.attacker.example/1", None));
        assert!(!is_allowed_navigation("blob:http://hc.nexxrt.com/1", None));
        assert!(!is_allowed_navigation("javascript:alert(1)", None));
        assert!(!is_allowed_navigation("file:///tmp/payload.html", None));
    }

    #[test]
    fn enforces_external_url_policy() {
        assert!(is_safe_external_url("https://example.com/path"));
        assert!(is_safe_external_url("http://example.com:8080/path"));

        assert!(!is_safe_external_url("javascript:alert(1)"));
        assert!(!is_safe_external_url("file:///etc/passwd"));
        assert!(!is_safe_external_url("mailto:user@example.com"));
        assert!(!is_safe_external_url("https://user:pass@example.com"));
    }

    #[test]
    fn verifies_sha256_sums_strictly() {
        let h1 = "a".repeat(64);
        let h2 = "b".repeat(64);
        let sums = format!("{h1}  hypercord-linux-x86_64.AppImage\n{h2} *hypercord-linux.deb\n");
        assert!(verify_sha256_sums(&sums, "hypercord-linux-x86_64.AppImage", &h1.to_uppercase()));
        assert!(verify_sha256_sums(&sums, "hypercord-linux.deb", &h2));
        assert!(!verify_sha256_sums(&sums, "hypercord-linux.deb", &"c".repeat(64)));
        assert!(!verify_sha256_sums(&sums, "missing.deb", &h2));
        assert!(!verify_sha256_sums(&sums, "hypercord-linux.deb", "short"));
    }

    #[test]
    fn hashes_file_on_disk_and_verifies_sums() {
        let tmp = std::env::temp_dir().join("hypercord-linux-sha256-test.bin");
        std::fs::write(&tmp, b"hypercord-v1.6.0-payload").expect("write tmp");
        let digest = sha256_file_hex(&tmp).expect("hash file");
        assert_eq!(digest.len(), 64);
        let sums = format!("{digest}  hypercord-linux-sha256-test.bin\n");
        assert!(verify_sha256_sums(&sums, "hypercord-linux-sha256-test.bin", &digest));
        let _ = std::fs::remove_file(&tmp);
    }
}
