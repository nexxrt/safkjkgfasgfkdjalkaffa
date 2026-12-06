using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;

namespace HyperCord;

/// <summary>
/// Windows DPAPI (CryptProtectData / CryptUnprotectData) vault for locally sealing the user's E2EE KEK
/// bound to the current Windows user account without third-party dependencies.
/// </summary>
internal static class DpapiVault
{
    private const uint CryptProtectUiForbidden = 0x1;
    private static readonly byte[] Entropy = Encoding.UTF8.GetBytes("HyperCord-Windows-DPAPI-KEK-v1");

    [StructLayout(LayoutKind.Sequential)]
    private struct DataBlob
    {
        public int cbData;
        public IntPtr pbData;
    }

    [DllImport("crypt32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool CryptProtectData(
        ref DataBlob pDataIn,
        string? szDataDescr,
        ref DataBlob pOptionalEntropy,
        IntPtr pvReserved,
        IntPtr pPromptStruct,
        uint dwFlags,
        out DataBlob pDataOut);

    [DllImport("crypt32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool CryptUnprotectData(
        ref DataBlob pDataIn,
        IntPtr ppszDataDescr,
        ref DataBlob pOptionalEntropy,
        IntPtr pvReserved,
        IntPtr pPromptStruct,
        uint dwFlags,
        out DataBlob pDataOut);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr LocalFree(IntPtr hMem);

    internal static string VaultFilePath(string originKey, string? vaultDirOverride = null)
    {
        var normalized = (originKey ?? "").Trim().ToLowerInvariant();
        if (string.IsNullOrEmpty(normalized)) normalized = "default";
        var hashHex = Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(normalized))).ToLowerInvariant();
        var dir = string.IsNullOrWhiteSpace(vaultDirOverride)
            ? Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "HyperCord",
                "Vault")
            : vaultDirOverride;
        Directory.CreateDirectory(dir);
        return Path.Combine(dir, $"kek_{hashHex[..32]}.dpapi");
    }

    internal static bool SaveSecret(string originKey, string plainText, string? vaultDirOverride = null)
    {
        if (string.IsNullOrEmpty(plainText) || plainText.Length > 256) return false;
        var plainBytes = Encoding.UTF8.GetBytes(plainText);
        try
        {
            var protectedBytes = Protect(plainBytes);
            if (protectedBytes is null) return false;
            File.WriteAllBytes(VaultFilePath(originKey, vaultDirOverride), protectedBytes);
            return true;
        }
        catch
        {
            return false;
        }
        finally
        {
            Array.Clear(plainBytes);
        }
    }

    internal static string? LoadSecret(string originKey, string? vaultDirOverride = null)
    {
        try
        {
            var path = VaultFilePath(originKey, vaultDirOverride);
            if (!File.Exists(path)) return null;
            var protectedBytes = File.ReadAllBytes(path);
            var plainBytes = Unprotect(protectedBytes);
            if (plainBytes is null) return null;
            try
            {
                return Encoding.UTF8.GetString(plainBytes);
            }
            finally
            {
                Array.Clear(plainBytes);
            }
        }
        catch
        {
            return null;
        }
    }

    internal static void ClearSecret(string originKey, string? vaultDirOverride = null)
    {
        try
        {
            var path = VaultFilePath(originKey, vaultDirOverride);
            if (File.Exists(path)) File.Delete(path);
        }
        catch
        {
            // Ignore cleanup failure
        }
    }

    private static byte[]? Protect(byte[] data)
    {
        var inBlob = ToBlob(data);
        var entBlob = ToBlob(Entropy);
        var outBlob = new DataBlob();
        try
        {
            if (!CryptProtectData(ref inBlob, "HyperCord KEK", ref entBlob, IntPtr.Zero, IntPtr.Zero, CryptProtectUiForbidden, out outBlob))
            {
                return null;
            }
            var result = new byte[outBlob.cbData];
            Marshal.Copy(outBlob.pbData, result, 0, outBlob.cbData);
            return result;
        }
        finally
        {
            FreeBlob(inBlob);
            FreeBlob(entBlob);
            if (outBlob.pbData != IntPtr.Zero) LocalFree(outBlob.pbData);
        }
    }

    private static byte[]? Unprotect(byte[] data)
    {
        var inBlob = ToBlob(data);
        var entBlob = ToBlob(Entropy);
        var outBlob = new DataBlob();
        try
        {
            if (!CryptUnprotectData(ref inBlob, IntPtr.Zero, ref entBlob, IntPtr.Zero, IntPtr.Zero, CryptProtectUiForbidden, out outBlob))
            {
                return null;
            }
            var result = new byte[outBlob.cbData];
            Marshal.Copy(outBlob.pbData, result, 0, outBlob.cbData);
            return result;
        }
        finally
        {
            FreeBlob(inBlob);
            FreeBlob(entBlob);
            if (outBlob.pbData != IntPtr.Zero)
            {
                ZeroUnmanaged(outBlob.pbData, outBlob.cbData);
                LocalFree(outBlob.pbData);
            }
        }
    }

    private static DataBlob ToBlob(byte[] bytes)
    {
        var ptr = Marshal.AllocHGlobal(bytes.Length);
        Marshal.Copy(bytes, 0, ptr, bytes.Length);
        return new DataBlob { cbData = bytes.Length, pbData = ptr };
    }

    private static void ZeroUnmanaged(IntPtr ptr, int length)
    {
        if (ptr != IntPtr.Zero && length > 0)
        {
            Marshal.Copy(new byte[length], 0, ptr, length);
        }
    }

    private static void FreeBlob(DataBlob blob)
    {
        if (blob.pbData != IntPtr.Zero)
        {
            ZeroUnmanaged(blob.pbData, blob.cbData);
            Marshal.FreeHGlobal(blob.pbData);
        }
    }
}
