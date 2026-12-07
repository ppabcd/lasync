using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Threading;

namespace Oper;

public partial class MainWindow : Window
{
    private readonly DispatcherTimer _poll = new() { Interval = TimeSpan.FromMilliseconds(700) };
    private readonly DispatcherTimer _linkPoll = new() { Interval = TimeSpan.FromSeconds(10) };
    private readonly DispatcherTimer _statusClear = new() { Interval = TimeSpan.FromSeconds(4) };

    private DaemonState? _state;
    private string _peerSig = "";
    private string _receivedSig = "";
    private string _folderSig = "";
    private readonly HashSet<string> _hiddenSpeed = [];
    private string _inviteSig = "";
    private HashSet<string>? _seenReceived;
    private bool _polling;

    private static App OperApp => (App)Application.Current;

    public MainWindow()
    {
        InitializeComponent();
        SyncAutostart();
        _statusClear.Tick += (_, _) => { StatusText.Visibility = Visibility.Collapsed; _statusClear.Stop(); };
        Loaded += async (_, _) => await StartAsync();
    }

    private bool _started;

    private async Task StartAsync()
    {
        if (_started) return; // dipanggil dari Loaded atau StartHidden, cukup sekali
        _started = true;
        try
        {
            await OperApp.Daemon.StartAsync();
        }
        catch (Exception ex)
        {
            ShowError(ex.Message);
            return;
        }
        _poll.Tick += async (_, _) => await PollAsync();
        _linkPoll.Tick += async (_, _) => await RefreshLinksAsync();
        _poll.Start();
        _linkPoll.Start();
        await PollAsync();
        await RefreshLinksAsync();
    }

    private async Task PollAsync()
    {
        if (_polling) return;
        _polling = true;
        try
        {
            var (state, _) = await Api.StateAsync();
            _state = state;
            ErrorBar.Visibility = Visibility.Collapsed;
            Render(state);
        }
        catch (Exception ex)
        {
            ShowError("Tidak bisa menghubungi core lansync: " + ex.Message);
        }
        finally
        {
            _polling = false;
        }
    }

    private void Render(DaemonState s)
    {
        MeText.Text = string.IsNullOrEmpty(s.Me.Name) ? "Menyiapkan…" : "Perangkat ini: " + s.Me.Name;

        // Perangkat: hanya diganti kalau daftar berubah (supaya hover/drag tidak hilang tiap polling).
        var peers = (s.Peers ?? []).Where(p => p.Online).ToList();
        foreach (var p in peers)
        {
            var r = (s.Speed ?? []).FirstOrDefault(x => x.PeerId == p.Id);
            p.SpeedText = r != null && !_hiddenSpeed.Contains(r.PeerId + r.Started.ToUnixTimeMilliseconds()) ? r.Text : "";
        }
        var sig = string.Join(";", peers.Select(p => p.Id + "|" + p.Name + "|" + string.Join(",", p.Addrs ?? []) + "|" + p.SpeedText));
        if (sig != _peerSig)
        {
            _peerSig = sig;
            PeerList.ItemsSource = peers;
        }
        SearchingPanel.Visibility = peers.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        DropHint.Visibility = peers.Count == 0 ? Visibility.Collapsed : Visibility.Visible;

        var rows = new List<TransferRow>();
        foreach (var j in (s.Jobs ?? []).Take(8))
        {
            var pct = j.Size > 0 ? Math.Min(100, j.Sent * 100.0 / j.Size) : 100;
            var finished = j.Status is "done" or "failed";
            rows.Add(new TransferRow
            {
                Title = j.Name,
                Detail = j.Folder ? $"folder ke {j.Peer} · {j.Files} file, {Fmt.Size(j.Size)}" : $"ke {j.Peer} · {Fmt.Size(j.Size)}",
                Percent = finished ? 100 : pct,
                Indeterminate = j.Status is "queued" or "hashing" or "waiting",
                Failed = j.Status == "failed",
                Done = j.Status == "done",
                Status = j.Status switch
                {
                    "done" => "Terkirim",
                    "failed" => "Gagal: " + j.Error,
                    "queued" or "hashing" => "Menyiapkan…",
                    "waiting" => "Menunggu jalur…",
                    "verifying" => "Memeriksa…",
                    _ when j.Folder => $"{pct:0}% · {j.FilesDone}/{j.Files} file · {j.SpeedMbs:0} MB/s · {Fmt.Via(j.Via)}",
                    _ => $"{pct:0}% · {j.SpeedMbs:0} MB/s · {Fmt.Via(j.Via)}",
                },
            });
        }
        foreach (var i in s.Incoming ?? [])
        {
            var pct = i.Size > 0 ? Math.Min(100, i.Received * 100.0 / i.Size) : 100;
            var stalled = DateTimeOffset.Now - i.Updated > TimeSpan.FromSeconds(15);
            rows.Add(new TransferRow
            {
                Title = i.Name,
                Detail = $"dari {i.From} · {Fmt.Size(i.Size)}",
                Percent = pct,
                Status = stalled ? "Terhenti, menunggu pengirim…" : $"Menerima {pct:0}%",
            });
        }
        TransferList.ItemsSource = rows;
        TransferTitle.Visibility = rows.Count > 0 ? Visibility.Visible : Visibility.Collapsed;

        var received = (s.Received ?? []).Take(8).ToList();
        var rsig = string.Join(";", received.Select(r => r.Key));
        if (rsig != _receivedSig)
        {
            _receivedSig = rsig;
            ReceivedList.ItemsSource = received;
        }
        ReceivedEmpty.Visibility = received.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

        NotifyNew(s.Received ?? []);
        RenderFolders(s);
    }

    private void RenderFolders(DaemonState s)
    {
        var invites = s.Invites ?? [];
        var isig = string.Join(";", invites.Select(i => i.FolderId));
        if (isig != _inviteSig)
        {
            if (invites.Count > 0 && invites.Any(i => !_inviteSig.Contains(i.FolderId)))
                OperApp.NotifyInvite(invites.Last());
            _inviteSig = isig;
            InviteList.ItemsSource = invites;
        }

        var folders = s.Folders ?? [];
        // Hanya ganti daftar kalau teksnya berubah, supaya menu/tooltip yang terbuka tidak tertutup.
        var fsig = string.Join(";", folders.Select(f => f.Id + "|" + f.StatusText + "|" + f.Glyph));
        if (fsig != _folderSig)
        {
            _folderSig = fsig;
            FolderList.ItemsSource = folders;
        }
        FoldersEmpty.Visibility = folders.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        AddFolderButton.IsEnabled = (s.Peers ?? []).Any(p => p.Online);
    }

    private void NotifyNew(List<ReceivedFile> all)
    {
        var keys = all.Select(r => r.Key).ToHashSet();
        if (_seenReceived != null)
        {
            foreach (var r in all.Where(r => !_seenReceived.Contains(r.Key)))
                OperApp.NotifyReceived(r);
        }
        _seenReceived = keys;
    }

    private async Task RefreshLinksAsync()
    {
        List<LinkInfo> links;
        try
        {
            links = await Api.LinksAsync();
        }
        catch
        {
            return;
        }
        await RefreshFirewallAsync();
        LinkText.Text = string.Join("   ", links.Select(l =>
            (l.Wired ? "Kabel" : "WiFi") + (l.SpeedText.Length > 0 ? " " + l.SpeedText : "")));

        RenderPowerSaving(links);

        var hint = links.FirstOrDefault(l => !string.IsNullOrEmpty(l.Hint));
        if (hint == null)
        {
            HintBar.Visibility = Visibility.Collapsed;
            return;
        }
        HintText.Text = Regex.Replace(hint.Hint!, @" → jalankan.*$", "");
        FixButton.Visibility = hint.CanFix ? Visibility.Visible : Visibility.Collapsed;
        HintBar.Visibility = Visibility.Visible;
    }

    private bool _powerOn;

    // Kartu "Hemat daya kabel": status EEE / Green Ethernet / Power Saving adapter kabel + saklar.
    private void RenderPowerSaving(List<LinkInfo> links)
    {
        var l = links.FirstOrDefault(x => x.Wired && x.PowerSave?.Count > 0);
        if (l == null)
        {
            PowerSection.Visibility = Visibility.Collapsed;
            return;
        }
        PowerSection.Visibility = Visibility.Visible;
        var on = l.PowerSave!.Where(p => p.Enabled).Select(p => p.Name).ToList();
        _powerOn = on.Count > 0;
        PowerAdapter.Text = (string.IsNullOrEmpty(l.Desc) ? l.Iface : $"{l.Iface} · {l.Desc}")
            + (l.SpeedText.Length > 0 ? $" · {l.SpeedText}" : "");
        PowerTitle.Text = _powerOn ? "Hemat daya kabel: nyala" : "Hemat daya kabel: mati";
        PowerDetail.Text = _powerOn
            ? $"{string.Join(", ", on)} aktif. Bisa membuat kabel turun ke 100 Mbps atau putus-sambung."
            : $"{string.Join(", ", l.PowerSave!.Select(p => p.Name))} dimatikan. Kabel stabil di kecepatan penuh.";
        PowerButton.Content = _powerOn ? "Matikan" : "Nyalakan";
        PowerButton.ToolTip = "Perlu izin Administrator. Adapter kabel reset sekitar 5 detik.";
    }

    private async void PowerToggle_Click(object sender, RoutedEventArgs e)
    {
        PowerButton.IsEnabled = false;
        ShowStatus("Minta izin Administrator… adapter kabel akan reset sebentar.");
        try
        {
            await Api.SetPowerSavingAsync(!_powerOn);
            ShowStatus((_powerOn ? "Hemat daya kabel dimatikan." : "Hemat daya kabel dinyalakan.")
                + " Menunggu kabel tersambung lagi…");
            // Adapter di-reset; jalur kabel ke perangkat lain baru muncul lagi ±10–20 detik kemudian.
            for (var i = 0; i < 15; i++)
            {
                await Task.Delay(2000);
                await PollAsync();
                if ((_state?.Peers ?? []).Any(p => p.Online && p.HasCable))
                {
                    ShowStatus("Kabel tersambung lagi.");
                    break;
                }
            }
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
        finally
        {
            PowerButton.IsEnabled = true;
        }
        await RefreshLinksAsync();
    }

    private async Task RefreshFirewallAsync()
    {
        try
        {
            var fw = await Api.FirewallAsync();
            var noPeers = !(_state?.Peers ?? []).Any(p => p.Online);
            FirewallBar.Visibility = fw.Supported && (fw.Blocked || (!fw.Allowed && noPeers))
                ? Visibility.Visible : Visibility.Collapsed;
        }
        catch
        {
            // core lama tanpa /api/firewall: abaikan
        }
    }

    private async void Firewall_Click(object sender, RoutedEventArgs e)
    {
        FirewallButton.IsEnabled = false;
        ShowStatus("Minta izin Administrator…");
        try
        {
            await Api.FixFirewallAsync();
            ShowStatus("Firewall diizinkan. Mencari perangkat…");
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
        finally
        {
            FirewallButton.IsEnabled = true;
        }
        await RefreshFirewallAsync();
    }

    // ---- kirim ----

    private async void SendButton_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string peerId }) return;
        var peer = (_state?.Peers ?? []).FirstOrDefault(p => p.Id == peerId);
        var dlg = new Microsoft.Win32.OpenFileDialog
        {
            Title = peer != null ? $"Kirim ke {peer.Name}" : "Kirim file",
            Multiselect = true,
        };
        if (dlg.ShowDialog(this) == true) await SendFilesAsync(peerId, dlg.FileNames);
    }

    private async Task SendFilesAsync(string peerId, IReadOnlyCollection<string> paths)
    {
        var files = paths.Where(p => File.Exists(p) || Directory.Exists(p)).ToList();
        var errors = new List<string>();
        foreach (var f in files)
        {
            try
            {
                await Api.SendFileAsync(peerId, f);
            }
            catch (Exception ex)
            {
                errors.Add($"{Path.GetFileName(f)}: {ex.Message}");
            }
        }
        if (errors.Count > 0) ShowStatus(string.Join("\n", errors));
        else if (files.Count > 0) ShowStatus(files.Count == 1 ? $"Mengirim {Path.GetFileName(files[0])}…" : $"Mengirim {files.Count} file…");
        await PollAsync();
    }

    // ---- drag & drop dari Explorer ----

    private static bool HasFiles(DragEventArgs e) => e.Data.GetDataPresent(DataFormats.FileDrop);

    private void Peer_DragEnter(object sender, DragEventArgs e)
    {
        if (sender is Border b && HasFiles(e))
        {
            b.BorderBrush = (TryFindResource("AccentFillColorDefaultBrush") as Brush) ?? SystemColors.HighlightBrush;
            b.BorderThickness = new Thickness(2);
        }
    }

    private void Peer_DragOver(object sender, DragEventArgs e)
    {
        e.Effects = HasFiles(e) ? DragDropEffects.Copy : DragDropEffects.None;
        e.Handled = true;
    }

    private void Peer_DragLeave(object sender, DragEventArgs e)
    {
        if (sender is Border b) ResetCard(b);
    }

    private static void ResetCard(Border b)
    {
        b.SetResourceReference(Border.BorderBrushProperty, "CardStrokeColorDefaultBrush");
        b.BorderThickness = new Thickness(1);
    }

    private async void Peer_Drop(object sender, DragEventArgs e)
    {
        e.Handled = true;
        if (sender is not Border { DataContext: Peer peer } b) return;
        ResetCard(b);
        if (e.Data.GetData(DataFormats.FileDrop) is string[] paths) await SendFilesAsync(peer.Id, paths);
    }

    private void Window_DragOver(object sender, DragEventArgs e)
    {
        e.Effects = HasFiles(e) ? DragDropEffects.Copy : DragDropEffects.None;
        e.Handled = true;
    }

    // File dijatuhkan di luar kartu: kalau cuma ada satu perangkat, kirim ke sana.
    private async void Window_Drop(object sender, DragEventArgs e)
    {
        if (e.Data.GetData(DataFormats.FileDrop) is not string[] paths) return;
        var online = (_state?.Peers ?? []).Where(p => p.Online).ToList();
        if (online.Count == 1) await SendFilesAsync(online[0].Id, paths);
        else ShowStatus("Jatuhkan file ke salah satu perangkat.");
    }

    // ---- tes kecepatan ----

    private void PeerMore_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string id } b) return;
        var report = (_state?.Speed ?? []).FirstOrDefault(x => x.PeerId == id);
        var menu = new ContextMenu { PlacementTarget = b, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        var folder = new MenuItem { Header = "Kirim folder…" };
        folder.Click += async (_, _) =>
        {
            var dlg = new Microsoft.Win32.OpenFolderDialog { Title = "Pilih folder untuk dikirim", Multiselect = true };
            if (dlg.ShowDialog(this) == true) await SendFilesAsync(id, dlg.FolderNames);
        };
        menu.Items.Add(folder);
        menu.Items.Add(new Separator());
        var test = new MenuItem { Header = "Tes kecepatan (kabel & WiFi)", IsEnabled = report?.Running != true };
        test.Click += async (_, _) => await RunAsync(() => Api.SpeedTestAsync(id), null);
        menu.Items.Add(test);
        if (report is { Running: false })
        {
            var hide = new MenuItem { Header = "Sembunyikan hasil tes" };
            hide.Click += async (_, _) =>
            {
                _hiddenSpeed.Add(report.PeerId + report.Started.ToUnixTimeMilliseconds());
                await PollAsync();
            };
            menu.Items.Add(hide);
        }
        menu.IsOpen = true;
    }

    // ---- folder sync ----

    private void AddFolder_Click(object sender, RoutedEventArgs e)
    {
        var online = (_state?.Peers ?? []).Where(p => p.Online).ToList();
        if (online.Count == 1)
        {
            _ = AddFolderWithAsync(online[0]);
            return;
        }
        // Lebih dari satu perangkat: pilih dulu dengan siapa.
        var menu = new ContextMenu { PlacementTarget = AddFolderButton, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        foreach (var p in online)
        {
            var item = new MenuItem { Header = $"Dengan {p.Name}…" };
            item.Click += async (_, _) => await AddFolderWithAsync(p);
            menu.Items.Add(item);
        }
        menu.IsOpen = true;
    }

    private async Task AddFolderWithAsync(Peer peer)
    {
        var dlg = new Microsoft.Win32.OpenFolderDialog { Title = $"Pilih folder untuk disinkronkan dengan {peer.Name}" };
        if (dlg.ShowDialog(this) != true) return;
        await RunAsync(() => Api.AddFolderAsync(dlg.FolderName, peer.Id),
            $"Undangan dikirim ke {peer.Name}. Terima di sana untuk mulai sync.");
    }

    private async void Accept_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string id } b) return;
        var inv = (_state?.Invites ?? []).FirstOrDefault(i => i.FolderId == id);
        if (inv == null) return;

        var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        var menu = new ContextMenu { PlacementTarget = b, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        var def = new MenuItem { Header = $"Simpan di {Path.Combine(home, "Oper", inv.Label)}" };
        def.Click += async (_, _) => await RunAsync(() => Api.AcceptInviteAsync(id, null), $"“{inv.Label}” mulai disinkronkan.");
        var pick = new MenuItem { Header = "Pilih lokasi…" };
        pick.Click += async (_, _) =>
        {
            var dlg = new Microsoft.Win32.OpenFolderDialog { Title = $"Simpan “{inv.Label}” di…" };
            if (dlg.ShowDialog(this) != true) return;
            await RunAsync(() => Api.AcceptInviteAsync(id, dlg.FolderName), $"“{inv.Label}” mulai disinkronkan.");
        };
        menu.Items.Add(def);
        menu.Items.Add(pick);
        menu.IsOpen = true;
    }

    private async void Decline_Click(object sender, RoutedEventArgs e)
    {
        if (sender is Button { Tag: string id }) await RunAsync(() => Api.DeclineInviteAsync(id), null);
    }

    private void OpenSyncFolder_Click(object sender, RoutedEventArgs e)
    {
        if (sender is Button { Tag: string path } && Directory.Exists(path))
            Process.Start(new ProcessStartInfo(path) { UseShellExecute = true });
    }

    private void FolderMore_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string id } b) return;
        var f = (_state?.Folders ?? []).FirstOrDefault(x => x.Id == id);
        if (f == null) return;
        var menu = new ContextMenu { PlacementTarget = b, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        var copy = new MenuItem { Header = "Salin lokasi" };
        copy.Click += (_, _) => Clipboard.SetText(f.Path);
        var stop = new MenuItem { Header = "Berhenti sync…" };
        stop.Click += async (_, _) =>
        {
            var ok = MessageBox.Show(this,
                $"File di komputer ini tidak dihapus. Perubahan berikutnya tidak lagi dikirim atau diterima.",
                $"Berhenti sync “{f.Label}”?", MessageBoxButton.OKCancel, MessageBoxImage.None);
            if (ok == MessageBoxResult.OK) await RunAsync(() => Api.RemoveFolderAsync(id), null);
        };
        menu.Items.Add(copy);
        menu.Items.Add(new Separator());
        menu.Items.Add(stop);
        menu.IsOpen = true;
    }

    private async Task RunAsync(Func<Task> op, string? ok)
    {
        try
        {
            await op();
            if (ok != null) ShowStatus(ok);
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
        _folderSig = ""; // paksa render ulang
        await PollAsync();
    }

    // ---- lain-lain ----

    private async void Fix_Click(object sender, RoutedEventArgs e)
    {
        FixButton.IsEnabled = false;
        ShowStatus("Minta izin Administrator…");
        try
        {
            await Api.FixPowerSavingAsync();
            ShowStatus("Pengaturan adapter diperbarui.");
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
        finally
        {
            FixButton.IsEnabled = true;
        }
        await RefreshLinksAsync();
    }

    private void Reveal_Click(object sender, RoutedEventArgs e)
    {
        if (sender is Button { Tag: string path }) App.Reveal(path);
    }

    private void OpenFolder_Click(object sender, RoutedEventArgs e) => OpenReceivedFolder();

    private bool _syncingAutostart;

    public void SyncAutostart()
    {
        _syncingAutostart = true;
        AutostartBox.IsChecked = App.StartWithWindows;
        _syncingAutostart = false;
    }

    private void Autostart_Changed(object sender, RoutedEventArgs e)
    {
        if (_syncingAutostart) return;
        try
        {
            App.StartWithWindows = AutostartBox.IsChecked == true;
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
        SyncAutostart();
    }

    // Mulai tersembunyi di tray: jendela tidak ditampilkan, core tetap dijalankan dan dipoll.
    public void StartHidden() => _ = StartAsync();

    public void OpenReceivedFolder()
    {
        var dir = _state?.RecvDir;
        if (string.IsNullOrEmpty(dir)) return;
        Directory.CreateDirectory(dir);
        Process.Start(new ProcessStartInfo(dir) { UseShellExecute = true });
    }

    private void ShowError(string msg)
    {
        ErrorText.Text = msg;
        ErrorBar.Visibility = Visibility.Visible;
    }

    private void ShowStatus(string msg)
    {
        StatusText.Text = msg;
        StatusText.Visibility = Visibility.Visible;
        _statusClear.Stop();
        _statusClear.Start();
    }
}
