using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;

namespace LaSync;

// Secure connection: both devices show the same 6-digit code; the user confirms on both.
public partial class MainWindow
{
    private HashSet<string>? _seenPairing;

    private async void Connect_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, Api.ConnectAsync);

    private async void ConfirmAlways_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, id => Api.ConfirmPairAsync(id, always: true));

    private async void ConfirmSession_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, id => Api.ConfirmPairAsync(id, always: false));

    private async void CancelPair_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, Api.CancelPairAsync);

    private async void Disconnect_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, Api.DisconnectAsync);

    /// After a certificate change: forget the old pin, then connect again.
    private async void Reconnect_Click(object sender, RoutedEventArgs e) =>
        await PairActionAsync(sender, async id =>
        {
            await Api.DisconnectAsync(id);
            await Api.ConnectAsync(id);
        });

    private async Task PairActionAsync(object sender, Func<string, Task> op)
    {
        if (sender is not Button { Tag: string id }) return;
        _peerSig = ""; // force a re-render of the device cards
        await RunAsync(() => op(id), null);
    }

    private MenuItem DisconnectMenuItem(Peer peer)
    {
        var item = new MenuItem { Header = "Disconnect…" };
        item.Click += async (_, _) =>
        {
            var answer = MessageBox.Show(this,
                "Both devices will need to reconnect with a code before they can send or sync again.",
                $"Disconnect {peer.Name}?", MessageBoxButton.OKCancel, MessageBoxImage.Question);
            if (answer != MessageBoxResult.OK) return;
            _peerSig = "";
            await RunAsync(() => Api.DisconnectAsync(peer.Id), $"Disconnected from {peer.Name}");
        };
        return item;
    }

    /// Tray notification for each new incoming connect request (not for those seen at start).
    private void NotifyPairing(List<PairRequest> requests)
    {
        var incoming = requests.Where(r => r.Incoming).ToList();
        var ids = incoming.Select(r => r.Id + r.Code).ToHashSet();
        var seen = _seenPairing;
        _seenPairing = ids;
        if (seen == null) return;
        foreach (var r in incoming.Where(r => !seen.Contains(r.Id + r.Code)))
            LaSyncApp.NotifyPairing(r);
    }
}
