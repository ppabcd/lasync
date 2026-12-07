import Foundation

/// Klien API lokal core (127.0.0.1:47102). Header X-Lansync wajib; core menolak
/// request dari browser, jadi hanya aplikasi lokal yang bisa memakainya.
enum API {
    static let base = URL(string: "http://127.0.0.1:47102")!

    struct ServerError: LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }

    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .custom { dec in
            let s = try dec.singleValueContainer().decode(String.self)
            if let date = parseGoTime(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: dec.codingPath, debugDescription: "tanggal: \(s)"))
        }
        return d
    }()

    private static let isoFrac: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private static let iso = ISO8601DateFormatter()

    /// Go menulis pecahan detik sampai 9 digit; ISO8601DateFormatter paling aman dengan 3.
    static func parseGoTime(_ s: String) -> Date? {
        guard let dot = s.firstIndex(of: ".") else { return iso.date(from: s) }
        let fracStart = s.index(after: dot)
        let fracEnd = s[fracStart...].firstIndex { !$0.isNumber } ?? s.endIndex
        var frac = String(s[fracStart..<fracEnd])
        frac = String((frac + "000").prefix(3))
        let fixed = String(s[..<dot]) + "." + frac + String(s[fracEnd...])
        return isoFrac.date(from: fixed)
    }

    private static let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 15
        return URLSession(configuration: c)
    }()

    static func speedTest(peer: String, seconds: Double = 3) async throws {
        var r = request("api/speedtest", method: "POST")
        r.httpBody = try? JSONSerialization.data(withJSONObject: ["peer": peer, "seconds": seconds])
        _ = try await call(r, as: SpeedReport.self)
    }

    private static func request(_ path: String, method: String = "GET", body: [String: String]? = nil) -> URLRequest {
        var r = URLRequest(url: base.appendingPathComponent(path))
        r.httpMethod = method
        r.setValue("1", forHTTPHeaderField: "X-Lansync")
        r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let body { r.httpBody = try? JSONSerialization.data(withJSONObject: body) }
        return r
    }

    private static func call<T: Decodable>(_ req: URLRequest, as: T.Type) async throws -> T {
        let (data, resp) = try await session.data(for: req)
        if let http = resp as? HTTPURLResponse, http.statusCode >= 300 {
            let msg = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String
            throw ServerError(message: msg ?? "HTTP \(http.statusCode)")
        }
        return try decoder.decode(T.self, from: data)
    }

    static func state() async throws -> DaemonState {
        try await call(request("api/state"), as: DaemonState.self)
    }

    static func links() async throws -> [LinkInfo] {
        try await call(request("api/links"), as: [LinkInfo].self)
    }

    @discardableResult
    static func send(peer: String, file: String) async throws -> Job {
        try await call(request("api/send", method: "POST", body: ["peer": peer, "file": file]), as: Job.self)
    }

    static func addFolder(path: String, peer: String) async throws {
        _ = try await call(request("api/folders", method: "POST", body: ["path": path, "peer": peer]), as: SyncFolder.self)
    }

    static func removeFolder(_ id: String) async throws {
        _ = try await call(request("api/folders/\(id)/remove", method: "POST"), as: [String: Bool].self)
    }

    static func acceptInvite(_ id: String, path: String?) async throws {
        _ = try await call(request("api/invites/\(id)/accept", method: "POST", body: ["path": path ?? ""]), as: SyncFolder.self)
    }

    static func declineInvite(_ id: String) async throws {
        _ = try await call(request("api/invites/\(id)/decline", method: "POST"), as: [String: Bool].self)
    }

    static func isUp() async -> Bool {
        var r = request("api/info")
        r.timeoutInterval = 1
        guard let (_, resp) = try? await session.data(for: r) else { return false }
        return (resp as? HTTPURLResponse)?.statusCode == 200
    }
}
