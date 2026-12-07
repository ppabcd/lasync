using System;
using System.Diagnostics;
using System.IO;
using System.Threading.Tasks;

namespace Oper;

/// Menjalankan core Go (lansync.exe di samping Oper.exe) tanpa jendela konsol.
/// Kalau sudah ada daemon yang jalan (mis. dari terminal), dipakai saja.
public sealed class DaemonHost
{
    private Process? _proc;
    private StreamWriter? _log;

    public static string LogPath
    {
        get
        {
            var dir = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Oper");
            Directory.CreateDirectory(dir);
            return Path.Combine(dir, "lansync.log");
        }
    }

    public async Task StartAsync()
    {
        if (await Api.IsUpAsync()) return;

        var exe = Path.Combine(AppContext.BaseDirectory, "lansync.exe");
        if (!File.Exists(exe))
            throw new InvalidOperationException("lansync.exe tidak ditemukan di samping Oper.exe.");

        _log = new StreamWriter(LogPath, append: true) { AutoFlush = true };
        var psi = new ProcessStartInfo(exe, "run")
        {
            CreateNoWindow = true,
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            WorkingDirectory = AppContext.BaseDirectory,
        };
        _proc = Process.Start(psi) ?? throw new InvalidOperationException("Gagal menjalankan lansync.exe.");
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
        throw new InvalidOperationException($"Core lansync tidak merespons. Log: {LogPath}");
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
