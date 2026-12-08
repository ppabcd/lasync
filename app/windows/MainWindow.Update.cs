using System;
using System.Diagnostics;
using System.Windows;

namespace LaSync;

/// In-app updates: the core checks GitHub once a day and installs a verified release on request.
public partial class MainWindow
{
    private string? _notifiedUpdate;
    private bool _quittingForUpdate;

    private void RenderUpdate(UpdateStatus? u)
    {
        if (u == null) return;
        if (u.Installed)
        {
            if (_quittingForUpdate) return;
            _quittingForUpdate = true;
            LaSyncApp.QuitForUpdate();
            return;
        }
        if (u.Available && u.Latest != null && _notifiedUpdate != u.Latest)
        {
            _notifiedUpdate = u.Latest;
            LaSyncApp.NotifyUpdate(u.Latest);
        }
        var show = u.Available || u.Installing;
        UpdateBar.Visibility = show ? Visibility.Visible : Visibility.Collapsed;
        if (!show) return;
        var v = u.Latest ?? "A new version";
        UpdateText.Text = u.Installing
            ? (u.Progress < 1 ? $"Downloading LaSync {v}…" : $"Installing LaSync {v}…")
            : $"LaSync {v} is available (you have {u.Current}).";
        UpdateButtons.Visibility = u.Installing ? Visibility.Collapsed : Visibility.Visible;
        UpdateProgress.Visibility = u.Installing ? Visibility.Visible : Visibility.Collapsed;
        UpdateProgress.Value = u.Progress;
        var err = !u.Installing && !string.IsNullOrEmpty(u.Error);
        UpdateError.Text = err ? u.Error : "";
        UpdateError.Visibility = err ? Visibility.Visible : Visibility.Collapsed;
    }

    public async void CheckForUpdates()
    {
        CheckUpdatesButton.IsEnabled = false;
        ShowStatus("Checking for updates…");
        try
        {
            var u = await Api.CheckForUpdateAsync();
            if (!string.IsNullOrEmpty(u.Error)) ShowStatus("Couldn't check for updates: " + u.Error);
            else if (!u.Available) ShowStatus($"LaSync {u.Current} is up to date.");
            else ShowStatus($"LaSync {u.Latest} is available.");
            RenderUpdate(u);
        }
        catch (Exception ex)
        {
            ShowStatus("Couldn't check for updates: " + ex.Message);
        }
        finally
        {
            CheckUpdatesButton.IsEnabled = true;
        }
    }

    private void CheckUpdates_Click(object sender, RoutedEventArgs e) => CheckForUpdates();

    private async void UpdateInstall_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            await Api.InstallUpdateAsync();
            await PollAsync();
        }
        catch (Exception ex)
        {
            ShowStatus(ex.Message);
        }
    }

    private void UpdateNotes_Click(object sender, RoutedEventArgs e)
    {
        var url = _state?.Update?.Url;
        if (!string.IsNullOrEmpty(url)) Process.Start(new ProcessStartInfo(url) { UseShellExecute = true });
    }
}
