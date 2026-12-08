using System;
using System.Diagnostics;
using System.Threading;
using System.Windows;
using Drawing = System.Drawing;
using Forms = System.Windows.Forms;

namespace LaSync;

public partial class App : Application
{
    public DaemonHost Daemon { get; } = new();

    private Mutex? _single;
    private Forms.NotifyIcon? _tray;
    private MainWindow? _window;
    private string? _balloonPath;
    private bool _toldAboutTray;
    private bool _quitting;

    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);

        _single = new Mutex(true, @"Local\LaSync", out var first);
        if (!first)
        {
            MessageBox.Show("LaSync is already running. Look for the LaSync icon in the notification area (system tray).", "LaSync");
            Shutdown();
            return;
        }

        MoveOldAutostart();
        _window = new MainWindow();
        _window.Closing += (_, args) =>
        {
            // Closing the window hides it to the tray, so files can still be received.
            if (_quitting) return;
            args.Cancel = true;
            _window.Hide();
            if (!_toldAboutTray)
            {
                _toldAboutTray = true;
                _tray?.ShowBalloonTip(3000, "LaSync is still running", "LaSync keeps receiving files. Click this icon to open it again.", Forms.ToolTipIcon.None);
            }
        };
        SetupTray();
        // Started at login (--tray): go straight to the tray without opening the window.
        if (Array.IndexOf(e.Args, "--tray") < 0) _window.Show();
        else _window.StartHidden();
    }

    // ---- start with Windows (HKCU\...\Run, no Administrator rights needed) ----

    private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";

    public static bool StartWithWindows
    {
        get
        {
            using var k = Microsoft.Win32.Registry.CurrentUser.OpenSubKey(RunKey);
            return k?.GetValue("LaSync") is string v && v.Contains(Environment.ProcessPath ?? "\0", StringComparison.OrdinalIgnoreCase);
        }
        set
        {
            using var k = Microsoft.Win32.Registry.CurrentUser.CreateSubKey(RunKey);
            if (value) k.SetValue("LaSync", $"\"{Environment.ProcessPath}\" --tray");
            else k.DeleteValue("LaSync", false);
        }
    }

    // Before the rename the app was "Oper": its Run entry would start the old exe at login.
    // Drop it, and keep start-at-login on for this exe if it was on.
    private static void MoveOldAutostart()
    {
        using var k = Microsoft.Win32.Registry.CurrentUser.OpenSubKey(RunKey, writable: true);
        if (k?.GetValue("Oper") is not string) return;
        k.DeleteValue("Oper", false);
        StartWithWindows = true;
    }

    private void SetupTray()
    {
        var icon = LoadIcon();
        var menu = new Forms.ContextMenuStrip();
        menu.Items.Add("Open LaSync", null, (_, _) => ShowWindow());
        menu.Items.Add("Open received folder", null, (_, _) => _window?.OpenReceivedFolder());
        var autostart = new Forms.ToolStripMenuItem("Start at login") { CheckOnClick = true };
        menu.Opening += (_, _) => autostart.Checked = StartWithWindows;
        autostart.CheckedChanged += (_, _) =>
        {
            if (autostart.Checked != StartWithWindows) StartWithWindows = autostart.Checked;
            _window?.SyncAutostart();
        };
        menu.Items.Add(autostart);
        menu.Items.Add("Check for updates", null, (_, _) => { ShowWindow(); _window?.CheckForUpdates(); });
        menu.Items.Add(new Forms.ToolStripSeparator());
        menu.Items.Add("Exit", null, (_, _) => Quit());

        _tray = new Forms.NotifyIcon
        {
            Icon = icon,
            Text = "LaSync",
            Visible = true,
            ContextMenuStrip = menu,
        };
        _tray.MouseClick += (_, e) => { if (e.Button == Forms.MouseButtons.Left) ShowWindow(); };
        _tray.BalloonTipClicked += (_, _) =>
        {
            if (_balloonPath != null) Reveal(_balloonPath);
            else ShowWindow();
        };
    }

    // Icon from the resource (the right tray size for the screen DPI); fallback: the exe icon.
    private static Drawing.Icon LoadIcon()
    {
        try
        {
            var res = GetResourceStream(new Uri("pack://application:,,,/lasync.ico"));
            if (res != null)
            {
                using var s = res.Stream;
                return new Drawing.Icon(s, Forms.SystemInformation.SmallIconSize);
            }
        }
        catch
        {
        }
        return Drawing.Icon.ExtractAssociatedIcon(Environment.ProcessPath ?? "") ?? Drawing.SystemIcons.Application;
    }

    public void NotifyReceived(ReceivedFile f)
    {
        _balloonPath = f.Path;
        var text = f.Folder
            ? $"Folder {f.Name} from {f.From} ({Fmt.Files(f.Files)}, {Fmt.Size(f.Size)})"
            : $"{f.Name} from {f.From} ({Fmt.Size(f.Size)})";
        _tray?.ShowBalloonTip(4000, f.Folder ? "Folder received" : "File received", text, Forms.ToolTipIcon.None);
    }

    public void NotifyInvite(Invite inv)
    {
        _balloonPath = null;
        _tray?.ShowBalloonTip(5000, "Folder sync invite", $"{inv.FromName} invited you to sync “{inv.Label}”. Open LaSync to accept.", Forms.ToolTipIcon.None);
    }

    public void NotifyPairing(PairRequest r)
    {
        _balloonPath = null;
        var code = r.Code.Length == 6 ? r.Code[..3] + " " + r.Code[3..] : r.Code;
        _tray?.ShowBalloonTip(8000, $"{r.Name} wants to connect", $"Code {code}. Open LaSync and make sure the code is the same on both devices.", Forms.ToolTipIcon.None);
    }

    public void NotifyUpdate(string version)
    {
        _balloonPath = null;
        _tray?.ShowBalloonTip(6000, $"LaSync {version} is available", "Open LaSync to update.", Forms.ToolTipIcon.None);
    }

    /// The installer replaces the files and starts LaSync again; quit so it can.
    public void QuitForUpdate() => Quit();

    private void ShowWindow()
    {
        if (_window == null) return;
        _window.Show();
        if (_window.WindowState == WindowState.Minimized) _window.WindowState = WindowState.Normal;
        _window.Activate();
    }

    public static void Reveal(string path) =>
        Process.Start(new ProcessStartInfo("explorer.exe", $"/select,\"{path}\"") { UseShellExecute = true });

    private void Quit()
    {
        _quitting = true;
        Daemon.Stop();
        if (_tray != null)
        {
            _tray.Visible = false;
            _tray.Dispose();
        }
        Shutdown();
    }

    protected override void OnExit(ExitEventArgs e)
    {
        Daemon.Stop();
        _single?.Dispose();
        base.OnExit(e);
    }
}
