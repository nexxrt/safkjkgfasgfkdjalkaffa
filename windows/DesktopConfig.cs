using System;
using System.IO;
using System.Text.Json;

namespace HyperCord;

internal sealed class DesktopConfig
{
    public string ServerUrl { get; set; } = UrlPolicy.DefaultServerUrl;
    public int? WindowX { get; set; }
    public int? WindowY { get; set; }
    public int WindowWidth { get; set; } = 1280;
    public int WindowHeight { get; set; } = 820;
    public bool WindowMaximized { get; set; }

    internal static string ConfigFilePath()
    {
        var dir = Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            "HyperCord");
        Directory.CreateDirectory(dir);
        return Path.Combine(dir, "desktop-config.json");
    }

    internal static DesktopConfig Load() => LoadFrom(ConfigFilePath());

    internal static DesktopConfig LoadFrom(string path)
    {
        try
        {
            if (!File.Exists(path)) return new DesktopConfig();
            var cfg = JsonSerializer.Deserialize<DesktopConfig>(File.ReadAllText(path)) ?? new DesktopConfig();
            if (!UrlPolicy.TryNormalizeServerUrl(cfg.ServerUrl, out var normalized))
            {
                cfg.ServerUrl = UrlPolicy.DefaultServerUrl;
            }
            else
            {
                cfg.ServerUrl = normalized!.ToString().TrimEnd('/');
            }
            if (cfg.WindowWidth < 420) cfg.WindowWidth = 1280;
            if (cfg.WindowHeight < 600) cfg.WindowHeight = 820;
            return cfg;
        }
        catch
        {
            return new DesktopConfig();
        }
    }

    internal void Save() => SaveTo(ConfigFilePath());

    internal void SaveTo(string path)
    {
        try
        {
            var dir = Path.GetDirectoryName(path);
            if (!string.IsNullOrEmpty(dir)) Directory.CreateDirectory(dir);
            var json = JsonSerializer.Serialize(this, new JsonSerializerOptions { WriteIndented = true });
            File.WriteAllText(path, json);
        }
        catch
        {
            // Ignore disk write failure on read-only profiles
        }
    }
}
