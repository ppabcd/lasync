using System;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading.Tasks;

namespace LaSync;

/// Runs the Go core (lansync.exe next to LaSync.exe) without a console window.
/// If a daemon is already running (e.g. started from a terminal), that one is used.
public sealed class DaemonHost
{
    private Process? _proc;
    private StreamWriter? _log;

    public static string LogPath
    {
        get
        {
            var dir = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LaSync");
            Directory.CreateDirectory(dir);
            return Path.Combine(dir, "lansync.log");
        }
    }

    public async Task StartAsync()
    {
        if (await Api.IsUpAsync()) return;

        var exe = Path.Combine(AppContext.BaseDirectory, "lansync.exe");
        if (!File.Exists(exe))
            throw new InvalidOperationException("lansync.exe was not found next to LaSync.exe.");

        // ReadWrite|Delete sharing: viewers (and the log window) can read it while we write
        var fs = new FileStream(LogPath, FileMode.Append, FileAccess.Write, FileShare.ReadWrite | FileShare.Delete);
        _log = new StreamWriter(fs) { AutoFlush = true };
        var psi = new ProcessStartInfo(exe, "run")
        {
            CreateNoWindow = true,
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            // lansync.exe writes UTF-8 (emoji); the default is the ANSI code page, which
            // turned "✅" into "âœ…" in the log
            StandardOutputEncoding = new UTF8Encoding(false),
            StandardErrorEncoding = new UTF8Encoding(false),
            WorkingDirectory = AppContext.BaseDirectory,
        };
        _proc = Process.Start(psi) ?? throw new InvalidOperationException("Failed to start lansync.exe.");
        _proc.OutputDataReceived += (_, e) => WriteLog(e.Data);
        _proc.ErrorDataReceived += (_, e) => WriteLog(e.Data);
        _proc.BeginOutputReadLine();
        _proc.BeginErrorReadLine();

        for (var i = 0; i < 40; i++)
        {
            if (await Api.IsUpAsync()) return;
            if (_proc.HasExited) break;
            await Task.Delay(150);
        }
        throw new InvalidOperationException($"The lansync core is not responding. Log: {LogPath}");
    }

    private void WriteLog(string? line)
    {
        if (line == null || _log == null) return;
        lock (_log) _log.WriteLine(line);
    }

    public void Stop()
    {
        try
        {
            if (_proc is { HasExited: false }) _proc.Kill(entireProcessTree: true);
        }
        catch (InvalidOperationException) { }
        _log?.Dispose();
    }
}
