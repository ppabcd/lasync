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

namespace LaSync;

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

    private static App LaSyncApp => (App)Application.Current;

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
        if (_started) return; // called from Loaded or StartHidden; once is enough
        _started = true;
        try
        {
            await LaSyncApp.Daemon.StartAsync();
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
            ShowError("Can't reach the lansync core: " + ex.Message);
        }
        finally
        {
            _polling = false;
        }
    }

    private void Render(DaemonState s)
    {
        MeText.Text = string.IsNullOrEmpty(s.Me.Name) ? "Starting…" : "This device: " + s.Me.Name;

        // Devices: replaced only when the list changed (so hover/drag survive each poll).
        var peers = (s.Peers ?? []).Where(p => p.Online).ToList();
        foreach (var p in peers)
        {
            var r = (s.Speed ?? []).FirstOrDefault(x => x.PeerId == p.Id);
            p.SpeedText = r != null && !_hiddenSpeed.Contains(r.PeerId + r.Started.ToUnixTimeMilliseconds()) ? r.Text : "";
        }
        var sig = string.Join(";", peers.Select(p => p.Id + "|" + p.Name + "|" + string.Join(",", p.Addrs ?? []) + "|" + p.SpeedText
            + "|" + p.Pair + p.Code));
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
                Detail = j.Folder ? $"folder to {j.Peer} · {Fmt.Files(j.Files)}, {Fmt.Size(j.Size)}" : $"to {j.Peer} · {Fmt.Size(j.Size)}",
                Percent = finished ? 100 : pct,
                Indeterminate = j.Status is "queued" or "hashing" or "waiting",
                Failed = j.Status == "failed",
                Done = j.Status == "done",
                Status = j.Status switch
                {
                    "done" => "Sent",
                    "failed" => "Failed: " + j.FailureText,
                    "queued" or "hashing" => "Preparing…",
                    "waiting" => "Waiting for a connection…",
                    "verifying" => "Verifying…",
                    _ when j.Folder => $"{pct:0}% · {j.FilesDone}/{j.Files} files · {j.SpeedMbs:0} MB/s · {Fmt.Via(j.Via)}",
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
                Detail = $"from {i.From} · {Fmt.Size(i.Size)}",
                Percent = pct,
                Status = stalled ? "Stalled, waiting for the sender…" : $"Receiving {pct:0}%",
            });
        }
        TransferList.ItemsSource = rows;
        var active = rows.Count(r => !r.Done && !r.Failed);
        HistoryHeader.Text = active > 0 ? $"History ({active})" : "History";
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
        NotifyPairing(s.Pairing ?? []);
        RenderUpdate(s.Update);
        RenderFolders(s);
    }

    private void RenderFolders(DaemonState s)
    {
        var invites = s.Invites ?? [];
        var isig = string.Join(";", invites.Select(i => i.FolderId));
        if (isig != _inviteSig)
        {
            if (invites.Count > 0 && invites.Any(i => !_inviteSig.Contains(i.FolderId)))
                LaSyncApp.NotifyInvite(invites.Last());
            _inviteSig = isig;
            FoldersHeader.Text = invites.Count > 0 ? $"Folders ({invites.Count})" : "Folders";
            InviteList.ItemsSource = invites;
        }

        var folders = s.Folders ?? [];
        // Replace the list only when its text changed, so open menus/tooltips stay open.
        var fsig = string.Join(";", folders.Select(f => f.Id + "|" + f.StatusText + "|" + f.Glyph));
        if (fsig != _folderSig)
        {
            _folderSig = fsig;
            FolderList.ItemsSource = folders;
        }
        FoldersEmpty.Visibility = folders.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        AddFolderButton.IsEnabled = (s.Peers ?? []).Any(p => p.Online && p.IsPaired);
    }

    private void NotifyNew(List<ReceivedFile> all)
    {
        var keys = all.Select(r => r.Key).ToHashSet();
        if (_seenReceived != null)
        {
            foreach (var r in all.Where(r => !_seenReceived.Contains(r.Key)))
                LaSyncApp.NotifyReceived(r);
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
        // Compact labeled summary, e.g. "Network: Cable 1 Gbps · Wi-Fi"; speed only for wired links.
        var parts = links.Select(l => l.Wired
            ? "Cable" + (l.SpeedText.Length > 0 ? " " + l.SpeedText : "")
            : "Wi-Fi").Distinct().ToList();
        LinkText.Text = parts.Count > 0 ? "Network: " + string.Join(" · ", parts) : "";

        RenderPowerSaving(links);

        var hint = links.FirstOrDefault(l => !string.IsNullOrEmpty(l.Hint));
        if (hint == null)
        {
            HintBar.Visibility = Visibility.Collapsed;
            return;
        }
        HintText.Text = Regex.Replace(hint.Hint!, @" → .*$", "");
        FixButton.Visibility = hint.CanFix ? Visibility.Visible : Visibility.Collapsed;
        HintBar.Visibility = Visibility.Visible;
    }

    private bool _powerOn;

    // "Cable power saving" card: EEE / Green Ethernet / Power Saving state of the cable adapter + switch.
    private void RenderPowerSaving(List<LinkInfo> links)
    {
        var l = links.FirstOrDefault(x => x.Wired && x.PowerSave?.Count > 0);
        PowerChecking.Visibility = Visibility.Collapsed;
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
        PowerTitle.Text = _powerOn ? "Cable power saving: on" : "Cable power saving: off";
        PowerDetail.Text = _powerOn
            ? $"{string.Join(", ", on)} enabled. This can drop the cable to 100 Mbps or make it disconnect and reconnect."
            : $"{string.Join(", ", l.PowerSave!.Select(p => p.Name))} disabled. The cable stays stable at full speed.";
        PowerButton.Content = _powerOn ? "Turn off" : "Turn on";
        PowerButton.ToolTip = "Requires administrator permission. The cable adapter resets for about 5 seconds.";
    }

    private async void PowerToggle_Click(object sender, RoutedEventArgs e)
    {
        PowerButton.IsEnabled = false;
        ShowStatus("Requesting administrator permission… the cable adapter will reset briefly.");
        try
        {
            await Api.SetPowerSavingAsync(!_powerOn);
            ShowStatus((_powerOn ? "Cable power saving turned off." : "Cable power saving turned on.")
                + " Waiting for the cable to reconnect…");
            // The adapter was reset; the cable path to other devices comes back ±10–20 seconds later.
            for (var i = 0; i < 15; i++)
            {
                await Task.Delay(2000);
                await PollAsync();
                if ((_state?.Peers ?? []).Any(p => p.Online && p.HasCable))
                {
                    ShowStatus("Cable reconnected.");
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
            // older core without /api/firewall: ignore
        }
    }

    private async void Firewall_Click(object sender, RoutedEventArgs e)
    {
        FirewallButton.IsEnabled = false;
        ShowStatus("Requesting administrator permission…");
        try
        {
            await Api.FixFirewallAsync();
            ShowStatus("Firewall access allowed. Looking for devices…");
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

    // ---- send ----

    private async void SendButton_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string peerId }) return;
        var peer = (_state?.Peers ?? []).FirstOrDefault(p => p.Id == peerId);
        var dlg = new Microsoft.Win32.OpenFileDialog
        {
            Title = peer != null ? $"Send to {peer.Name}" : "Send file",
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
        else if (files.Count > 0) ShowStatus(files.Count == 1 ? $"Sending {Path.GetFileName(files[0])}…" : $"Sending {files.Count} files…");
        await PollAsync();
    }

    // ---- drag & drop from Explorer ----

    private static bool HasFiles(DragEventArgs e) => e.Data.GetDataPresent(DataFormats.FileDrop);

    private void Peer_DragEnter(object sender, DragEventArgs e)
    {
        if (sender is Border { DataContext: Peer { IsPaired: true } } b && HasFiles(e))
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
        if (!peer.IsPaired)
        {
            ShowStatus($"Connect to {peer.Name} first.");
            return;
        }
        if (e.Data.GetData(DataFormats.FileDrop) is string[] paths) await SendFilesAsync(peer.Id, paths);
    }

    private void Window_DragOver(object sender, DragEventArgs e)
    {
        e.Effects = HasFiles(e) ? DragDropEffects.Copy : DragDropEffects.None;
        e.Handled = true;
    }

    // Files dropped outside a card: with exactly one connected device, send there.
    private async void Window_Drop(object sender, DragEventArgs e)
    {
        if (e.Data.GetData(DataFormats.FileDrop) is not string[] paths) return;
        var online = (_state?.Peers ?? []).Where(p => p.Online && p.IsPaired).ToList();
        if (online.Count == 1) await SendFilesAsync(online[0].Id, paths);
        else ShowStatus("Drop the files onto one of the devices.");
    }

    // ---- speed test ----

    private void PeerMore_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string id } b) return;
        var report = (_state?.Speed ?? []).FirstOrDefault(x => x.PeerId == id);
        var menu = new ContextMenu { PlacementTarget = b, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        var folder = new MenuItem { Header = "Send folder…" };
        folder.Click += async (_, _) =>
        {
            var dlg = new Microsoft.Win32.OpenFolderDialog { Title = "Choose folders to send", Multiselect = true };
            if (dlg.ShowDialog(this) == true) await SendFilesAsync(id, dlg.FolderNames);
        };
        menu.Items.Add(folder);
        menu.Items.Add(new Separator());
        var test = new MenuItem { Header = "Speed test (cable & Wi-Fi)", IsEnabled = report?.Running != true };
        test.Click += async (_, _) => await RunAsync(() => Api.SpeedTestAsync(id), null);
        menu.Items.Add(test);
        var peer = (_state?.Peers ?? []).FirstOrDefault(p => p.Id == id);
        if (report is { Running: false })
        {
            var hide = new MenuItem { Header = "Hide test results" };
            hide.Click += async (_, _) =>
            {
                _hiddenSpeed.Add(report.PeerId + report.Started.ToUnixTimeMilliseconds());
                await PollAsync();
            };
            menu.Items.Add(hide);
        }
        if (peer != null)
        {
            menu.Items.Add(new Separator());
            menu.Items.Add(DisconnectMenuItem(peer));
        }
        menu.IsOpen = true;
    }

    // ---- folder sync ----

    private void AddFolder_Click(object sender, RoutedEventArgs e)
    {
        var online = (_state?.Peers ?? []).Where(p => p.Online && p.IsPaired).ToList();
        if (online.Count == 1)
        {
            _ = AddFolderWithAsync(online[0]);
            return;
        }
        // More than one device: pick which one first.
        var menu = new ContextMenu { PlacementTarget = AddFolderButton, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        foreach (var p in online)
        {
            var item = new MenuItem { Header = $"With {p.Name}…" };
            item.Click += async (_, _) => await AddFolderWithAsync(p);
            menu.Items.Add(item);
        }
        menu.IsOpen = true;
    }

    private async Task AddFolderWithAsync(Peer peer)
    {
        var dlg = new Microsoft.Win32.OpenFolderDialog { Title = $"Choose a folder to sync with {peer.Name}" };
        if (dlg.ShowDialog(this) != true) return;
        await RunAsync(() => Api.AddFolderAsync(dlg.FolderName, peer.Id),
            $"Invite sent to {peer.Name}. Accept it there to start syncing.");
    }

    private async void Accept_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button { Tag: string id } b) return;
        var inv = (_state?.Invites ?? []).FirstOrDefault(i => i.FolderId == id);
        if (inv == null) return;

        var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        var menu = new ContextMenu { PlacementTarget = b, Placement = System.Windows.Controls.Primitives.PlacementMode.Bottom };
        var def = new MenuItem { Header = $"Save to {Path.Combine(home, "LaSync", inv.Label)}" };
        def.Click += async (_, _) => await RunAsync(() => Api.AcceptInviteAsync(id, null), $"Started syncing “{inv.Label}”.");
        var pick = new MenuItem { Header = "Choose location…" };
        pick.Click += async (_, _) =>
        {
            var dlg = new Microsoft.Win32.OpenFolderDialog { Title = $"Save “{inv.Label}” to…" };
            if (dlg.ShowDialog(this) != true) return;
            await RunAsync(() => Api.AcceptInviteAsync(id, dlg.FolderName), $"Started syncing “{inv.Label}”.");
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
        var copy = new MenuItem { Header = "Copy path" };
        copy.Click += (_, _) => Clipboard.SetText(f.Path);
        var stop = new MenuItem { Header = "Stop syncing…" };
        stop.Click += async (_, _) =>
        {
            var ok = MessageBox.Show(this,
                $"Files on this computer won't be deleted. Further changes will no longer be sent or received.",
                $"Stop syncing “{f.Label}”?", MessageBoxButton.OKCancel, MessageBoxImage.None);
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
        _folderSig = ""; // force a re-render
        await PollAsync();
    }

    // ---- misc ----

    private async void Fix_Click(object sender, RoutedEventArgs e)
    {
        FixButton.IsEnabled = false;
        ShowStatus("Requesting administrator permission…");
        try
        {
            await Api.FixPowerSavingAsync();
            ShowStatus("Adapter settings updated.");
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

    // The core's activity log (paths used, switches, errors), shown inside LaSync: Notepad or the
    // default .log app is not always usable.
    private void OpenLog_Click(object sender, RoutedEventArgs e) =>
        new LogWindow(DaemonHost.LogPath) { Owner = this }.Show();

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

    // Start hidden in the tray: no window, but the core still runs and is polled.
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
