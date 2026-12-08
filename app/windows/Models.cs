using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace LaSync;

// Mirrors the JSON of the core's local API (GET /api/state, /api/links). Field names are snake_case.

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

    // Secure connection: "", "pending", "waiting", "paired", "mismatch".
    public string Pair { get; set; } = "";
    public string? Code { get; set; }
    public bool Always { get; set; }

    public bool IsPaired => Pair == "paired";
    public bool IsPending => Pair == "pending";
    public bool IsWaiting => Pair == "waiting";
    public bool IsMismatch => Pair == "mismatch";
    public bool IsUnpaired => Pair is "" or null;
    public string CodeText => Code is { Length: 6 } c ? c[..3] + " " + c[3..] : Code ?? "";
    public string Subtitle => Pair switch
    {
        "paired" => PathText,
        "pending" => "Compare the code",
        "waiting" => "Waiting for " + Name + " to accept…",
        "mismatch" => "Certificate changed",
        _ => "Not connected",
    };

    public bool HasCable => Addrs?.Any(a => a.StartsWith("169.254.")) == true;
    public bool HasLan => Addrs?.Any(a => !a.StartsWith("169.254.")) == true;

    public string PathText => (HasCable, HasLan) switch
    {
        (true, true) => "LAN cable and Wi-Fi",
        (true, false) => "LAN cable",
        (false, true) => "Wi-Fi / network",
        _ => "",
    };

    // Filled by MainWindow from State.Speed (the last speed test to this device).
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
    public string? ErrorKind { get; set; }

    /// What went wrong, in the user's words; the technical detail only when there is no better one.
    public string FailureText => ErrorKind switch
    {
        "offline" => $"connection to {Peer} lost. Send again to resume where it left off.",
        "firewall" => $"{Peer} is visible but can't be reached. Usually a firewall on that device.",
        "not_paired" => $"not connected to {Peer}. Connect first.",
        "cert_changed" => $"{Peer}'s certificate changed. Reconnect only if you're sure it's safe.",
        _ => Error ?? "unknown error",
    };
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
        ? $"folder from {From} · {Fmt.Files(Files)}, {Fmt.Size(Size)} · {At.LocalDateTime:HH:mm}"
        : $"from {From} · {Fmt.Size(Size)} · {At.LocalDateTime:HH:mm}";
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
    public List<PairRequest>? Pairing { get; set; }
    public UpdateStatus? Update { get; set; }
}

/// In-app updates, as the core reports them (internal/core/updater.go).
public sealed class UpdateStatus
{
    public string Current { get; set; } = "";
    public string? Latest { get; set; }
    public bool Available { get; set; }
    public string? Notes { get; set; }
    public string? Url { get; set; }
    public bool Checking { get; set; }
    public bool Installing { get; set; }
    public double Progress { get; set; }
    public bool Installed { get; set; }
    public string? Error { get; set; }
}

/// A connect request waiting for confirmation on this PC.
public sealed class PairRequest
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string Code { get; set; } = "";
    public bool Incoming { get; set; }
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

    public string KindLabel => Kind switch { "cable" => "Cable", "wifi" => "Wi-Fi", _ => "LAN" };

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
            if (Running) lines.Add(Phase ?? "Measuring…");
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

    // Segoe Fluent Icons: E8B7 folder, E7BA warning, E823 clock (waiting to be accepted),
    // E72C refresh (retrying), E71B link (connect first)
    public string Glyph => State switch
    {
        "error" => "\uE7BA",
        "pending" => "\uE823",
        "retrying" => "\uE72C",
        "unpaired" => "\uE71B",
        _ => "\uE8B7",
    };

    public string StatusText
    {
        get
        {
            switch (State)
            {
                case "error": return "Problem: " + (Error ?? "unknown error");
                case "retrying": return $"Connection to {Who} lost, retrying…";
                case "unpaired": return $"Connect to {Who} first";
                case "syncing": return $"Syncing {Fmt.Files(NeedFiles)} with {Who} · {Percent:0}%";
                case "scanning": return "Checking for changes…";
                case "pending": return $"Waiting for {Who} to accept the invite";
            }
            if (Peers?.Any(p => p.Online) != true) return $"Waiting for {Who} to come online";
            var s = $"In sync with {Who} · {Fmt.Files(Files)}, {Fmt.Size(Bytes)}";
            return Skipped > 0 ? s + $" · {Skipped} skipped" : s;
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

    public string Detail => $"{FromName} invited you to sync this folder";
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

/// One row in the Transfers list (sending or receiving).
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
    /// "1 file", "3 files".
    public static string Files(long n) => n == 1 ? "1 file" : $"{n} files";

    public static string Size(long n) => n switch
    {
        >= 1L << 30 => $"{n / (double)(1L << 30):0.00} GB",
        >= 1L << 20 => $"{n / (double)(1L << 20):0.0} MB",
        >= 1L << 10 => $"{n / 1024.0:0} KB",
        _ => $"{n} B",
    };

    public static string Via(string ip) =>
        string.IsNullOrEmpty(ip) ? "" : ip.StartsWith("169.254.") ? "via cable" : "via Wi-Fi";
}

/// Go times can have 9 fractional digits; .NET takes at most 7.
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
