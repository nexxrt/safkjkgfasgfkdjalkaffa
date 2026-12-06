using HyperCord;
using Xunit;

namespace HyperCord.Tests;

public sealed class UrlPolicyTests
{
    [Theory]
    [InlineData("https://hc.nexxrt.com")]
    [InlineData("https://HC.NEXXRT.COM/")]
    [InlineData("https://hc.nexxrt.com:443/settings")]
    public void AcceptsOnlyTheExactHttpsApplicationOrigin(string url)
    {
        Assert.True(UrlPolicy.IsTrustedAppOrigin(url));
    }

    [Theory]
    [InlineData("http://hc.nexxrt.com")]
    [InlineData("https://hc.nexxrt.com.attacker.example")]
    [InlineData("https://attacker.example/hc.nexxrt.com")]
    [InlineData("https://attacker.example@hc.nexxrt.com")]
    [InlineData("https://hc.nexxrt.com@attacker.example")]
    [InlineData("https://hc.nexxrt.com:444")]
    [InlineData("https://hc.nexxrt.com.")]
    [InlineData("javascript:alert(1)")]
    [InlineData("file:///etc/passwd")]
    [InlineData("data:text/html,hello")]
    public void RejectsUntrustedOriginsAndSchemes(string url)
    {
        Assert.False(UrlPolicy.IsTrustedAppOrigin(url));
    }

    [Theory]
    [InlineData("https://hc.nexxrt.com")]
    [InlineData("https://hc.nexxrt.com/messages")]
    [InlineData("about:blank")]
    [InlineData("blob:https://hc.nexxrt.com/9f0a2b")]
    public void AllowsApplicationNavigationAndItsOpaqueDocuments(string url)
    {
        Assert.True(UrlPolicy.IsAllowedNavigation(url));
    }

    [Theory]
    [InlineData("about:srcdoc")]
    [InlineData("blob:null/9f0a2b")]
    [InlineData("blob:https://hc.nexxrt.com.attacker.example/9f0a2b")]
    [InlineData("blob:http://hc.nexxrt.com/9f0a2b")]
    [InlineData("javascript:alert(1)")]
    [InlineData("file:///tmp/payload.html")]
    public void RejectsUntrustedNavigation(string url)
    {
        Assert.False(UrlPolicy.IsAllowedNavigation(url));
    }

    [Theory]
    [InlineData("https://example.com/path")]
    [InlineData("http://example.com/path")]
    [InlineData("https://example.com:8443/path")]
    public void AllowsHttpLinksForTheExternalBrowser(string url)
    {
        Assert.True(UrlPolicy.IsSafeExternalUrl(url));
    }

    [Theory]
    [InlineData("javascript:alert(1)")]
    [InlineData("file:///etc/passwd")]
    [InlineData("data:text/html,hello")]
    [InlineData("mailto:user@example.com")]
    [InlineData("https://user:password@example.com")]
    [InlineData("not a URL")]
    public void RejectsUnsafeExternalTargets(string url)
    {
        Assert.False(UrlPolicy.IsSafeExternalUrl(url));
    }

    [Fact]
    public void SupportsConfiguredStagingAndCustomHttpsOriginsStrictly()
    {
        Assert.True(UrlPolicy.IsTrustedAppOrigin("https://gazenwagen.nexxrt.com/chat", UrlPolicy.StagingServerUrl));
        Assert.False(UrlPolicy.IsTrustedAppOrigin("https://hc.nexxrt.com", UrlPolicy.StagingServerUrl));
        Assert.True(UrlPolicy.TryNormalizeServerUrl("https://custom.example:8443/path", out var custom));
        Assert.Equal("https://custom.example:8443/", custom!.ToString());
        Assert.True(UrlPolicy.IsTrustedAppOrigin("https://custom.example:8443/app", custom.ToString()));
        Assert.False(UrlPolicy.IsTrustedAppOrigin("https://custom.example/app", custom.ToString()));
        Assert.False(UrlPolicy.TryNormalizeServerUrl("http://insecure.example", out _));
        Assert.False(UrlPolicy.TryNormalizeServerUrl("https://user:pass@custom.example", out _));
        Assert.False(UrlPolicy.TryNormalizeServerUrl("https://custom.example.", out _));
    }

    [Fact]
    public void VerifiesSha256SumsForReleaseUpdates()
    {
        var hash = new string('a', 64);
        var sums = $"{hash}  HyperCord-win-x64.exe\n{new string('b', 64)} *HyperCord-linux.AppImage\n";
        Assert.True(UrlPolicy.VerifySha256Sums(sums, "HyperCord-win-x64.exe", hash.ToUpperInvariant()));
        Assert.True(UrlPolicy.VerifySha256Sums(sums, "HyperCord-linux.AppImage", new string('b', 64)));
        Assert.False(UrlPolicy.VerifySha256Sums(sums, "HyperCord-win-x64.exe", new string('c', 64)));
        Assert.False(UrlPolicy.VerifySha256Sums(sums, "missing.exe", hash));
        Assert.False(UrlPolicy.VerifySha256Sums(sums, "HyperCord-win-x64.exe", "not-a-hash"));
    }
}
