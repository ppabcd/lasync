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
        _window.Show();
    }

    private void SetupTray()
    {
        var icon = Drawing.Icon.ExtractAssociatedIcon(Environment.ProcessPath ?? "") ?? Drawing.SystemIcons.Application;
        var menu = new Forms.ContextMenuStrip();
        menu.Items.Add("Buka Oper", null, (_, _) => ShowWindow());
        menu.Items.Add("Buka folder diterima", null, (_, _) => _window?.OpenReceivedFolder());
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
