using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace Oper;

// Cerminan JSON dari API lokal core (GET /api/state, /api/links). Nama field snake_case.

public sealed class Announce
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string Os { get; set; } = "";
    public List<string>? Addrs { get; set; }
}

public sealed class Peer
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string Os { get; set; } = "";
    public List<string>? Addrs { get; set; }
    public bool Online { get; set; }

    public bool HasCable => Addrs?.Any(a => a.StartsWith("169.254.")) == true;
    public bool HasLan => Addrs?.Any(a => !a.StartsWith("169.254.")) == true;

    public string PathText => (HasCable, HasLan) switch
    {
        (true, true) => "Kabel LAN dan WiFi",
        (true, false) => "Kabel LAN",
        (false, true) => "WiFi / jaringan",
        _ => "",
    };

    // Diisi MainWindow dari State.Speed (hasil tes kecepatan terakhir ke perangkat ini).
    public string SpeedText { get; set; } = "";
    public bool HasSpeed => SpeedText.Length > 0;

    // Segoe Fluent Icons: E7F8 laptop, E977 PC
    public string Glyph => Os == "darwin" ? "" : "";
}

public sealed class Job
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string Peer { get; set; } = "";
    public long Size { get; set; }
    public long Sent { get; set; }
    public string Via { get; set; } = "";
    public string Status { get; set; } = "";
    public string? Error { get; set; }
    public double SpeedMbs { get; set; }
    public string? Saved { get; set; }
    public DateTimeOffset Started { get; set; }
    public bool Folder { get; set; }
    public int Files { get; set; }
    public int FilesDone { get; set; }
    public string? Current { get; set; }
}

public sealed class Incoming
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string From { get; set; } = "";
    public long Size { get; set; }
    public long Received { get; set; }
    public DateTimeOffset Updated { get; set; }
}

public sealed class ReceivedFile
{
    public string Name { get; set; } = "";
    public string From { get; set; } = "";
    public string Path { get; set; } = "";
    public long Size { get; set; }
    public DateTimeOffset At { get; set; }
    public bool Folder { get; set; }
    public int Files { get; set; }

    public string Key => Path + "|" + At.ToUnixTimeMilliseconds();
    public string Detail => Folder
        ? $"folder dari {From} · {Files} file, {Fmt.Size(Size)} · {At.LocalDateTime:HH:mm}"
        : $"dari {From} · {Fmt.Size(Size)} · {At.LocalDateTime:HH:mm}";
}

public sealed class DaemonState
{
    public Announce Me { get; set; } = new();
    public string RecvDir { get; set; } = "";
    public List<Peer>? Peers { get; set; }
    public List<Job>? Jobs { get; set; }
    public List<Incoming>? Incoming { get; set; }
    public List<ReceivedFile>? Received { get; set; }
    public List<SyncFolder>? Folders { get; set; }
    public List<Invite>? Invites { get; set; }
    public List<SpeedReport>? Speed { get; set; }
}

public sealed class SpeedResult
{
    public string Addr { get; set; } = "";
    public string Iface { get; set; } = "";
    public string Kind { get; set; } = "";
    public long LinkMbps { get; set; }
    public double PingMs { get; set; }
    public double DownMbs { get; set; }
    public double UpMbs { get; set; }
    public string? Error { get; set; }

    public string KindLabel => Kind switch { "kabel" => "Kabel", "wifi" => "WiFi", _ => "LAN" };

    public string Line
    {
        get
        {
            if (!string.IsNullOrEmpty(Error)) return $"{KindLabel}: {Error}";
            string v(double x) => x > 0 ? $"{x:0} MB/s ({x * 8 * 1.048576:0} Mbps)" : "…";
            var ping = PingMs > 0 ? $"{PingMs:0.0} ms" : "…";
            return $"{KindLabel}:  ping {ping}  ·  ↓ {v(DownMbs)}  ·  ↑ {v(UpMbs)}";
        }
    }
}

public sealed class SpeedReport
{
    public string PeerId { get; set; } = "";
    public string Peer { get; set; } = "";
    public bool Running { get; set; }
    public string? Phase { get; set; }
    public List<SpeedResult>? Results { get; set; }
    public string? Error { get; set; }
    public DateTimeOffset Started { get; set; }

    public string Text
    {
        get
        {
            var lines = (Results ?? []).Select(r => r.Line).ToList();
            if (Running) lines.Add(Phase ?? "Mengukur…");
            else if (!string.IsNullOrEmpty(Error)) lines.Add(Error!);
            return string.Join("\n", lines);
        }
    }
}

public sealed class FolderPeer
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public bool Online { get; set; }
}

public sealed class SyncFolder
{
    public string Id { get; set; } = "";
    public string Label { get; set; } = "";
    public string Path { get; set; } = "";
    public List<FolderPeer>? Peers { get; set; }
    public string State { get; set; } = "";
    public string? Error { get; set; }
    public int Files { get; set; }
    public long Bytes { get; set; }
    public int NeedFiles { get; set; }
    public long NeedBytes { get; set; }
    public long DoneBytes { get; set; }
    public int Skipped { get; set; }
    public DateTimeOffset LastSync { get; set; }

    private string Who => string.Join(", ", (Peers ?? []).Select(p => p.Name));

    public bool IsError => State == "error";
    public bool Syncing => State == "syncing" && NeedBytes > 0;
    public double Percent => NeedBytes > 0 ? Math.Min(100, DoneBytes * 100.0 / NeedBytes) : 0;

    // Segoe Fluent Icons: E8B7 folder, E7BA peringatan
    // E823 jam (menunggu diterima)
    public string Glyph => IsError ? "\uE7BA" : State == "pending" ? "\uE823" : "\uE8B7";

    public string StatusText
    {
        get
        {
            switch (State)
            {
                case "error": return Error ?? "Error";
                case "syncing": return $"Menyinkronkan {NeedFiles} file dengan {Who} · {Percent:0}%";
                case "scanning": return "Memeriksa perubahan…";
                case "pending":
                    var e = string.IsNullOrEmpty(Error) ? "menunggu undangan diterima" : Error;
                    return char.ToUpper(e[0]) + e[1..];
            }
            if (Peers?.Any(p => p.Online) != true) return $"Menunggu {Who} online";
            var s = $"Sama dengan {Who} · {Files} file, {Fmt.Size(Bytes)}";
            return Skipped > 0 ? s + $" · {Skipped} dilewati" : s;
        }
    }
}

public sealed class Invite
{
    public string FolderId { get; set; } = "";
    public string Label { get; set; } = "";
    public string FromId { get; set; } = "";
    public string FromName { get; set; } = "";
    public DateTimeOffset At { get; set; }

    public string Detail => $"{FromName} mengajak sync folder ini";
}

public sealed class PowerSetting
{
    public string Keyword { get; set; } = "";
    public string Name { get; set; } = "";
    public string Value { get; set; } = "";
    public bool Enabled { get; set; }
}

public sealed class LinkInfo
{
    public string Iface { get; set; } = "";
    public string? Desc { get; set; }
    public List<string>? Ipv4 { get; set; }
    public bool Wired { get; set; }
    public long SpeedMbps { get; set; }
    public string? Hint { get; set; }
    public List<PowerSetting>? PowerSave { get; set; }

    public bool CanFix => Wired && PowerSave?.Any(p => p.Enabled) == true;
    public string SpeedText => SpeedMbps >= 1000 ? $"{SpeedMbps / 1000} Gbps" : SpeedMbps > 0 ? $"{SpeedMbps} Mbps" : "";
}

public sealed class FirewallInfo
{
    public bool Supported { get; set; }
    public bool Blocked { get; set; }
    public bool Allowed { get; set; }
    public string? Program { get; set; }
}

/// Satu baris di daftar Transfer (kirim atau terima).
public sealed class TransferRow
{
    public string Title { get; init; } = "";
    public string Detail { get; init; } = "";
    public double Percent { get; init; }
    public bool Indeterminate { get; init; }
    public string Status { get; init; } = "";
    public bool Failed { get; init; }
    public bool Done { get; init; }
}

public static class Fmt
{
    public static string Size(long n) => n switch
    {
        >= 1L << 30 => $"{n / (double)(1L << 30):0.00} GB",
        >= 1L << 20 => $"{n / (double)(1L << 20):0.0} MB",
        >= 1L << 10 => $"{n / 1024.0:0} KB",
        _ => $"{n} B",
    };

    public static string Via(string ip) =>
        string.IsNullOrEmpty(ip) ? "" : ip.StartsWith("169.254.") ? "lewat kabel" : "lewat WiFi";
}

/// Waktu dari Go bisa punya 9 digit pecahan detik; .NET maksimal 7.
public sealed class GoTimeConverter : JsonConverter<DateTimeOffset>
{
    public override DateTimeOffset Read(ref Utf8JsonReader reader, Type typeToConvert, JsonSerializerOptions options)
    {
        var s = reader.GetString() ?? "";
        var dot = s.IndexOf('.');
        if (dot >= 0)
        {
            var end = dot + 1;
            while (end < s.Length && char.IsDigit(s[end])) end++;
            if (end - dot - 1 > 7) s = s[..(dot + 8)] + s[end..];
        }
        return DateTimeOffset.TryParse(s, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var v)
            ? v : DateTimeOffset.MinValue;
    }

    public override void Write(Utf8JsonWriter writer, DateTimeOffset value, JsonSerializerOptions options) =>
        writer.WriteStringValue(value.ToString("O", CultureInfo.InvariantCulture));
}
