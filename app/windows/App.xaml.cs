using System;
using System.Diagnostics;
using System.Threading;
using System.Windows;
using Drawing = System.Drawing;
using Forms = System.Windows.Forms;

namespace Oper;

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

        _single = new Mutex(true, @"Local\Oper-lansync", out var first);
        if (!first)
        {
            MessageBox.Show("Oper sudah berjalan. Lihat ikon Oper di area notifikasi (tray).", "Oper");
            Shutdown();
            return;
        }

        _window = new MainWindow();
        _window.Closing += (_, args) =>
        {
            // Tutup jendela = sembunyikan ke tray, supaya tetap bisa menerima file.
            if (_quitting) return;
            args.Cancel = true;
            _window.Hide();
            if (!_toldAboutTray)
            {
                _toldAboutTray = true;
                _tray?.ShowBalloonTip(3000, "Oper tetap berjalan", "Oper tetap menerima file. Klik ikon ini untuk membukanya lagi.", Forms.ToolTipIcon.None);
            }
        };
        SetupTray();
        // Dijalankan otomatis saat login (--tray): langsung di tray, jendela tidak dibuka.
        if (Array.IndexOf(e.Args, "--tray") < 0) _window.Show();
        else _window.StartHidden();
    }

    // ---- jalankan saat Windows mulai (HKCU\...\Run, tanpa hak Administrator) ----

    private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";

    public static bool StartWithWindows
    {
        get
        {
            using var k = Microsoft.Win32.Registry.CurrentUser.OpenSubKey(RunKey);
            return k?.GetValue("Oper") is string v && v.Contains(Environment.ProcessPath ?? "\0", StringComparison.OrdinalIgnoreCase);
        }
        set
        {
            using var k = Microsoft.Win32.Registry.CurrentUser.CreateSubKey(RunKey);
            if (value) k.SetValue("Oper", $"\"{Environment.ProcessPath}\" --tray");
            else k.DeleteValue("Oper", false);
        }
    }

    private void SetupTray()
    {
        var icon = LoadIcon();
        var menu = new Forms.ContextMenuStrip();
        menu.Items.Add("Buka Oper", null, (_, _) => ShowWindow());
        menu.Items.Add("Buka folder diterima", null, (_, _) => _window?.OpenReceivedFolder());
        var autostart = new Forms.ToolStripMenuItem("Jalankan saat Windows mulai") { CheckOnClick = true };
        menu.Opening += (_, _) => autostart.Checked = StartWithWindows;
        autostart.CheckedChanged += (_, _) =>
        {
            if (autostart.Checked != StartWithWindows) StartWithWindows = autostart.Checked;
            _window?.SyncAutostart();
        };
        menu.Items.Add(autostart);
        menu.Items.Add(new Forms.ToolStripSeparator());
        menu.Items.Add("Keluar", null, (_, _) => Quit());

        _tray = new Forms.NotifyIcon
        {
            Icon = icon,
            Text = "Oper",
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

    // Ikon dari resource (ukuran tray yang pas untuk DPI layar); cadangan: ikon exe.
    private static Drawing.Icon LoadIcon()
    {
        try
        {
            var res = GetResourceStream(new Uri("pack://application:,,,/oper.ico"));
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
            ? $"Folder {f.Name} dari {f.From} ({f.Files} file, {Fmt.Size(f.Size)})"
            : $"{f.Name} dari {f.From} ({Fmt.Size(f.Size)})";
        _tray?.ShowBalloonTip(4000, f.Folder ? "Folder diterima" : "File diterima", text, Forms.ToolTipIcon.None);
    }

    public void NotifyInvite(Invite inv)
    {
        _balloonPath = null;
        _tray?.ShowBalloonTip(5000, "Undangan sync folder", $"{inv.FromName} mengajak sync “{inv.Label}”. Buka Oper untuk menerima.", Forms.ToolTipIcon.None);
    }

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
