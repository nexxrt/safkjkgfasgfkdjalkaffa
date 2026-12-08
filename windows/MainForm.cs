using System;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.IO;
using System.Net.Http;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace HyperCord;

public sealed class MainForm : Form
{
    private const int HotkeyToggleMicId = 0x4801; // Ctrl+Shift+M
    private const int HotkeyPttId = 0x4802;       // Ctrl+Shift+V
    private const uint ModControl = 0x0002;
    private const uint ModShift = 0x0004;
    private const uint ModNoRepeat = 0x4000;
    private const uint VkM = 0x4D;
    private const uint VkV = 0x56;
    private const int WmHotkey = 0x0312;

    private static readonly HttpClient UpdateHttp = new()
    {
        Timeout = TimeSpan.FromSeconds(10)
    };

    private readonly DesktopConfig _config;
    private readonly WebView2 _webView;
    private readonly NotifyIcon _trayIcon;
    private bool _reallyExiting;
    private bool _isPipMode;
    private bool _pttPressed;
    private int _unreadCount;
    private IntPtr _currentIconHandle;
    private Rectangle _savedBounds;
    private FormWindowState _savedWindowState = FormWindowState.Normal;

    [DllImport("dwmapi.dll")]
    private static extern int DwmSetWindowAttribute(IntPtr hwnd, int attr, ref int attrValue, int attrSize);

    [DllImport("user32.dll")]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool FlashWindowEx(ref FLASHWINFO pwfi);

    [DllImport("user32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool RegisterHotKey(IntPtr hWnd, int id, uint fsModifiers, uint vk);

    [DllImport("user32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool UnregisterHotKey(IntPtr hWnd, int id);

    [DllImport("user32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool DestroyIcon(IntPtr hIcon);

    [StructLayout(LayoutKind.Sequential)]
    private struct FLASHWINFO
    {
        public uint cbSize;
        public IntPtr hwnd;
        public uint dwFlags;
        public uint uCount;
        public uint dwTimeout;
    }

    public MainForm()
    {
        _config = DesktopConfig.Load();

        Text = "HyperCord";
        MinimumSize = new Size(420, 600);
        BackColor = Color.FromArgb(30, 31, 34); // #1E1F22
        Icon = CreateAppIcon(0, out _currentIconHandle);

        ApplySavedWindowBounds();
        EnableDarkTitleBar();

        _webView = new WebView2
        {
            Dock = DockStyle.Fill,
            DefaultBackgroundColor = Color.FromArgb(30, 31, 34)
        };
        Controls.Add(_webView);

        var serverMenu = new ToolStripMenuItem("Сервер");
        serverMenu.DropDownItems.Add("Production (hc.nexxrt.com)", null, (_, _) => SwitchServer(UrlPolicy.DefaultServerUrl));
        serverMenu.DropDownItems.Add("Staging (gazenwagen.nexxrt.com)", null, (_, _) => SwitchServer(UrlPolicy.StagingServerUrl));
        serverMenu.DropDownItems.Add(new ToolStripSeparator());
        serverMenu.DropDownItems.Add("Указать другой HTTPS URL...", null, (_, _) => PromptCustomServerUrl());

        var trayMenu = new ContextMenuStrip();
        trayMenu.Items.Add("Открыть HyperCord", null, (_, _) => RestoreFromTray());
        trayMenu.Items.Add("Перезагрузить", null, (_, _) => _webView.CoreWebView2?.Reload());
        trayMenu.Items.Add(serverMenu);
        trayMenu.Items.Add("Проверить обновления...", null, async (_, _) => await CheckForUpdatesAsync());
        trayMenu.Items.Add(new ToolStripSeparator());
        trayMenu.Items.Add("Выход", null, (_, _) =>
        {
            SaveWindowBounds();
            _reallyExiting = true;
            _trayIcon!.Visible = false;
            Application.Exit();
        });

        _trayIcon = new NotifyIcon
        {
            Icon = Icon,
            Text = "HyperCord",
            ContextMenuStrip = trayMenu,
            Visible = true
        };
        _trayIcon.DoubleClick += (_, _) => RestoreFromTray();
        _trayIcon.BalloonTipClicked += (_, _) => RestoreFromTray();

        Load += async (_, _) =>
        {
            RegisterGlobalHotkeys();
            await InitWebViewAsync();
        };
        ResizeEnd += (_, _) => SaveWindowBounds();
        FormClosing += OnMainFormClosing;
        FormClosed += (_, _) =>
        {
            UnregisterGlobalHotkeys();
            if (_currentIconHandle != IntPtr.Zero)
            {
                DestroyIcon(_currentIconHandle);
                _currentIconHandle = IntPtr.Zero;
            }
        };
    }

    private void ApplySavedWindowBounds()
    {
        Width = _config.WindowWidth;
        Height = _config.WindowHeight;
        if (_config.WindowX.HasValue && _config.WindowY.HasValue)
        {
            var candidate = new Rectangle(_config.WindowX.Value, _config.WindowY.Value, _config.WindowWidth, _config.WindowHeight);
            bool intersectsAnyScreen = false;
            foreach (var screen in Screen.AllScreens)
            {
                if (screen.WorkingArea.IntersectsWith(candidate))
                {
                    intersectsAnyScreen = true;
                    break;
                }
            }
            if (intersectsAnyScreen)
            {
                StartPosition = FormStartPosition.Manual;
                Bounds = candidate;
            }
            else
            {
                StartPosition = FormStartPosition.CenterScreen;
            }
        }
        else
        {
            StartPosition = FormStartPosition.CenterScreen;
        }
        if (_config.WindowMaximized)
        {
            WindowState = FormWindowState.Maximized;
        }
    }

    private void SaveWindowBounds()
    {
        if (_isPipMode) return;
        var rect = WindowState == FormWindowState.Normal ? Bounds : RestoreBounds;
        if (rect.Width >= 420 && rect.Height >= 600)
        {
            _config.WindowX = rect.X;
            _config.WindowY = rect.Y;
            _config.WindowWidth = rect.Width;
            _config.WindowHeight = rect.Height;
        }
        _config.WindowMaximized = WindowState == FormWindowState.Maximized;
        _config.Save();
    }

    private void SwitchServer(string url)
    {
        if (!UrlPolicy.TryNormalizeServerUrl(url, out var normalized)) return;
        _pttPressed = false;
        _config.ServerUrl = normalized!.ToString().TrimEnd('/');
        _config.Save();
        _webView.CoreWebView2?.Navigate(_config.ServerUrl);
        RestoreFromTray();
    }

    private void PromptCustomServerUrl()
    {
        using var dialog = new Form
        {
            Text = "Адрес сервера HyperCord",
            Width = 440,
            Height = 160,
            FormBorderStyle = FormBorderStyle.FixedDialog,
            StartPosition = FormStartPosition.CenterParent,
            MaximizeBox = false,
            MinimizeBox = false,
            BackColor = Color.FromArgb(43, 45, 49),
            ForeColor = Color.White
        };
        var lbl = new Label { Left = 14, Top = 14, Width = 400, Text = "Введите HTTPS URL сервера (например https://hc.nexxrt.com):" };
        var box = new TextBox { Left = 14, Top = 38, Width = 396, Text = _config.ServerUrl, BackColor = Color.FromArgb(30, 31, 34), ForeColor = Color.White };
        var ok = new Button { Text = "Подключиться", Left = 220, Top = 78, Width = 100, DialogResult = DialogResult.OK };
        var cancel = new Button { Text = "Отмена", Left = 330, Top = 78, Width = 80, DialogResult = DialogResult.Cancel };
        dialog.Controls.AddRange(new Control[] { lbl, box, ok, cancel });
        dialog.AcceptButton = ok;
        dialog.CancelButton = cancel;

        if (dialog.ShowDialog(this) == DialogResult.OK)
        {
            if (UrlPolicy.TryNormalizeServerUrl(box.Text, out var normalized))
            {
                SwitchServer(normalized!.ToString());
            }
            else
            {
                MessageBox.Show(this, "Некорректный адрес. Требуется валидный HTTPS URL без логина/пароля в ссылке.", "HyperCord", MessageBoxButtons.OK, MessageBoxIcon.Warning);
            }
        }
    }

    private void RegisterGlobalHotkeys()
    {
        try
        {
            RegisterHotKey(Handle, HotkeyToggleMicId, ModControl | ModShift | ModNoRepeat, VkM);
            RegisterHotKey(Handle, HotkeyPttId, ModControl | ModShift | ModNoRepeat, VkV);
        }
        catch
        {
            // Ignore if another app already claimed the hotkey
        }
    }

    private void UnregisterGlobalHotkeys()
    {
        try
        {
            UnregisterHotKey(Handle, HotkeyToggleMicId);
            UnregisterHotKey(Handle, HotkeyPttId);
        }
        catch
        {
        }
    }

    protected override void WndProc(ref Message m)
    {
        if (m.Msg == WmHotkey && _webView.CoreWebView2 != null)
        {
            var id = m.WParam.ToInt32();
            if (id == HotkeyToggleMicId)
            {
                _ = _webView.CoreWebView2.ExecuteScriptAsync("window.__hcNativeToggleMic && window.__hcNativeToggleMic();");
            }
            else if (id == HotkeyPttId)
            {
                _pttPressed = !_pttPressed;
                var js = _pttPressed ? "true" : "false";
                _ = _webView.CoreWebView2.ExecuteScriptAsync($"window.__hcNativePttState && window.__hcNativePttState({js});");
            }
        }
        base.WndProc(ref m);
    }

    private async Task CheckForUpdatesAsync()
    {
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, "https://api.github.com/repos/nexxrt/safkjkgfasgfkdjalkaffa/releases/latest");
            req.Headers.UserAgent.ParseAdd("HyperCordDesktop/2.0");
            using var resp = await UpdateHttp.SendAsync(req);
            if (!resp.IsSuccessStatusCode)
            {
                MessageBox.Show(this, "Не удалось проверить обновления на GitHub Releases.", "Обновления HyperCord", MessageBoxButtons.OK, MessageBoxIcon.Information);
                return;
            }
            using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
            var tag = doc.RootElement.TryGetProperty("tag_name", out var tEl) ? tEl.GetString() ?? "" : "";
            var htmlUrl = doc.RootElement.TryGetProperty("html_url", out var uEl) ? uEl.GetString() ?? "" : "";
            var asm = Assembly.GetExecutingAssembly();
            var infoVer = asm.GetCustomAttribute<AssemblyInformationalVersionAttribute>()?.InformationalVersion;
            var curVer = (!string.IsNullOrWhiteSpace(infoVer) ? infoVer.Split('+')[0] : asm.GetName().Version?.ToString(3)) ?? "1.6.0";
            var latestClean = tag.TrimStart('v', 'V');

            if (UrlPolicy.IsNewerSemver(latestClean, curVer))
            {
                var choice = MessageBox.Show(
                    this,
                    $"Доступна новая версия HyperCord: v{latestClean} (установлена v{curVer}).\nОткрыть страницу релиза с SHA256SUMS?",
                    "Обновление HyperCord",
                    MessageBoxButtons.YesNo,
                    MessageBoxIcon.Information);
                if (choice == DialogResult.Yes && UrlPolicy.IsSafeExternalUrl(htmlUrl))
                {
                    OpenExternal(htmlUrl);
                }
            }
            else
            {
                MessageBox.Show(this, $"Установлена актуальная версия HyperCord (v{curVer}).", "Обновления HyperCord", MessageBoxButtons.OK, MessageBoxIcon.Information);
            }
        }
        catch
        {
            MessageBox.Show(this, "Ошибка сети при проверке обновлений.", "Обновления HyperCord", MessageBoxButtons.OK, MessageBoxIcon.Warning);
        }
    }

    private void UpdateUnreadBadge(int unread)
    {
        unread = Math.Max(0, unread);
        if (unread == _unreadCount) return;
        _unreadCount = unread;
        var prevIcon = Icon;
        var prevHandle = _currentIconHandle;
        var nextIcon = CreateAppIcon(unread, out var nextHandle);
        _currentIconHandle = nextHandle;
        Icon = nextIcon;
        _trayIcon.Icon = nextIcon;
        _trayIcon.Text = unread > 0 ? $"HyperCord ({unread})" : "HyperCord";
        prevIcon?.Dispose();
        if (prevHandle != IntPtr.Zero)
        {
            DestroyIcon(prevHandle);
        }
    }

    private void EnableDarkTitleBar()
    {
        try
        {
            int useDark = 1;
            // DWMWA_USE_IMMERSIVE_DARK_MODE = 20 (Win11 / Win10 20H1+), fallback 19
            if (DwmSetWindowAttribute(Handle, 20, ref useDark, sizeof(int)) != 0)
            {
                DwmSetWindowAttribute(Handle, 19, ref useDark, sizeof(int));
            }
        }
        catch
        {
            // Ignore on older Windows
        }
    }

    private async Task InitWebViewAsync()
    {
        try
        {
            var userDataDir = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "HyperCord",
                "WebView2"
            );
            Directory.CreateDirectory(userDataDir);

            var envOptions = new CoreWebView2EnvironmentOptions(
                additionalBrowserArguments: "--autoplay-policy=no-user-gesture-required --enable-features=WebRTCPipeWireCapturer"
            );
            var env = await CoreWebView2Environment.CreateAsync(null, userDataDir, envOptions);
            await _webView.EnsureCoreWebView2Async(env);

            var core = _webView.CoreWebView2;
            core.Settings.AreDefaultContextMenusEnabled = true;
            core.Settings.IsStatusBarEnabled = false;
            core.Settings.AreBrowserAcceleratorKeysEnabled = true;
            core.Settings.UserAgent += " HyperCordDesktop/2.0";

            core.DocumentTitleChanged += (_, _) =>
            {
                var title = core.DocumentTitle ?? "HyperCord";
                Text = title;
                var m = Regex.Match(title, @"^\((\d+)\)");
                UpdateUnreadBadge(m.Success && int.TryParse(m.Groups[1].Value, out var n) ? n : 0);
            };

            core.PermissionRequested += (_, args) =>
            {
                if (UrlPolicy.IsTrustedAppOrigin(args.Uri, _config.ServerUrl))
                {
                    if (args.PermissionKind is CoreWebView2PermissionKind.Microphone
                        or CoreWebView2PermissionKind.Camera
                        or CoreWebView2PermissionKind.Notifications
                        or CoreWebView2PermissionKind.ClipboardRead)
                    {
                        args.State = CoreWebView2PermissionState.Allow;
                    }
                }
            };

            core.NewWindowRequested += (_, args) =>
            {
                var uri = args.Uri ?? "";
                if (!UrlPolicy.IsTrustedAppOrigin(uri, _config.ServerUrl))
                {
                    args.Handled = true;
                    OpenExternal(uri);
                }
            };

            core.NavigationStarting += (_, args) =>
            {
                var uri = args.Uri ?? "";
                if (!UrlPolicy.IsAllowedNavigation(uri, _config.ServerUrl))
                {
                    args.Cancel = true;
                    OpenExternal(uri);
                }
            };

            core.WebMessageReceived += (_, args) =>
            {
                if (!UrlPolicy.IsTrustedAppOrigin(args.Source, _config.ServerUrl))
                {
                    return;
                }
                try
                {
                    using var doc = JsonDocument.Parse(args.WebMessageAsJson);
                    var root = doc.RootElement;
                    if (!root.TryGetProperty("type", out var tEl)) return;
                    var msgType = tEl.GetString();

                    if (msgType == "pip.toggle")
                    {
                        var active = root.TryGetProperty("active", out var actEl) && actEl.ValueKind == JsonValueKind.True;
                        BeginInvoke(() => SetPipMode(active));
                        return;
                    }
                    if (msgType == "unread" && root.TryGetProperty("count", out var cEl) && cEl.TryGetInt32(out var cnt))
                    {
                        BeginInvoke(() => UpdateUnreadBadge(cnt));
                        return;
                    }
                    if (msgType == "dpapi.save" && root.TryGetProperty("kek", out var kekEl))
                    {
                        var ok = DpapiVault.SaveSecret(_config.ServerUrl, kekEl.GetString() ?? "");
                        core.PostWebMessageAsJson(JsonSerializer.Serialize(new { type = "dpapi.saved", ok }));
                        return;
                    }
                    if (msgType == "dpapi.load")
                    {
                        var kek = DpapiVault.LoadSecret(_config.ServerUrl);
                        core.PostWebMessageAsJson(JsonSerializer.Serialize(new { type = "dpapi.loaded", kek }));
                        return;
                    }
                    if (msgType == "dpapi.clear")
                    {
                        DpapiVault.ClearSecret(_config.ServerUrl);
                        return;
                    }
                    if (msgType == "notify")
                    {
                        var title = root.TryGetProperty("title", out var ti) ? ti.GetString() ?? "HyperCord" : "HyperCord";
                        var body = root.TryGetProperty("body", out var bo) ? bo.GetString() ?? "" : "";
                        var kind = root.TryGetProperty("kind", out var ki) ? ki.GetString() ?? "message" : "message";

                        if (!Visible || WindowState == FormWindowState.Minimized || !ContainsFocus)
                        {
                            _trayIcon.ShowBalloonTip(
                                kind == "call" ? 8000 : 4000,
                                title,
                                string.IsNullOrWhiteSpace(body) ? "Новое событие в HyperCord" : body,
                                kind == "call" ? ToolTipIcon.Warning : ToolTipIcon.Info
                            );
                            FlashTaskbar();
                        }
                    }
                }
                catch
                {
                    // Ignore malformed web messages
                }
            };

            core.Navigate(_config.ServerUrl);
        }
        catch (Exception ex)
        {
            MessageBox.Show(
                $"Не удалось запустить WebView2 Runtime.\nУстановите Microsoft Edge WebView2 Runtime.\n\nДетали: {ex.Message}",
                "HyperCord — Ошибка",
                MessageBoxButtons.OK,
                MessageBoxIcon.Error
            );
        }
    }

    private void OnMainFormClosing(object? sender, FormClosingEventArgs e)
    {
        SaveWindowBounds();
        if (!_reallyExiting && e.CloseReason == CloseReason.UserClosing)
        {
            e.Cancel = true;
            Hide();
            _trayIcon.ShowBalloonTip(2000, "HyperCord", "Приложение свёрнуто в трей", ToolTipIcon.None);
        }
        else
        {
            _trayIcon.Visible = false;
        }
    }

    private void SetPipMode(bool active)
    {
        if (active == _isPipMode) return;
        _isPipMode = active;
        if (active)
        {
            _savedWindowState = WindowState;
            _savedBounds = WindowState == FormWindowState.Normal ? Bounds : RestoreBounds;
            WindowState = FormWindowState.Normal;
            MinimumSize = new Size(340, 220);
            TopMost = true;
            var area = Screen.FromControl(this).WorkingArea;
            int w = 420;
            int h = 280;
            Bounds = new Rectangle(area.Right - w - 20, area.Bottom - h - 20, w, h);
        }
        else
        {
            TopMost = false;
            MinimumSize = new Size(420, 600);
            if (_savedBounds.Width > 0 && _savedBounds.Height > 0)
            {
                Bounds = _savedBounds;
            }
            WindowState = _savedWindowState;
        }
    }

    private void RestoreFromTray()
    {
        Show();
        if (WindowState == FormWindowState.Minimized)
        {
            WindowState = FormWindowState.Normal;
        }
        Activate();
    }

    private void FlashTaskbar()
    {
        try
        {
            var info = new FLASHWINFO
            {
                cbSize = (uint)Marshal.SizeOf<FLASHWINFO>(),
                hwnd = Handle,
                dwFlags = 3 | 12, // FLASHW_ALL | FLASHW_TIMERNOFG
                uCount = 4,
                dwTimeout = 0
            };
            FlashWindowEx(ref info);
        }
        catch
        {
            // Ignore
        }
    }

    private static void OpenExternal(string url)
    {
        if (!UrlPolicy.IsSafeExternalUrl(url))
        {
            return;
        }

        try
        {
            Process.Start(new ProcessStartInfo(url) { UseShellExecute = true });
        }
        catch
        {
            // Ignore
        }
    }

    private static Icon CreateAppIcon(int unreadCount, out IntPtr hIcon)
    {
        using var bmp = new Bitmap(64, 64);
        using (var g = Graphics.FromImage(bmp))
        {
            g.SmoothingMode = SmoothingMode.AntiAlias;
            using var bgBrush = new SolidBrush(Color.FromArgb(88, 101, 242)); // #5865F2
            using var path = new GraphicsPath();
            int r = 14;
            path.AddArc(0, 0, r * 2, r * 2, 180, 90);
            path.AddArc(64 - r * 2, 0, r * 2, r * 2, 270, 90);
            path.AddArc(64 - r * 2, 64 - r * 2, r * 2, r * 2, 0, 90);
            path.AddArc(0, 64 - r * 2, r * 2, r * 2, 90, 90);
            path.CloseFigure();
            g.FillPath(bgBrush, path);

            using var whiteBrush = new SolidBrush(Color.White);
            // Stylized "H"
            g.FillRectangle(whiteBrush, 16, 15, 8, 34);
            g.FillRectangle(whiteBrush, 40, 15, 8, 34);
            g.FillRectangle(whiteBrush, 24, 28, 16, 8);

            if (unreadCount > 0)
            {
                using var badgeBrush = new SolidBrush(Color.FromArgb(239, 68, 68));
                g.FillEllipse(badgeBrush, 34, 2, 28, 28);
                using var font = new Font("Segoe UI", unreadCount > 9 ? 10 : 12, FontStyle.Bold, GraphicsUnit.Pixel);
                var label = unreadCount > 9 ? "9+" : unreadCount.ToString();
                var sz = g.MeasureString(label, font);
                g.DrawString(label, font, whiteBrush, 48 - sz.Width / 2f, 16 - sz.Height / 2f);
            }
        }
        hIcon = bmp.GetHicon();
        return Icon.FromHandle(hIcon);
    }
}
