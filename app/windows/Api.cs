using System;
using System.Collections.Generic;
using System.Net.Http;
using System.Net.Http.Json;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

namespace LaSync;

/// Client of the core's local API (127.0.0.1:47102). The X-Lansync header is required;
/// the core refuses browser requests, so only local apps can use it.
public static class Api
{
    private static readonly HttpClient Http = new()
    {
        BaseAddress = new Uri("http://127.0.0.1:47102/"),
        Timeout = Timeout.InfiniteTimeSpan, // per-call timeouts via CancellationToken
    };

    public static readonly JsonSerializerOptions Json = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        PropertyNameCaseInsensitive = true,
        Converters = { new GoTimeConverter() },
    };

    static Api() => Http.DefaultRequestHeaders.Add("X-Lansync", "1");

    public sealed class ApiException(string message) : Exception(message);

    public static async Task<bool> IsUpAsync()
    {
        try
        {
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(1));
            using var r = await Http.GetAsync("api/info", cts.Token);
            return r.IsSuccessStatusCode;
        }
        catch
        {
            return false;
        }
    }

    /// State plus its raw JSON (to tell whether anything changed).
    public static async Task<(DaemonState State, string Raw)> StateAsync()
    {
        var raw = await SendAsync(HttpMethod.Get, "api/state", null, TimeSpan.FromSeconds(5));
        return (JsonSerializer.Deserialize<DaemonState>(raw, Json) ?? new DaemonState(), raw);
    }

    public static async Task<List<LinkInfo>> LinksAsync()
    {
        var raw = await SendAsync(HttpMethod.Get, "api/links", null, TimeSpan.FromSeconds(20));
        return JsonSerializer.Deserialize<List<LinkInfo>>(raw, Json) ?? [];
    }

    public static Task SendFileAsync(string peerId, string path) =>
        SendAsync(HttpMethod.Post, "api/send", new { peer = peerId, file = path }, TimeSpan.FromSeconds(10));

    public static Task AddFolderAsync(string path, string peerId) =>
        SendAsync(HttpMethod.Post, "api/folders", new { path, peer = peerId }, TimeSpan.FromSeconds(15));

    public static Task RemoveFolderAsync(string id) =>
        SendAsync(HttpMethod.Post, $"api/folders/{id}/remove", new { }, TimeSpan.FromSeconds(10));

    /// path null = default location (%USERPROFILE%\LaSync\<name>).
    public static Task AcceptInviteAsync(string id, string? path) =>
        SendAsync(HttpMethod.Post, $"api/invites/{id}/accept", new { path = path ?? "" }, TimeSpan.FromSeconds(10));

    public static Task DeclineInviteAsync(string id) =>
        SendAsync(HttpMethod.Post, $"api/invites/{id}/decline", new { }, TimeSpan.FromSeconds(10));

    public static Task SpeedTestAsync(string peerId, double seconds = 3) =>
        SendAsync(HttpMethod.Post, "api/speedtest", new { peer = peerId, seconds }, TimeSpan.FromSeconds(10));

    // Secure connection (both devices show the same 6-digit code).
    public static Task ConnectAsync(string peerId) =>
        SendAsync(HttpMethod.Post, "api/pair", new { peer = peerId }, TimeSpan.FromSeconds(15));

    public static Task ConfirmPairAsync(string peerId, bool always) =>
        SendAsync(HttpMethod.Post, $"api/pair/{peerId}/confirm", new { always }, TimeSpan.FromSeconds(10));

    public static Task CancelPairAsync(string peerId) =>
        SendAsync(HttpMethod.Post, $"api/pair/{peerId}/cancel", new { }, TimeSpan.FromSeconds(10));

    public static Task DisconnectAsync(string peerId) =>
        SendAsync(HttpMethod.Post, $"api/pair/{peerId}/forget", new { }, TimeSpan.FromSeconds(10));

    public static async Task<FirewallInfo> FirewallAsync()
    {
        var raw = await SendAsync(HttpMethod.Get, "api/firewall", null, TimeSpan.FromSeconds(20));
        return JsonSerializer.Deserialize<FirewallInfo>(raw, Json) ?? new FirewallInfo();
    }

    public static Task FixFirewallAsync() =>
        SendAsync(HttpMethod.Post, "api/fix-firewall", new { }, TimeSpan.FromMinutes(3));

    /// Turns EEE, Green Ethernet and Power Saving of the cable adapter on or off (UAC prompt).
    public static Task SetPowerSavingAsync(bool enabled) =>
        SendAsync(HttpMethod.Post, "api/power-saving", new { enabled }, TimeSpan.FromMinutes(3));

    /// Turns the cable adapter's power saving off. The core shows a UAC prompt; the user needs time.
    public static Task FixPowerSavingAsync() =>
        SendAsync(HttpMethod.Post, "api/fix-eee", new { }, TimeSpan.FromMinutes(3));

    public static async Task<UpdateStatus> CheckForUpdateAsync()
    {
        var raw = await SendAsync(HttpMethod.Post, "api/update/check", null, TimeSpan.FromSeconds(30));
        return JsonSerializer.Deserialize<UpdateStatus>(raw, Json) ?? new UpdateStatus();
    }

    public static Task InstallUpdateAsync() =>
        SendAsync(HttpMethod.Post, "api/update/install", null, TimeSpan.FromSeconds(10));

    private static async Task<string> SendAsync(HttpMethod method, string path, object? body, TimeSpan timeout)
    {
        using var cts = new CancellationTokenSource(timeout);
        using var req = new HttpRequestMessage(method, path);
        if (body != null) req.Content = JsonContent.Create(body, options: Json);
        using var resp = await Http.SendAsync(req, cts.Token);
        var text = await resp.Content.ReadAsStringAsync(cts.Token);
        if (!resp.IsSuccessStatusCode)
        {
            string msg = $"HTTP {(int)resp.StatusCode}";
            try
            {
                using var doc = JsonDocument.Parse(text);
                if (doc.RootElement.TryGetProperty("error", out var e)) msg = e.GetString() ?? msg;
            }
            catch (JsonException) { }
            throw new ApiException(msg);
        }
        return text;
    }
}
