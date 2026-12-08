using System;
using System.Linq;

namespace HyperCord;

internal static class UrlPolicy
{
    internal const string DefaultServerUrl = "https://hc.nexxrt.com";
    internal const string StagingServerUrl = "https://gazenwagen.nexxrt.com";
    private const string DefaultTrustedHost = "hc.nexxrt.com";

    internal static bool IsTrustedAppOrigin(string? value)
        => IsTrustedAppOrigin(value, DefaultServerUrl);

    internal static bool IsTrustedAppOrigin(string? value, string? configuredServerUrl)
    {
        if (!Uri.TryCreate(value, UriKind.Absolute, out var uri))
        {
            return false;
        }

        var expectedHost = DefaultTrustedHost;
        var expectedPort = 443;
        if (!string.IsNullOrWhiteSpace(configuredServerUrl)
            && TryNormalizeServerUrl(configuredServerUrl, out var expectedUri))
        {
            expectedHost = expectedUri!.IdnHost;
            expectedPort = expectedUri.Port;
        }

        return uri.Scheme.Equals(Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase)
            && uri.IdnHost.Equals(expectedHost, StringComparison.OrdinalIgnoreCase)
            && uri.Port == expectedPort
            && string.IsNullOrEmpty(uri.UserInfo);
    }

    internal static bool TryNormalizeServerUrl(string? raw, out Uri? normalized)
    {
        normalized = null;
        if (string.IsNullOrWhiteSpace(raw))
        {
            return false;
        }

        var trimmed = raw.Trim();
        if (!Uri.TryCreate(trimmed, UriKind.Absolute, out var uri))
        {
            return false;
        }

        if (!uri.Scheme.Equals(Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (string.IsNullOrWhiteSpace(uri.IdnHost)
            || uri.IdnHost.EndsWith(".", StringComparison.Ordinal)
            || !string.IsNullOrEmpty(uri.UserInfo))
        {
            return false;
        }

        if (uri.Port <= 0 || uri.Port > 65535)
        {
            return false;
        }

        var builder = new UriBuilder(Uri.UriSchemeHttps, uri.IdnHost, uri.Port == 443 ? -1 : uri.Port);
        normalized = builder.Uri;
        return true;
    }

    internal static bool IsAllowedNavigation(string? value)
        => IsAllowedNavigation(value, DefaultServerUrl);

    internal static bool IsAllowedNavigation(string? value, string? configuredServerUrl)
    {
        if (IsTrustedAppOrigin(value, configuredServerUrl))
        {
            return true;
        }

        if (!Uri.TryCreate(value, UriKind.Absolute, out var uri))
        {
            return false;
        }

        if (uri.Scheme.Equals("about", StringComparison.OrdinalIgnoreCase))
        {
            return uri.AbsoluteUri.Equals("about:blank", StringComparison.OrdinalIgnoreCase);
        }

        if (!uri.Scheme.Equals("blob", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        // A blob URL inherits the origin embedded immediately after "blob:".
        // Do not trust arbitrary blob: URLs or opaque/null origins.
        var embeddedOrigin = value!["blob:".Length..];
        return IsTrustedAppOrigin(embeddedOrigin, configuredServerUrl);
    }

    internal static bool IsSafeExternalUrl(string? value)
    {
        if (!Uri.TryCreate(value, UriKind.Absolute, out var uri))
        {
            return false;
        }

        return (uri.Scheme.Equals(Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase)
                || uri.Scheme.Equals(Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase))
            && !string.IsNullOrEmpty(uri.Host)
            && string.IsNullOrEmpty(uri.UserInfo);
    }

    /// <summary>
    /// Verifies that a SHA256SUMS manifest contains an exact 64-hex SHA-256 entry matching <paramref name="fileName"/>.
    /// </summary>
    internal static bool VerifySha256Sums(string sumsContent, string fileName, string actualSha256Hex)
    {
        if (string.IsNullOrWhiteSpace(sumsContent)
            || string.IsNullOrWhiteSpace(fileName)
            || string.IsNullOrWhiteSpace(actualSha256Hex))
        {
            return false;
        }

        var expected = actualSha256Hex.Trim().ToLowerInvariant();
        if (expected.Length != 64 || !expected.All(c => (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')))
        {
            return false;
        }

        var lines = sumsContent.Split(new[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        foreach (var rawLine in lines)
        {
            var line = rawLine.Trim();
            if (line.Length < 66) continue;
            var hash = line[..64].ToLowerInvariant();
            var rest = line[64..].TrimStart(' ', '\t', '*');
            if (rest.Equals(fileName, StringComparison.Ordinal))
            {
                return string.Equals(hash, expected, StringComparison.Ordinal);
            }
        }

        return false;
    }

    /// <summary>
    /// Returns true strictly when <paramref name="latestVersion"/> is a higher SemVer release than <paramref name="currentVersion"/>.
    /// </summary>
    internal static bool IsNewerSemver(string? latestVersion, string? currentVersion)
    {
        if (!TryParseSemver(latestVersion, out var lMajor, out var lMinor, out var lPatch)
            || !TryParseSemver(currentVersion, out var cMajor, out var cMinor, out var cPatch))
        {
            return false;
        }
        if (lMajor != cMajor) return lMajor > cMajor;
        if (lMinor != cMinor) return lMinor > cMinor;
        return lPatch > cPatch;
    }

    private static bool TryParseSemver(string? raw, out int major, out int minor, out int patch)
    {
        major = minor = patch = 0;
        if (string.IsNullOrWhiteSpace(raw)) return false;
        var clean = raw.Trim().TrimStart('v', 'V');
        var plusIdx = clean.IndexOf('+');
        if (plusIdx >= 0) clean = clean[..plusIdx];
        var dashIdx = clean.IndexOf('-');
        if (dashIdx >= 0) clean = clean[..dashIdx];
        var parts = clean.Split('.');
        if (parts.Length < 2 || parts.Length > 4) return false;
        if (!int.TryParse(parts[0], out major) || major < 0) return false;
        if (!int.TryParse(parts[1], out minor) || minor < 0) return false;
        if (parts.Length >= 3 && (!int.TryParse(parts[2], out patch) || patch < 0)) return false;
        return true;
    }
}
