import Foundation

// Mirrors the JSON of the core's local API (GET /api/state, /api/links).

struct Announce: Codable, Equatable {
    var id: String
    var name: String
    var os: String
    var addrs: [String]?
}

struct Peer: Codable, Identifiable, Equatable {
    var id: String
    var name: String
    var os: String
    var addrs: [String]?
    var online: Bool
    /// Secure connection state: "", "pending", "waiting", "paired", "mismatch".
    var pair: String? = nil
    var code: String? = nil
    var always: Bool? = nil

    var paired: Bool { pair == "paired" }
    var hasCable: Bool { (addrs ?? []).contains { $0.hasPrefix("169.254.") } }
    var hasLAN: Bool { (addrs ?? []).contains { !$0.hasPrefix("169.254.") } }
    var osLabel: String { os == "darwin" ? "Mac" : os == "windows" ? "Win" : String(os.prefix(3)) }
}

struct Job: Codable, Identifiable, Equatable {
    var id: String
    var name: String
    var peer: String
    var size: Int64
    var sent: Int64
    var via: String
    var status: String
    var error: String?
    var errorKind: String? = nil
    var speedMbs: Double
    var saved: String?
    var started: Date
    var folder: Bool?
    var files: Int?
    var filesDone: Int?
    var current: String?

    var isFolder: Bool { folder == true }

    var fraction: Double { size > 0 ? min(1, Double(sent) / Double(size)) : 1 }
}

struct Incoming: Codable, Identifiable, Equatable {
    var id: String
    var name: String
    var from: String
    var size: Int64
    var received: Int64
    var updated: Date

    var fraction: Double { size > 0 ? min(1, Double(received) / Double(size)) : 1 }
}

struct Received: Codable, Identifiable, Equatable {
    var name: String
    var from: String
    var path: String
    var size: Int64
    var at: Date
    var folder: Bool?
    var files: Int?

    var id: String { path + "|" + String(at.timeIntervalSince1970) }
}

struct DaemonState: Codable, Equatable {
    var me: Announce
    var recvDir: String
    var peers: [Peer]?
    var jobs: [Job]?
    var incoming: [Incoming]?
    var received: [Received]?
    var folders: [SyncFolder]?
    var invites: [Invite]?
    var speed: [SpeedReport]?
    var pairing: [PairRequest]?
    var update: UpdateStatus?
}

/// In-app updates, as the core reports them (internal/core/updater.go).
struct UpdateStatus: Codable, Equatable {
    var current: String
    var latest: String?
    var available: Bool
    var notes: String?
    var url: String?
    var checking: Bool
    var installing: Bool
    var progress: Double
    var installed: Bool
    var error: String?
}

/// A connect request waiting for confirmation on this Mac.
struct PairRequest: Codable, Equatable, Identifiable {
    var id: String
    var name: String
    var code: String
    var incoming: Bool
}

struct SpeedResult: Codable, Equatable {
    var addr: String
    var iface: String
    var kind: String
    var linkMbps: Int64
    var pingMs: Double
    var downMbs: Double
    var upMbs: Double
    var error: String?

    var kindLabel: String { kind == "cable" ? "Cable" : kind == "wifi" ? "Wi-Fi" : "LAN" }
}

struct SpeedReport: Codable, Equatable {
    var peerId: String
    var peer: String
    var running: Bool
    var phase: String?
    var results: [SpeedResult]?
    var error: String?
    var started: Date
}

/// MB/s → "112 MB/s (940 Mbps)"
func speedText(_ mbs: Double) -> String {
    String(format: "%.0f MB/s", mbs)
}

func mbitText(_ mbs: Double) -> String {
    String(format: "%.0f Mbps", mbs * 8 * 1.048576)
}

struct FolderPeer: Codable, Equatable {
    var id: String
    var name: String
    var online: Bool
}

struct SyncFolder: Codable, Identifiable, Equatable {
    var id: String
    var label: String
    var path: String
    var peers: [FolderPeer]?
    var state: String
    var error: String?
    var files: Int
    var bytes: Int64
    var needFiles: Int
    var needBytes: Int64
    var doneBytes: Int64
    var skipped: Int
    var lastSync: Date

    var peerNames: String { (peers ?? []).map(\.name).joined(separator: ", ") }
    var anyPeerOnline: Bool { (peers ?? []).contains(where: \.online) }
}

struct Invite: Codable, Identifiable, Equatable {
    var folderId: String
    var label: String
    var fromId: String
    var fromName: String
    var at: Date

    var id: String { folderId }
}

struct LinkInfo: Codable, Identifiable, Equatable {
    var iface: String
    var ipv4: [String]?
    var wired: Bool
    var speedMbps: Int64
    var hint: String?

    var id: String { iface }
    var slow: Bool { wired && speedMbps > 0 && speedMbps < 1000 }
    var speedText: String {
        speedMbps >= 1000 ? "\(speedMbps / 1000) Gbps" : speedMbps > 0 ? "\(speedMbps) Mbps" : ""
    }
}

func filesText(_ n: Int) -> String {
    n == 1 ? "1 file" : "\(n) files"
}

func humanSize(_ n: Int64) -> String {
    ByteCountFormatter.string(fromByteCount: n, countStyle: .binary)
}

func viaLabel(_ ip: String) -> String {
    ip.isEmpty ? "" : ip.hasPrefix("169.254.") ? "via cable" : "via Wi-Fi/LAN"
}

extension SyncFolder {
    var stateSymbol: String {
        switch state {
        case "error": return "exclamationmark.triangle"
        case "pending": return "clock"
        case "retrying": return "arrow.triangle.2.circlepath"
        case "unpaired": return "link"
        default: return "folder"
        }
    }
}
